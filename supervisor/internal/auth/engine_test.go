package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

type testClient struct {
	privateKey  ed25519.PrivateKey
	principal   Principal
	challenge   ConnectionChallenge
	result      ConnectionProofResult
	clientNonce string
}

func newTestEngine(t *testing.T, now func() time.Time) *Engine {
	t.Helper()
	engine, err := NewEngine(Config{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func newTestClient(t *testing.T, engine *Engine, workspace string, role Role, generation uint64, nonce byte) testClient {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := PublicKeyID(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := engine.RegisterPrincipal(Principal{
		WorkspaceKey: workspace, SessionID: fmt.Sprintf("sess_%s_%d", role, generation),
		Role: role, PrincipalGeneration: generation, KeyID: keyID, PublicKey: publicKey,
	})
	if err != nil {
		t.Fatalf("register principal: %v", err)
	}
	return testClient{privateKey: privateKey, principal: principal, clientNonce: base64.RawURLEncoding.EncodeToString(stringOfByte(nonce))}
}

func stringOfByte(value byte) []byte {
	result := make([]byte, 32)
	for index := range result {
		result[index] = value
	}
	return result
}

func proveTestClient(t *testing.T, ctx context.Context, engine *Engine, client *testClient) {
	t.Helper()
	if client.result.OK {
		return
	}
	if client.principal.State == PrincipalPendingVerification {
		confirmed, err := engine.ConfirmPrincipal(client.principal.ID, client.principal.PrincipalGeneration)
		if err != nil {
			t.Fatalf("confirm principal: %v", err)
		}
		client.principal = confirmed
	}
	challenge, err := engine.StartConnection(ctx, client.principal.KeyID)
	if err != nil {
		t.Fatalf("start connection: %v", err)
	}
	client.challenge = challenge
	serverNonce, err := decodeBase64URL(challenge.ServerNonce, 32)
	if err != nil {
		t.Fatal(err)
	}
	proof := ConnectionProof{
		ConnectionID: challenge.ConnectionID, ClientNonce: client.clientNonce,
		WorkspaceKey: client.principal.WorkspaceKey, SessionID: client.principal.SessionID,
		Role: client.principal.Role, PrincipalGeneration: client.principal.PrincipalGeneration,
		KeyID: client.principal.KeyID, ProofAlgorithm: Algorithm,
	}
	proof.Signature, err = SignConnectionProof(client.privateKey, proof, serverNonce)
	if err != nil {
		t.Fatalf("sign connection proof: %v", err)
	}
	result, err := engine.VerifyConnectionProof(ctx, proof)
	if err != nil {
		t.Fatalf("verify connection proof: %v", err)
	}
	client.result = result
	client.principal, _ = engine.Principal(client.principal.ID)
	if client.principal.State == PrincipalStarting {
		client.principal, err = engine.TransitionPrincipal(client.principal.ID, client.principal.PrincipalGeneration, PrincipalOwned)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func signTestRequest(t *testing.T, client testClient, method string, requestID RPCID, params any, sequence uint64, timestamp int64) ToolProof {
	t.Helper()
	canonical, err := CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	message := RequestProofMessage{
		SchemaVersion: SchemaVersion, Method: method, RequestID: requestID,
		ConnectionID: client.result.ConnectionID, RequestSequence: sequence,
		ProofGeneration: client.result.ProofGeneration, ClientNonce: client.clientNonce,
		TimestampMS: timestamp, Identity: client.principal.Identity(), Params: canonical,
	}
	proof, err := SignToolProof(client.privateKey, message)
	if err != nil {
		t.Fatalf("sign tool request: %v", err)
	}
	return proof
}

func requestEnvelope(t *testing.T, params any, proof ToolProof) []byte {
	t.Helper()
	canonical, err := CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &envelope); err != nil {
		t.Fatal(err)
	}
	proofJSON, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	envelope["proof"] = proofJSON
	encoded, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func requireCode(t *testing.T, err error, code Code) {
	t.Helper()
	if CodeOf(err) != code {
		t.Fatalf("got error %v (code %q), want %q", err, CodeOf(err), code)
	}
}

func TestConnectionLifecycleAndTypedRequestProof(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(1797238445314)
	engine := newTestEngine(t, func() time.Time { return now })
	client := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleTARS, 4, 1)
	if _, err := engine.StartConnection(ctx, client.principal.KeyID); CodeOf(err) != CodePrincipalPendingVerification {
		t.Fatalf("unconfirmed principal started connection: %v", err)
	}
	unknownKey := "ed25519_AAAAAAAAAAAAAAAAAAAAAA"
	if _, err := engine.StartConnection(ctx, unknownKey); CodeOf(err) != CodePrincipalUnknown {
		t.Fatalf("unknown key accepted: %v", err)
	}
	proveTestClient(t, ctx, engine, &client)
	if client.result.ProofGeneration != 1 || client.result.EvidenceCode != "principalProofVerified" {
		t.Fatalf("unexpected proof result: %+v", client.result)
	}
	params := map[string]any{"workspaceKey": client.principal.WorkspaceKey, "sender": "TARS", "targetRole": "COOP", "text": "signed route"}
	proof := signTestRequest(t, client, "route", IntegerRPCID(1), params, 1, now.UnixMilli())
	authenticated, err := engine.VerifyToolProof(ctx, "route", IntegerRPCID(1), params, proof)
	if err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if authenticated.Identity() != client.principal.Identity() || authenticated.RequestSequence != 1 {
		t.Fatalf("unexpected authenticated identity: %+v", authenticated)
	}
	if _, err := engine.VerifyToolProof(ctx, "route", IntegerRPCID(1), params, proof); CodeOf(err) != CodeRequestReplayRejected {
		t.Fatalf("replay accepted: %v", err)
	}
	if _, err := engine.VerifyToolProof(ctx, "route", StringRPCID("1"), params, proof); err == nil {
		t.Fatal("integer proof accepted with string request ID")
	}
	proof = signTestRequest(t, client, "route", StringRPCID("1"), params, 2, now.Add(time.Millisecond).UnixMilli())
	if _, err := engine.VerifyRequest(ctx, "route", StringRPCID("1"), requestEnvelope(t, params, proof), nil); err != nil {
		t.Fatalf("typed raw request rejected: %v", err)
	}
	withContext := WithAuthenticatedContext(ctx, authenticated)
	fromContext, err := RequireContext(withContext)
	if err != nil || fromContext.ConnectionID != authenticated.ConnectionID {
		t.Fatalf("authenticated context round trip failed: %+v, %v", fromContext, err)
	}
	if _, err := RequireContext(ctx); !errors.Is(err, &Error{Code: CodePrincipalProofRequired}) {
		t.Fatalf("unauthenticated context accepted: %v", err)
	}
}

func TestCrossClientScopeAndNonceReuseRejected(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(1797238445314)
	engine := newTestEngine(t, func() time.Time { return now })
	clientA := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleCOOP, 1, 10)
	clientB := newTestClient(t, engine, "ws1_1123456789abcdef0123", RoleBRAND, 1, 11)
	proveTestClient(t, ctx, engine, &clientA)
	proveTestClient(t, ctx, engine, &clientB)

	foreignWorkspace := map[string]any{"workspaceKey": clientB.principal.WorkspaceKey, "sender": "COOP"}
	proof := signTestRequest(t, clientA, "route", IntegerRPCID(1), foreignWorkspace, 1, now.UnixMilli())
	_, err := engine.VerifyToolProof(ctx, "route", IntegerRPCID(1), foreignWorkspace, proof)
	requireCode(t, err, CodeWorkspaceScopeRejected)

	impersonation := map[string]any{"workspaceKey": clientA.principal.WorkspaceKey, "sender": "TARS", "claimEvidence": "nativeActivationObserved"}
	proof = signTestRequest(t, clientA, "role_claim", IntegerRPCID(2), impersonation, 1, now.UnixMilli())
	_, err = engine.VerifyToolProof(ctx, "role_claim", IntegerRPCID(2), impersonation, proof)
	requireCode(t, err, CodePrincipalProofRejected)

	valid := map[string]any{"workspaceKey": clientA.principal.WorkspaceKey, "sender": "COOP"}
	proof = signTestRequest(t, clientA, "route", IntegerRPCID(3), valid, 1, now.UnixMilli())
	if _, err := engine.VerifyToolProof(ctx, "route", IntegerRPCID(3), valid, proof); err != nil {
		t.Fatalf("failed adversarial attempts consumed a valid request: %v", err)
	}
	active, found := engine.ActiveConnection(clientA.result.ConnectionID)
	if !found {
		t.Fatal("active connection disappeared")
	}
	if err := active.AuthorizeMailbox(active.WorkspaceKey, RoleCOOP, ""); err != nil {
		t.Fatalf("mailbox role recipient rejected: %v", err)
	}
	requireCode(t, active.AuthorizeMailbox(active.WorkspaceKey, RoleTARS, ""), CodeMailboxConsumerRejected)
	requireCode(t, active.AuthorizeMailbox(clientB.principal.WorkspaceKey, RoleCOOP, ""), CodeMailboxConsumerRejected)

	nonceReuse := newTestClient(t, engine, "ws1_2123456789abcdef0123", RoleMOON, 1, 10)
	confirmed, err := engine.ConfirmPrincipal(nonceReuse.principal.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	nonceReuse.principal = confirmed
	challenge, err := engine.StartConnection(ctx, nonceReuse.principal.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	nonceReuse.challenge = challenge
	serverNonce, _ := decodeBase64URL(challenge.ServerNonce, 32)
	connectionProof := ConnectionProof{ConnectionID: challenge.ConnectionID, ClientNonce: nonceReuse.clientNonce, WorkspaceKey: nonceReuse.principal.WorkspaceKey, SessionID: nonceReuse.principal.SessionID, Role: nonceReuse.principal.Role, PrincipalGeneration: 1, KeyID: nonceReuse.principal.KeyID, ProofAlgorithm: Algorithm}
	connectionProof.Signature, err = SignConnectionProof(nonceReuse.privateKey, connectionProof, serverNonce)
	if err != nil {
		t.Fatal(err)
	}
	_, err = engine.VerifyConnectionProof(ctx, connectionProof)
	requireCode(t, err, CodeConnectionNonceRejected)
}

func TestReplayRevocationExpiryAndRestartFailClosed(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(1797238445314)
	engine, err := NewEngine(Config{Now: func() time.Time { return now }, RequestHistoryLimit: 2})
	if err != nil {
		t.Fatal(err)
	}
	client := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleRANGER, 3, 22)
	proveTestClient(t, ctx, engine, &client)
	params := map[string]any{"workspaceKey": client.principal.WorkspaceKey}

	valid := signTestRequest(t, client, "workspace_status", IntegerRPCID(1), params, 1, now.UnixMilli())
	if _, err := engine.VerifyToolProof(ctx, "workspace_status", IntegerRPCID(1), params, valid); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		sequence  uint64
		timestamp int64
		nonce     string
	}{
		{name: "duplicate sequence", sequence: 1, timestamp: now.Add(time.Millisecond).UnixMilli(), nonce: client.clientNonce},
		{name: "equal timestamp", sequence: 2, timestamp: now.UnixMilli(), nonce: client.clientNonce},
		{name: "stale timestamp", sequence: 2, timestamp: now.Add(-6 * time.Minute).UnixMilli(), nonce: client.clientNonce},
		{name: "future skew", sequence: 2, timestamp: now.Add(6 * time.Second).UnixMilli(), nonce: client.clientNonce},
		{name: "wrong nonce", sequence: 2, timestamp: now.Add(time.Millisecond).UnixMilli(), nonce: base64.RawURLEncoding.EncodeToString(stringOfByte(99))},
	} {
		t.Run(test.name, func(t *testing.T) {
			proof := signTestRequest(t, client, "workspace_status", IntegerRPCID(2), params, test.sequence, test.timestamp)
			proof.ClientNonce = test.nonce
			if test.name == "wrong nonce" {
				message := RequestProofMessage{SchemaVersion: 1, Method: "workspace_status", RequestID: IntegerRPCID(2), ConnectionID: client.result.ConnectionID, RequestSequence: test.sequence, ProofGeneration: client.result.ProofGeneration, ClientNonce: test.nonce, TimestampMS: test.timestamp, Identity: client.principal.Identity(), Params: []byte(`{"workspaceKey":"ws1_0123456789abcdef0123"}`)}
				proof, err = SignToolProof(client.privateKey, message)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := engine.VerifyToolProof(ctx, "workspace_status", IntegerRPCID(2), params, proof); err == nil {
				t.Fatal("invalid replay fence accepted")
			}
		})
	}
	for sequence := uint64(2); sequence <= 4; sequence++ {
		proof := signTestRequest(t, client, "workspace_status", IntegerRPCID(int64(sequence)), params, sequence, now.Add(time.Duration(sequence)*time.Millisecond).UnixMilli())
		if _, err := engine.VerifyToolProof(ctx, "workspace_status", IntegerRPCID(int64(sequence)), params, proof); err != nil {
			t.Fatalf("sequence %d rejected after failed attempts: %v", sequence, err)
		}
	}
	engine.mu.Lock()
	historyLength := len(engine.connections[client.result.ConnectionID].history)
	engine.mu.Unlock()
	if historyLength > 2 {
		t.Fatalf("replay history is unbounded: %d", historyLength)
	}

	oldProof := signTestRequest(t, client, "workspace_status", IntegerRPCID(5), params, 5, now.Add(5*time.Millisecond).UnixMilli())
	if _, err := engine.RevokePrincipal(client.principal.ID, 3); err != nil {
		t.Fatal(err)
	}
	_, err = engine.VerifyToolProof(ctx, "workspace_status", IntegerRPCID(5), params, oldProof)
	requireCode(t, err, CodePrincipalRevoked)

	restarted := newTestEngine(t, func() time.Time { return now })
	if restarted.InstanceGeneration() == engine.InstanceGeneration() {
		t.Fatal("restart reused instance generation")
	}
	clientAfterRestart := testClient{privateKey: client.privateKey, principal: client.principal, clientNonce: client.clientNonce}
	clientAfterRestart.principal.State = PrincipalPendingVerification
	clientAfterRestart.principal.VerifiedAt = nil
	clientAfterRestart.principal.PublicKey = append(ed25519.PublicKey(nil), client.principal.PublicKey...)
	registered, err := restarted.RegisterPrincipal(clientAfterRestart.principal)
	if err != nil {
		t.Fatal(err)
	}
	clientAfterRestart.principal = registered
	proveTestClient(t, ctx, restarted, &clientAfterRestart)
	_, err = restarted.VerifyToolProof(ctx, "workspace_status", IntegerRPCID(5), params, oldProof)
	requireCode(t, err, CodePrincipalProofRequired)

	expiringClient := newTestClient(t, restarted, "ws1_3123456789abcdef0123", RoleCASE, 1, 33)
	proveTestClient(t, ctx, restarted, &expiringClient)
	now = now.Add(121 * time.Second)
	expiredProof := signTestRequest(t, expiringClient, "workspace_status", IntegerRPCID(1), map[string]any{}, 1, now.UnixMilli())
	_, err = restarted.VerifyToolProof(ctx, "workspace_status", IntegerRPCID(1), map[string]any{}, expiredProof)
	requireCode(t, err, CodePrincipalProofRequired)
}

func TestNewerRoleClaimInvalidatesOldPrincipal(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(1797238445314)
	engine := newTestEngine(t, func() time.Time { return now })
	workspace := "ws1_0123456789abcdef0123"
	oldClient := newTestClient(t, engine, workspace, RoleCOOP, 1, 41)
	proveTestClient(t, ctx, engine, &oldClient)
	oldRequest := signTestRequest(t, oldClient, "role_release", IntegerRPCID(1), map[string]any{"workspaceKey": workspace, "role": "COOP"}, 1, now.UnixMilli())
	newClient := newTestClient(t, engine, workspace, RoleCOOP, 2, 42)
	proveTestClient(t, ctx, engine, &newClient)
	_, err := engine.VerifyToolProof(ctx, "role_release", IntegerRPCID(1), map[string]any{"workspaceKey": workspace, "role": "COOP"}, oldRequest)
	requireCode(t, err, CodePrincipalGenerationStale)
	confirmed, err := engine.ConfirmPrincipal(oldClient.principal.ID, 1)
	_ = confirmed
	_ = err
	if challenge, startErr := engine.StartConnection(ctx, oldClient.principal.KeyID); startErr == nil {
		serverNonce, _ := decodeBase64URL(challenge.ServerNonce, 32)
		proof := ConnectionProof{ConnectionID: challenge.ConnectionID, ClientNonce: base64.RawURLEncoding.EncodeToString(stringOfByte(43)), WorkspaceKey: workspace, SessionID: oldClient.principal.SessionID, Role: RoleCOOP, PrincipalGeneration: 1, KeyID: oldClient.principal.KeyID, ProofAlgorithm: Algorithm}
		proof.Signature, _ = SignConnectionProof(oldClient.privateKey, proof, serverNonce)
		_, startErr = engine.VerifyConnectionProof(ctx, proof)
		requireCode(t, startErr, CodePrincipalGenerationStale)
	}
}

func TestStrictRequestEnvelopeFailuresDoNotConsumeSequence(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(1797238445314)
	engine := newTestEngine(t, func() time.Time { return now })
	client := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleLADY, 1, 55)
	proveTestClient(t, ctx, engine, &client)
	params := map[string]any{"unexpected": true}
	proof := signTestRequest(t, client, "route", IntegerRPCID(1), params, 1, now.UnixMilli())
	validator := func(context.Context, json.RawMessage) error { return errors.New("unknown field") }
	_, err := engine.VerifyRequest(ctx, "route", IntegerRPCID(1), requestEnvelope(t, params, proof), validator)
	requireCode(t, err, CodePrincipalProofRejected)
	if _, err := engine.VerifyRequest(ctx, "route", IntegerRPCID(1), requestEnvelope(t, params, proof), nil); err != nil {
		t.Fatalf("schema rejection consumed request sequence: %v", err)
	}
}

func TestDisabledWorkspaceNeedsFreshProofAfterRebind(t *testing.T) {
	ctx := context.Background()
	now := time.UnixMilli(1797238445314)
	e := newTestEngine(t, func() time.Time { return now })
	key := "ws1_0123456789abcdef0123"
	a := newTestClient(t, e, key, RoleTARS, 1, 12)
	b := newTestClient(t, e, "ws1_1123456789abcdef0123", RoleCOOP, 1, 13)
	proveTestClient(t, ctx, e, &a)
	proveTestClient(t, ctx, e, &b)
	old := a.result.ConnectionID
	e.DisableWorkspace(key)
	if _, ok := e.ActivePrincipal(a.principal.ID); ok || len(e.ListActivePrincipals(key)) != 0 {
		t.Fatal("access remained active")
	}
	if _, err := e.StartConnection(ctx, a.principal.KeyID); err == nil {
		t.Fatal("disabled identity admitted")
	}
	if _, ok := e.ActiveConnection(b.result.ConnectionID); !ok {
		t.Fatal("other connection lost")
	}
	e.EnableWorkspace(key)
	if _, ok := e.ActiveConnection(old); ok {
		t.Fatal("old proof survived")
	}
	a.result = ConnectionProofResult{}
	a.clientNonce = base64.RawURLEncoding.EncodeToString(stringOfByte(14))
	proveTestClient(t, ctx, e, &a)
	if _, ok := e.ActiveConnection(a.result.ConnectionID); !ok {
		t.Fatal("fresh proof rejected")
	}
}
