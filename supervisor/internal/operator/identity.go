package operator

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type PendingProof struct {
	PrincipalID      string              `json:"principalId"`
	State            auth.PrincipalState `json:"state"`
	ConnectionID     string              `json:"connectionId"`
	ServerNonce      string              `json:"serverNonce"`
	ProofAlgorithm   string              `json:"proofAlgorithm"`
	ExpiresAt        time.Time           `json:"expiresAt"`
	EvidenceCode     string              `json:"evidenceCode"`
	RegistrationFile string              `json:"registrationFile"`
	LiveVerification string              `json:"liveVerification"`
}

func IssueProof(stateRoot string, registration bootstrap.Registration) (PendingProof, error) {
	if registration.State != auth.PrincipalPendingProof {
		return PendingProof{}, api.Reject("principalProofRejected")
	}
	state, err := openState(stateRoot)
	if err != nil {
		return PendingProof{}, err
	}
	connectionBytes := make([]byte, 18)
	nonce := make([]byte, 32)
	if _, err := rand.Read(connectionBytes); err != nil {
		return PendingProof{}, api.Reject("principalProofRejected")
	}
	if _, err := rand.Read(nonce); err != nil {
		return PendingProof{}, api.Reject("principalProofRejected")
	}
	now := time.Now().UTC()
	challenge := auth.ConnectionChallenge{
		ConnectionID: "conn_" + hex.EncodeToString(connectionBytes),
		ServerNonce:  base64.URLEncoding.EncodeToString(nonce), ProtocolVersion: auth.ProtocolVersion,
		ProofAlgorithm: auth.Algorithm, ExpiresAt: now.Add(2 * time.Minute),
	}
	if err := state.WriteJSON("projects/"+registration.WorkspaceKey+"/proofs/"+challenge.ConnectionID+".json", challenge); err != nil {
		return PendingProof{}, api.Reject("storageRejected")
	}
	result := PendingProof{
		PrincipalID: registration.PrincipalID, State: auth.PrincipalPendingProof,
		ConnectionID: challenge.ConnectionID, ServerNonce: challenge.ServerNonce,
		ProofAlgorithm: challenge.ProofAlgorithm, ExpiresAt: challenge.ExpiresAt,
		EvidenceCode:     "principalPendingVerification",
		RegistrationFile: bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID),
		LiveVerification: "NOT_RUN",
	}
	if err := state.WriteJSON("projects/"+registration.WorkspaceKey+"/receipts/enroll-"+registration.PrincipalID+".json", result); err != nil {
		return PendingProof{}, api.Reject("storageRejected")
	}
	return result, nil
}

type IdentityOptions struct {
	StateRoot    string
	ProofPath    string
	DelegationID string
	PrincipalID  string
	Generation   uint64
	Apply        bool
	// LiveRevoke invalidates generation, challenges, and connections for exactly
	// one principal in the running auth engine before success is reported.
	LiveRevoke func(principalID string, generation uint64) error
}

type IdentityResult struct {
	SchemaVersion       int                 `json:"schemaVersion"`
	Operation           string              `json:"operation"`
	PrincipalID         string              `json:"principalId"`
	WorkspaceKey        string              `json:"workspaceKey,omitempty"`
	SessionID           string              `json:"sessionId,omitempty"`
	Role                auth.Role           `json:"role,omitempty"`
	State               auth.PrincipalState `json:"state"`
	PrincipalGeneration uint64              `json:"principalGeneration,omitempty"`
	ProofGeneration     uint64              `json:"proofGeneration,omitempty"`
	EvidenceCode        string              `json:"evidenceCode"`
	Applied             bool                `json:"applied"`
	HookObservation     string              `json:"hookObservation"`
	RuntimeInvalidation string              `json:"runtimeInvalidation"`
	CreatedAt           time.Time           `json:"createdAt"`
}

func registrationForProof(state *store.Store, proof auth.ConnectionProof) (bootstrap.Registration, error) {
	rows, err := state.List("projects/" + proof.WorkspaceKey + "/principals")
	if err != nil {
		return bootstrap.Registration{}, api.Reject("principalProofRequired")
	}
	for _, row := range rows {
		if !row.Directory {
			continue
		}
		var registration bootstrap.Registration
		path := bootstrap.RegistrationPath(proof.WorkspaceKey, row.Name)
		if err := state.ReadJSON(path, &registration); err != nil {
			continue
		}
		encoded, _ := json.Marshal(registration)
		validated, err := bootstrap.ReadRegistration(state, encoded)
		if err != nil {
			return bootstrap.Registration{}, api.Reject("principalProofRejected")
		}
		if validated.KeyID == proof.KeyID && validated.WorkspaceKey == proof.WorkspaceKey && validated.SessionID == proof.SessionID && validated.Role == proof.Role && validated.PrincipalGeneration == proof.PrincipalGeneration {
			return validated, nil
		}
	}
	return bootstrap.Registration{}, api.Reject("principalProofRequired")
}

func decodeNonce(value string) ([]byte, error) {
	decoded, err := base64.URLEncoding.DecodeString(value)
	if err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	decoded, err = base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return nil, api.Reject("connectionNonceRejected")
	}
	return decoded, nil
}

func Activate(options IdentityOptions) (IdentityResult, error) {
	result := IdentityResult{SchemaVersion: 1, Operation: "activate", Applied: options.Apply, State: auth.PrincipalPendingProof, EvidenceCode: "principalPendingVerification", HookObservation: "NOT_RUN", RuntimeInvalidation: "NOT_RUN", CreatedAt: time.Now().UTC()}
	state, err := openState(options.StateRoot)
	if err != nil {
		return result, err
	}
	var proof auth.ConnectionProof
	if err := decodeStrictFile(options.ProofPath, 65536, &proof); err != nil {
		return result, api.Reject("principalProofRejected")
	}
	registration, err := registrationForProof(state, proof)
	if err != nil {
		return result, err
	}
	result.PrincipalID, result.WorkspaceKey, result.SessionID, result.Role, result.PrincipalGeneration = registration.PrincipalID, registration.WorkspaceKey, registration.SessionID, registration.Role, registration.PrincipalGeneration
	if registration.State != auth.PrincipalPendingProof || proof.ProofAlgorithm != auth.Algorithm {
		return result, api.Reject("principalProofRejected")
	}
	if options.DelegationID != "" {
		identity := auth.Identity{WorkspaceKey: registration.WorkspaceKey, SessionID: registration.SessionID, Role: registration.Role, PrincipalGeneration: registration.PrincipalGeneration, KeyID: registration.KeyID}
		record, err := bootstrap.DelegationForIdentity(state, identity)
		if err != nil || record.DelegationID != options.DelegationID || record.ChildPrincipalID != registration.PrincipalID {
			return result, api.Reject("delegationRejected")
		}
		result.Operation = "activate-delegation"
	} else if registration.Role != auth.RoleTARS {
		return result, api.Reject("principalProofRejected")
	}
	var challenge auth.ConnectionChallenge
	if err := state.ReadJSON("projects/"+registration.WorkspaceKey+"/proofs/"+proof.ConnectionID+".json", &challenge); err != nil {
		return result, api.Reject("connectionNonceRejected")
	}
	now := time.Now().UTC()
	if challenge.ConnectionID != proof.ConnectionID || challenge.ProofAlgorithm != auth.Algorithm || now.After(challenge.ExpiresAt) {
		return result, api.Reject("connectionNonceRejected")
	}
	serverNonce, err := decodeNonce(challenge.ServerNonce)
	if err != nil {
		return result, err
	}
	message, err := auth.ConnectionProofBytes(proof, serverNonce)
	if err != nil {
		return result, api.Reject("principalProofRejected")
	}
	signature, err := base64.RawURLEncoding.DecodeString(proof.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return result, api.Reject("principalProofRejected")
	}
	publicKey, err := base64.RawURLEncoding.DecodeString(registration.PublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize || !ed25519.Verify(publicKey, message, signature) {
		return result, api.Reject("principalProofRejected")
	}
	clientNonce, err := base64.RawURLEncoding.DecodeString(proof.ClientNonce)
	if err != nil || len(clientNonce) != 32 {
		return result, api.Reject("connectionNonceRejected")
	}
	result.State, result.ProofGeneration, result.EvidenceCode = auth.PrincipalStarting, 1, "principalProofVerified"
	if !options.Apply {
		return result, nil
	}
	manager, err := workspace.NewManager(state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	if err != nil {
		return result, api.Reject("storageRejected")
	}
	actor, err := manager.Workspace(registration.WorkspaceKey)
	if err != nil {
		return result, api.Reject("principalProofRejected")
	}
	roster, binding := actor.Roster(), actor.Binding()
	if !binding.Enabled || !binding.InteractiveCompatible {
		return result, api.Reject("workspaceVerificationRequired")
	}
	claimGeneration := roster.Generation + 1
	for _, claim := range roster.Claims {
		if claim.Role == string(registration.Role) && claim.SessionID == registration.SessionID {
			claimGeneration = claim.ClaimGeneration
			break
		}
	}
	claim, err := actor.Claim(workspace.ClaimEvidence{WorkspaceKey: registration.WorkspaceKey, SessionID: registration.SessionID, Role: string(registration.Role), ClaimGeneration: claimGeneration, ConnectionGeneration: binding.ConnectionGeneration, ObservedAt: now})
	if err != nil || claim.State != "starting" {
		return result, api.Reject("principalProofRejected")
	}
	registration.State, registration.EvidenceCode, registration.VerifiedAt = auth.PrincipalStarting, "principalProofVerified", &now
	if err := state.WriteJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), registration); err != nil {
		return result, api.Reject("storageRejected")
	}
	if err := state.WriteJSON("projects/"+registration.WorkspaceKey+"/receipts/activation-"+registration.PrincipalID+".json", result); err != nil {
		return result, api.Reject("storageRejected")
	}
	if err := state.Remove("projects/" + registration.WorkspaceKey + "/proofs/" + proof.ConnectionID + ".json"); err != nil {
		return result, api.Reject("storageRejected")
	}
	return result, nil
}

func Revoke(options IdentityOptions) (IdentityResult, error) {
	result := IdentityResult{SchemaVersion: 1, Operation: "revoke", PrincipalID: options.PrincipalID, Applied: options.Apply, EvidenceCode: "principalRevocationPreview", RuntimeInvalidation: "NOT_RUN", HookObservation: "NOT_RUN", CreatedAt: time.Now().UTC()}
	state, err := openState(options.StateRoot)
	if err != nil {
		return result, err
	}
	projects, err := state.List("projects")
	if err != nil {
		return result, api.Reject("principalProofRejected")
	}
	var registration bootstrap.Registration
	found := false
	for _, project := range projects {
		if !project.Directory {
			continue
		}
		var candidate bootstrap.Registration
		if err := state.ReadJSON(bootstrap.RegistrationPath(project.Name, options.PrincipalID), &candidate); err != nil {
			continue
		}
		if found || candidate.PrincipalID != options.PrincipalID {
			return result, api.Reject("principalConflict")
		}
		registration, found = candidate, true
		result.WorkspaceKey = project.Name
	}
	if !found || registration.PrincipalGeneration != options.Generation || options.Generation == 0 {
		return result, api.Reject("principalProofRejected")
	}
	result.SessionID, result.Role, result.PrincipalGeneration, result.State = registration.SessionID, registration.Role, options.Generation, auth.PrincipalRevoked
	if !options.Apply {
		return result, nil
	}
	revocation := auth.Revocation{PrincipalID: registration.PrincipalID, Identity: auth.Identity{WorkspaceKey: registration.WorkspaceKey, SessionID: registration.SessionID, Role: registration.Role, PrincipalGeneration: registration.PrincipalGeneration, KeyID: registration.KeyID}, Generation: options.Generation, RevokedAt: result.CreatedAt, Evidence: "principalRevoked"}
	if err := state.WriteJSON("projects/"+registration.WorkspaceKey+"/principals/"+registration.PrincipalID+"/revocation.json", revocation); err != nil {
		return result, api.Reject("storageRejected")
	}
	registration.State, registration.EvidenceCode = auth.PrincipalRevoked, "principalRevoked"
	if err := state.WriteJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), registration); err != nil {
		return result, api.Reject("storageRejected")
	}
	if options.LiveRevoke == nil {
		return result, api.Reject("principalRevocationFailed")
	}
	if err := options.LiveRevoke(registration.PrincipalID, options.Generation); err != nil {
		return result, api.Reject("principalRevocationFailed")
	}
	result.EvidenceCode, result.RuntimeInvalidation = "principalRevoked", "VERIFIED"
	return result, state.WriteJSON("projects/"+registration.WorkspaceKey+"/receipts/revocation-"+registration.PrincipalID+".json", result)
}
