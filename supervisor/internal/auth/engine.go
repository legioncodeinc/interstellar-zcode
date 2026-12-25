package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
)

const (
	defaultChallengeTTL = 30 * time.Second
	defaultProofTTL     = 120 * time.Second
	defaultReplayWindow = 5 * time.Minute
	defaultClockSkew    = 5 * time.Second
	defaultHistoryLimit = 256
	defaultMaxArguments = 1 << 20
)

type Config struct {
	Now                 func() time.Time
	Random              io.Reader
	ChallengeTTL        time.Duration
	ProofTTL            time.Duration
	ReplayWindow        time.Duration
	ClockSkew           time.Duration
	RequestHistoryLimit int
	MaxArgumentsBytes   int
}

type ParamsValidator func(context.Context, json.RawMessage) error

type Engine struct {
	mu sync.Mutex

	now          func() time.Time
	random       io.Reader
	challengeTTL time.Duration
	proofTTL     time.Duration
	replayWindow time.Duration
	clockSkew    time.Duration
	historyLimit int
	maxArguments int

	instanceGeneration  string
	principals          map[string]Principal
	keyIndex            map[string]string
	revocations         map[string]Revocation
	disabledWorkspaces  map[string]bool
	challenges          map[string]*pendingChallenge
	connections         map[string]*liveConnection
	issuedServerNonces  map[[32]byte]struct{}
	usedClientNonces    map[[32]byte]string
	roleClaims          map[roleScope]roleClaim
	nextProofGeneration uint64
}

type roleScope struct {
	workspaceKey string
	role         Role
}

type roleClaim struct {
	principalID string
	generation  uint64
}

type pendingChallenge struct {
	connectionID string
	principalID  string
	serverNonce  [32]byte
	expiresAt    time.Time
}

type liveConnection struct {
	principalID     string
	connectionID    string
	proofGeneration uint64
	clientNonce     [32]byte
	issuedAt        time.Time
	expiresAt       time.Time
	lastTimestampMS int64
	lastSequence    uint64
	history         map[uint64]int64
	historyOrder    []uint64
}

func NewEngine(config Config) (*Engine, error) {
	now := config.Now
	if now == nil {
		now = time.Now
	}
	randomSource := config.Random
	if randomSource == nil {
		randomSource = rand.Reader
	}
	challengeTTL := durationOrDefault(config.ChallengeTTL, defaultChallengeTTL)
	proofTTL := durationOrDefault(config.ProofTTL, defaultProofTTL)
	replayWindow := durationOrDefault(config.ReplayWindow, defaultReplayWindow)
	clockSkew := durationOrDefault(config.ClockSkew, defaultClockSkew)
	historyLimit := config.RequestHistoryLimit
	if historyLimit == 0 {
		historyLimit = defaultHistoryLimit
	}
	maxArguments := config.MaxArgumentsBytes
	if maxArguments == 0 {
		maxArguments = defaultMaxArguments
	}
	if challengeTTL <= 0 || proofTTL <= 0 || replayWindow <= 0 || clockSkew < 0 || historyLimit < 1 || maxArguments < 1 {
		return nil, fmt.Errorf("auth: invalid engine limits")
	}
	instance, err := randomIdentifier(randomSource, "inst_")
	if err != nil {
		return nil, fmt.Errorf("auth: instance randomness: %w", err)
	}
	return &Engine{
		now: now, random: randomSource, challengeTTL: challengeTTL, proofTTL: proofTTL,
		replayWindow: replayWindow, clockSkew: clockSkew, historyLimit: historyLimit, maxArguments: maxArguments,
		instanceGeneration: instance, principals: make(map[string]Principal), keyIndex: make(map[string]string),
		revocations: make(map[string]Revocation), disabledWorkspaces: make(map[string]bool),
		challenges: make(map[string]*pendingChallenge), connections: make(map[string]*liveConnection),
		roleClaims:         make(map[roleScope]roleClaim),
		issuedServerNonces: make(map[[32]byte]struct{}), usedClientNonces: make(map[[32]byte]string),
		nextProofGeneration: 1,
	}, nil
}

func durationOrDefault(configured, fallback time.Duration) time.Duration {
	if configured == 0 {
		return fallback
	}
	return configured
}

func (e *Engine) InstanceGeneration() string { return e.instanceGeneration }

func (e *Engine) RegisterPrincipal(principal Principal) (Principal, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now().UTC()
	publicKey := append(ed25519.PublicKey(nil), principal.PublicKey...)
	keyID, err := PublicKeyID(publicKey)
	if err != nil {
		return Principal{}, err
	}
	if principal.KeyID != "" && principal.KeyID != keyID {
		return Principal{}, reject(CodePrincipalProofRejected, "key ID does not match public key")
	}
	principal.KeyID = keyID
	identity := principal.Identity()
	if err := identity.Validate(); err != nil {
		return Principal{}, err
	}
	principalID, err := PrincipalID(identity)
	if err != nil {
		return Principal{}, err
	}
	if principal.ID != "" && principal.ID != principalID {
		return Principal{}, reject(CodePrincipalProofRejected, "principal ID does not match identity")
	}
	principal.ID = principalID
	if principal.State != "" && principal.State != PrincipalPendingVerification {
		return Principal{}, reject(CodePrincipalProofRejected, "new principals must be pending verification")
	}
	if revocation, found := e.revocations[principalID]; found {
		if principal.PrincipalGeneration <= revocation.Generation {
			return Principal{}, reject(CodePrincipalRevoked, "principal generation has been revoked")
		}
	}
	if e.disabledWorkspaces[principal.WorkspaceKey] {
		return Principal{}, reject(CodePrincipalProofRequired, "workspace is disabled")
	}
	if _, found := e.principals[principalID]; found {
		return Principal{}, reject(CodePrincipalProofRejected, "principal already registered")
	}
	if existing, found := e.keyIndex[keyID]; found && existing != principalID {
		return Principal{}, reject(CodePrincipalProofRejected, "key ID already registered")
	}
	principal.PublicKey = publicKey
	principal.State = PrincipalPendingVerification
	principal.RegisteredAt = now
	principal.VerifiedAt = nil
	e.principals[principalID] = principal
	e.keyIndex[keyID] = principalID
	return clonePrincipal(principal), nil
}

func (e *Engine) ConfirmPrincipal(principalID string, generation uint64) (Principal, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	principal, err := e.principalAtGeneration(principalID, generation)
	if err != nil {
		return Principal{}, err
	}
	if principal.State == PrincipalRevoked {
		return Principal{}, reject(CodePrincipalRevoked, "principal is revoked")
	}
	if principal.State != PrincipalPendingVerification {
		return Principal{}, reject(CodePrincipalProofRejected, "principal is not awaiting operator confirmation")
	}
	principal.State = PrincipalPendingProof
	principal = e.storePrincipal(principal)
	return clonePrincipal(principal), nil
}

func (e *Engine) TransitionPrincipal(principalID string, generation uint64, state PrincipalState) (Principal, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	principal, err := e.principalAtGeneration(principalID, generation)
	if err != nil {
		return Principal{}, err
	}
	valid := (principal.State == PrincipalStarting && state == PrincipalOwned) ||
		(principal.State == PrincipalOwned && state == PrincipalReady)
	if !valid {
		return Principal{}, reject(CodePrincipalProofRejected, "invalid principal state transition")
	}
	principal.State = state
	principal = e.storePrincipal(principal)
	return clonePrincipal(principal), nil
}

func (e *Engine) Principal(principalID string) (Principal, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	principal, found := e.principals[principalID]
	return clonePrincipal(principal), found
}

func (e *Engine) ActivePrincipal(principalID string) (Principal, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	principal, found := e.principals[principalID]
	if !found || e.disabledWorkspaces[principal.WorkspaceKey] || principal.State == PrincipalRevoked || principal.State == PrincipalPendingVerification {
		return Principal{}, false
	}
	return clonePrincipal(principal), true
}

func (e *Engine) ListActivePrincipals(workspaceKey string) []Principal {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := make([]Principal, 0)
	if e.disabledWorkspaces[workspaceKey] {
		return result
	}
	for _, principal := range e.principals {
		if principal.WorkspaceKey == workspaceKey && principal.State != PrincipalRevoked && principal.State != PrincipalPendingVerification {
			result = append(result, clonePrincipal(principal))
		}
	}
	sort.Slice(result, func(left, right int) bool { return result[left].ID < result[right].ID })
	return result
}

func (e *Engine) RevokePrincipal(principalID string, generation uint64) (Revocation, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	principal, err := e.principalAtGeneration(principalID, generation)
	if err != nil {
		return Revocation{}, err
	}
	if principal.State == PrincipalRevoked {
		return e.revocations[principalID], nil
	}
	now := e.now().UTC()
	revocation := Revocation{PrincipalID: principalID, Identity: principal.Identity(), Generation: generation, RevokedAt: now, Evidence: "principalRevoked"}
	e.revocations[principalID] = revocation
	principal.State = PrincipalRevoked
	e.storePrincipal(principal)
	e.invalidatePrincipalLocked(principalID)
	e.nextProofGeneration++
	return revocation, nil
}

func (e *Engine) InvalidatePrincipal(principalID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.invalidatePrincipalLocked(principalID)
	e.nextProofGeneration++
}

func (e *Engine) DisableWorkspace(workspaceKey string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.disabledWorkspaces[workspaceKey] = true
	for id, challenge := range e.challenges {
		if e.principals[challenge.principalID].WorkspaceKey == workspaceKey {
			delete(e.challenges, id)
		}
	}
	for id, connection := range e.connections {
		if e.principals[connection.principalID].WorkspaceKey == workspaceKey {
			delete(e.connections, id)
		}
	}
	e.nextProofGeneration++
}

func (e *Engine) EnableWorkspace(workspaceKey string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.disabledWorkspaces, workspaceKey)
	e.nextProofGeneration++
}

func (e *Engine) StartConnection(ctx context.Context, keyID string) (ConnectionChallenge, error) {
	if err := ctx.Err(); err != nil {
		return ConnectionChallenge{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now().UTC()
	e.pruneChallengesLocked(now)
	e.pruneConnectionsLocked(now)
	principalID, found := e.keyIndex[keyID]
	if !found {
		return ConnectionChallenge{}, reject(CodePrincipalUnknown, "no registered principal for key")
	}
	principal := e.principals[principalID]
	if principal.State == PrincipalPendingVerification {
		return ConnectionChallenge{}, reject(CodePrincipalPendingVerification, "operator confirmation is required")
	}
	if principal.State == PrincipalRevoked {
		return ConnectionChallenge{}, reject(CodePrincipalRevoked, "principal is revoked")
	}
	if e.disabledWorkspaces[principal.WorkspaceKey] {
		return ConnectionChallenge{}, reject(CodePrincipalProofRequired, "workspace is disabled")
	}
	for id, challenge := range e.challenges {
		if challenge.principalID == principalID {
			delete(e.challenges, id)
		}
	}
	connectionID, err := randomIdentifier(e.random, "conn_")
	if err != nil {
		return ConnectionChallenge{}, fmt.Errorf("auth: connection randomness: %w", err)
	}
	var nonceBytes [32]byte
	for {
		if _, err := io.ReadFull(e.random, nonceBytes[:]); err != nil {
			return ConnectionChallenge{}, fmt.Errorf("auth: nonce randomness: %w", err)
		}
		if _, reused := e.issuedServerNonces[nonceBytes]; !reused {
			break
		}
	}
	e.issuedServerNonces[nonceBytes] = struct{}{}
	expiresAt := now.Add(e.challengeTTL)
	e.challenges[connectionID] = &pendingChallenge{connectionID: connectionID, principalID: principalID, serverNonce: nonceBytes, expiresAt: expiresAt}
	return ConnectionChallenge{
		ConnectionID: connectionID, ServerNonce: base64.URLEncoding.EncodeToString(nonceBytes[:]),
		ProtocolVersion: ProtocolVersion, ProofAlgorithm: Algorithm, ExpiresAt: expiresAt,
	}, nil
}

func (e *Engine) VerifyConnectionProof(ctx context.Context, proof ConnectionProof) (ConnectionProofResult, error) {
	if err := ctx.Err(); err != nil {
		return ConnectionProofResult{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now().UTC()
	challenge, found := e.challenges[proof.ConnectionID]
	if !found {
		return ConnectionProofResult{}, reject(CodeConnectionNonceRejected, "connection challenge is not active")
	}
	if !now.Before(challenge.expiresAt) {
		delete(e.challenges, proof.ConnectionID)
		return ConnectionProofResult{}, reject(CodeConnectionNonceRejected, "connection challenge expired")
	}
	principal, found := e.principals[challenge.principalID]
	if !found || principal.State == PrincipalRevoked {
		return ConnectionProofResult{}, reject(CodePrincipalUnknown, "registered principal is not active")
	}
	proofIdentity := Identity{WorkspaceKey: proof.WorkspaceKey, SessionID: proof.SessionID, Role: proof.Role, PrincipalGeneration: proof.PrincipalGeneration, KeyID: proof.KeyID}
	if proofIdentity != principal.Identity() {
		return ConnectionProofResult{}, reject(CodePrincipalProofRejected, "connection identity does not match registration")
	}
	if e.disabledWorkspaces[principal.WorkspaceKey] {
		return ConnectionProofResult{}, reject(CodePrincipalProofRejected, "workspace is disabled")
	}
	serverNonce := append([]byte(nil), challenge.serverNonce[:]...)
	message, err := ConnectionProofBytes(proof, serverNonce)
	if err != nil {
		return ConnectionProofResult{}, err
	}
	signature, err := decodeBase64URL(proof.Signature, ed25519.SignatureSize)
	if err != nil || !ed25519.Verify(principal.PublicKey, message, signature) {
		return ConnectionProofResult{}, reject(CodePrincipalProofRejected, "connection signature mismatch")
	}
	clientNonceBytes, err := decodeBase64URL(proof.ClientNonce, 32)
	if err != nil {
		return ConnectionProofResult{}, reject(CodeConnectionNonceRejected, "invalid client nonce")
	}
	var clientNonce [32]byte
	copy(clientNonce[:], clientNonceBytes)
	if owner, reused := e.usedClientNonces[clientNonce]; reused && owner != proof.ConnectionID {
		return ConnectionProofResult{}, reject(CodeConnectionNonceRejected, "client nonce reuse")
	}
	if _, found := e.connections[proof.ConnectionID]; found {
		return ConnectionProofResult{}, reject(CodeConnectionNonceRejected, "connection proof reuse")
	}
	if err := e.fenceRoleClaimLocked(principal); err != nil {
		return ConnectionProofResult{}, err
	}
	generation := e.nextProofGeneration
	e.nextProofGeneration++
	issuedAt := now
	expiresAt := issuedAt.Add(e.proofTTL)
	e.connections[proof.ConnectionID] = &liveConnection{
		principalID: principal.ID, connectionID: proof.ConnectionID, proofGeneration: generation,
		clientNonce: clientNonce, issuedAt: issuedAt, expiresAt: expiresAt, history: make(map[uint64]int64),
	}
	e.usedClientNonces[clientNonce] = proof.ConnectionID
	delete(e.challenges, proof.ConnectionID)
	if principal.State == PrincipalPendingProof {
		verifiedAt := now
		principal.VerifiedAt = &verifiedAt
		principal.State = PrincipalStarting
		e.storePrincipal(principal)
	}
	return ConnectionProofResult{
		OK: true, ConnectionID: proof.ConnectionID, PrincipalGeneration: principal.PrincipalGeneration,
		ProofGeneration: generation, PrincipalState: principal.State, IssuedAt: issuedAt, ExpiresAt: expiresAt,
		EvidenceCode: "principalProofVerified",
	}, nil
}

func (e *Engine) VerifyConnectionProofJSON(ctx context.Context, encoded []byte) (ConnectionProofResult, error) {
	if len(encoded) > e.maxArguments {
		return ConnectionProofResult{}, reject(CodePrincipalProofRejected, "proof exceeds input limit")
	}
	if _, err := CanonicalizeJSON(encoded); err != nil {
		return ConnectionProofResult{}, err
	}
	var proof ConnectionProof
	if err := decodeStrictJSON(encoded, &proof); err != nil {
		return ConnectionProofResult{}, reject(CodePrincipalProofRejected, "invalid connection proof schema")
	}
	return e.VerifyConnectionProof(ctx, proof)
}

func (e *Engine) ActiveConnection(connectionID string) (AuthenticatedContext, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	connection, found := e.connections[connectionID]
	if !found || !e.now().UTC().Before(connection.expiresAt) {
		return AuthenticatedContext{}, false
	}
	principal, found := e.principals[connection.principalID]
	if !found || principal.State == PrincipalRevoked || principal.State == PrincipalPendingVerification ||
		principal.State == PrincipalPendingProof || e.disabledWorkspaces[principal.WorkspaceKey] ||
		!e.isCurrentRoleClaimLocked(principal) {
		return AuthenticatedContext{}, false
	}
	return e.contextForConnectionLocked(connection), true
}

func (e *Engine) ValidateContext(ctx context.Context) (AuthenticatedContext, error) {
	authenticated, err := RequireContext(ctx)
	if err != nil {
		return AuthenticatedContext{}, err
	}
	active, found := e.ActiveConnection(authenticated.ConnectionID)
	if !found {
		return AuthenticatedContext{}, reject(CodePrincipalProofRequired, "authenticated context is no longer active")
	}
	if authenticated.Identity() != active.Identity() || authenticated.PrincipalID != active.PrincipalID ||
		authenticated.ProofGeneration != active.ProofGeneration || authenticated.ClientNonce != active.ClientNonce {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "authenticated context binding mismatch")
	}
	return authenticated, nil
}

func (e *Engine) CloseConnection(connectionID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.connections, connectionID)
	delete(e.challenges, connectionID)
}

func (e *Engine) VerifyToolProof(ctx context.Context, method string, requestID RPCID, params any, proof ToolProof) (AuthenticatedContext, error) {
	canonical, err := CanonicalJSON(params)
	if err != nil {
		return AuthenticatedContext{}, err
	}
	value, err := parseCanonicalObject(canonical)
	if err != nil {
		return AuthenticatedContext{}, err
	}
	if _, hasProof := value["proof"]; hasProof {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "params must exclude the top-level proof member")
	}
	return e.verifyCanonicalToolProof(ctx, method, requestID, canonical, value, proof)
}

func (e *Engine) VerifyRequest(ctx context.Context, method string, requestID RPCID, arguments []byte, validate ParamsValidator) (AuthenticatedContext, error) {
	if len(arguments) == 0 || len(arguments) > e.maxArguments {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "request arguments exceed input limits")
	}
	canonicalEnvelope, err := CanonicalizeJSON(arguments)
	if err != nil {
		return AuthenticatedContext{}, err
	}
	envelope, err := parseCanonicalObject(canonicalEnvelope)
	if err != nil {
		return AuthenticatedContext{}, err
	}
	_, found := envelope["proof"]
	if !found {
		return AuthenticatedContext{}, reject(CodePrincipalProofRequired, "top-level request proof is required")
	}
	delete(envelope, "proof")
	params, err := appendCanonicalJSON(nil, map[string]any(envelope))
	if err != nil {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "params cannot be canonicalized")
	}
	if validate != nil {
		if err := validate(ctx, json.RawMessage(params)); err != nil {
			if CodeOf(err) != "" {
				return AuthenticatedContext{}, err
			}
			return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "params schema rejected")
		}
	}
	var rawObject map[string]json.RawMessage
	if err := json.Unmarshal(canonicalEnvelope, &rawObject); err != nil {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "invalid request envelope")
	}
	var proof ToolProof
	if err := decodeStrictJSON(rawObject["proof"], &proof); err != nil {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "invalid request proof schema")
	}
	return e.verifyCanonicalToolProof(ctx, method, requestID, params, envelope, proof)
}

func (e *Engine) verifyCanonicalToolProof(ctx context.Context, method string, requestID RPCID, params []byte, values map[string]any, proof ToolProof) (AuthenticatedContext, error) {
	if err := ctx.Err(); err != nil {
		return AuthenticatedContext{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now().UTC()
	connection, found := e.connections[proof.ConnectionID]
	if !found {
		if principalID, registered := e.keyIndex[proof.KeyID]; registered {
			principal := e.principals[principalID]
			if principal.State == PrincipalRevoked {
				return AuthenticatedContext{}, reject(CodePrincipalRevoked, "principal is revoked")
			}
			if !e.isCurrentRoleClaimLocked(principal) {
				return AuthenticatedContext{}, reject(CodePrincipalGenerationStale, "principal role claim is stale")
			}
		}
		return AuthenticatedContext{}, reject(CodePrincipalProofRequired, "active connection proof is required")
	}
	principal, found := e.principals[connection.principalID]
	if !found || principal.State == PrincipalPendingVerification || principal.State == PrincipalPendingProof {
		return AuthenticatedContext{}, reject(CodePrincipalPendingVerification, "principal activation is incomplete")
	}
	if principal.State == PrincipalRevoked {
		return AuthenticatedContext{}, reject(CodePrincipalRevoked, "principal is revoked")
	}
	if !e.isCurrentRoleClaimLocked(principal) {
		return AuthenticatedContext{}, reject(CodePrincipalGenerationStale, "principal no longer holds the current role claim")
	}
	if e.disabledWorkspaces[principal.WorkspaceKey] {
		return AuthenticatedContext{}, reject(CodePrincipalProofRequired, "workspace is disabled")
	}
	if !now.Before(connection.expiresAt) {
		delete(e.connections, proof.ConnectionID)
		return AuthenticatedContext{}, reject(CodePrincipalProofRequired, "connection proof expired")
	}
	if proof.SchemaVersion != SchemaVersion || proof.RequestSequence == 0 || proof.Algorithm != Algorithm || proof.KeyID != principal.KeyID {
		return AuthenticatedContext{}, reject(CodePrincipalProofRejected, "invalid request proof header")
	}
	if proof.ProofGeneration != connection.proofGeneration {
		if proof.ProofGeneration < connection.proofGeneration {
			return AuthenticatedContext{}, reject(CodePrincipalGenerationStale, "proof generation is stale")
		}
		return AuthenticatedContext{}, reject(CodeRequestReplayRejected, "proof generation is not current")
	}
	if proof.RequestSequence <= connection.lastSequence {
		return AuthenticatedContext{}, reject(CodeRequestReplayRejected, "request sequence is not increasing")
	}
	timestamp := time.UnixMilli(proof.TimestampMS)
	if timestamp.After(now.Add(e.clockSkew)) || now.Sub(timestamp) > e.replayWindow {
		return AuthenticatedContext{}, reject(CodeRequestReplayRejected, "request timestamp is outside replay policy")
	}
	if connection.lastSequence != 0 && proof.TimestampMS <= connection.lastTimestampMS {
		return AuthenticatedContext{}, reject(CodeRequestReplayRejected, "request timestamp is not increasing")
	}
	clientNonce, err := decodeBase64URL(proof.ClientNonce, 32)
	if err != nil || !bytes.Equal(clientNonce, connection.clientNonce[:]) {
		return AuthenticatedContext{}, reject(CodeConnectionNonceRejected, "request client nonce mismatch")
	}
	if err := validateAuthenticatedScope(principal, values); err != nil {
		return AuthenticatedContext{}, err
	}
	message := RequestProofMessage{
		SchemaVersion: proof.SchemaVersion, Method: method, RequestID: requestID,
		ConnectionID: proof.ConnectionID, RequestSequence: proof.RequestSequence,
		ProofGeneration: proof.ProofGeneration, ClientNonce: proof.ClientNonce,
		TimestampMS: proof.TimestampMS, Identity: principal.Identity(), Params: params,
	}
	if err := VerifyRequestSignature(principal.PublicKey, message, proof); err != nil {
		return AuthenticatedContext{}, err
	}
	connection.lastSequence = proof.RequestSequence
	connection.lastTimestampMS = proof.TimestampMS
	connection.history[proof.RequestSequence] = proof.TimestampMS
	connection.historyOrder = append(connection.historyOrder, proof.RequestSequence)
	e.pruneHistoryLocked(connection, now)
	return e.contextForConnectionLocked(connection), nil
}

func validateAuthenticatedScope(principal Principal, params map[string]any) error {
	for _, forbidden := range []string{"verifiedCaller", "claimEvidence", "authorizationFlag"} {
		if _, found := params[forbidden]; found {
			return reject(CodePrincipalProofRejected, "caller-authored authenticity evidence is not accepted")
		}
	}
	if value, found := params["workspaceKey"]; found {
		workspace, ok := value.(string)
		if !ok || workspace != principal.WorkspaceKey {
			return reject(CodeWorkspaceScopeRejected, "workspace selector does not match principal")
		}
	}
	if value, found := params["sessionId"]; found {
		session, ok := value.(string)
		if !ok || session != principal.SessionID {
			return reject(CodeWorkspaceScopeRejected, "session selector does not match principal")
		}
	}
	for _, field := range []string{"sender", "role"} {
		if value, found := params[field]; found {
			role, ok := value.(string)
			if !ok || Role(role) != principal.Role {
				return reject(CodePrincipalProofRejected, "role selector does not match principal")
			}
		}
	}
	return nil
}

func (e *Engine) contextForConnectionLocked(connection *liveConnection) AuthenticatedContext {
	principal := e.principals[connection.principalID]
	return AuthenticatedContext{
		PrincipalID: principal.ID, WorkspaceKey: principal.WorkspaceKey, SessionID: principal.SessionID,
		Role: principal.Role, PrincipalGeneration: principal.PrincipalGeneration, KeyID: principal.KeyID,
		ConnectionID: connection.connectionID, ProofGeneration: connection.proofGeneration,
		ClientNonce: base64.RawURLEncoding.EncodeToString(connection.clientNonce[:]), IssuedAt: connection.issuedAt,
		ExpiresAt: connection.expiresAt, RequestSequence: connection.lastSequence, TimestampMS: connection.lastTimestampMS,
	}
}

func (e *Engine) fenceRoleClaimLocked(principal Principal) error {
	scope := roleScope{workspaceKey: principal.WorkspaceKey, role: principal.Role}
	if current, found := e.roleClaims[scope]; found && current.principalID != principal.ID {
		if principal.PrincipalGeneration < current.generation {
			return reject(CodePrincipalGenerationStale, "role has a newer claim generation")
		}
		if principal.PrincipalGeneration == current.generation {
			return reject(CodePrincipalProofRejected, "role is already claimed")
		}
		e.invalidatePrincipalLocked(current.principalID)
	}
	e.roleClaims[scope] = roleClaim{principalID: principal.ID, generation: principal.PrincipalGeneration}
	return nil
}

func (e *Engine) isCurrentRoleClaimLocked(principal Principal) bool {
	current, found := e.roleClaims[roleScope{workspaceKey: principal.WorkspaceKey, role: principal.Role}]
	return found && current.principalID == principal.ID && current.generation == principal.PrincipalGeneration
}

func (e *Engine) principalAtGeneration(principalID string, generation uint64) (Principal, error) {
	principal, found := e.principals[principalID]
	if !found {
		return Principal{}, reject(CodePrincipalUnknown, "principal is not registered")
	}
	if generation < principal.PrincipalGeneration {
		return Principal{}, reject(CodePrincipalGenerationStale, "principal generation is stale")
	}
	if generation != principal.PrincipalGeneration {
		return Principal{}, reject(CodePrincipalProofRejected, "principal generation does not match")
	}
	return principal, nil
}

func (e *Engine) storePrincipal(principal Principal) Principal {
	principal.PublicKey = append(ed25519.PublicKey(nil), principal.PublicKey...)
	e.principals[principal.ID] = principal
	return principal
}

func clonePrincipal(principal Principal) Principal {
	principal.PublicKey = append(ed25519.PublicKey(nil), principal.PublicKey...)
	if principal.VerifiedAt != nil {
		verifiedAt := *principal.VerifiedAt
		principal.VerifiedAt = &verifiedAt
	}
	return principal
}

func (e *Engine) invalidatePrincipalLocked(principalID string) {
	principal := e.principals[principalID]
	scope := roleScope{workspaceKey: principal.WorkspaceKey, role: principal.Role}
	if current, found := e.roleClaims[scope]; found && current.principalID == principalID {
		delete(e.roleClaims, scope)
	}
	for id, challenge := range e.challenges {
		if challenge.principalID == principalID {
			delete(e.challenges, id)
		}
	}
	for id, connection := range e.connections {
		if connection.principalID == principalID {
			delete(e.connections, id)
		}
	}
}

func (e *Engine) pruneChallengesLocked(now time.Time) {
	for id, challenge := range e.challenges {
		if !now.Before(challenge.expiresAt) {
			delete(e.challenges, id)
		}
	}
}

func (e *Engine) pruneConnectionsLocked(now time.Time) {
	for id, connection := range e.connections {
		if !now.Before(connection.expiresAt.Add(e.replayWindow)) {
			delete(e.connections, id)
		}
	}
}

func (e *Engine) pruneHistoryLocked(connection *liveConnection, now time.Time) {
	cutoff := now.Add(-e.replayWindow).UnixMilli()
	kept := connection.historyOrder[:0]
	for _, sequence := range connection.historyOrder {
		timestamp := connection.history[sequence]
		if timestamp < cutoff {
			delete(connection.history, sequence)
			continue
		}
		kept = append(kept, sequence)
	}
	connection.historyOrder = kept
	for len(connection.historyOrder) > e.historyLimit {
		oldest := connection.historyOrder[0]
		delete(connection.history, oldest)
		connection.historyOrder = connection.historyOrder[1:]
	}
}

func randomIdentifier(source io.Reader, prefix string) (string, error) {
	var value [32]byte
	if _, err := io.ReadFull(source, value[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(value[:]), nil
}
