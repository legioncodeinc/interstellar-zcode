package operator

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestIdentityActivationReplayAndRevocation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(root, "state")
	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := workspace.NewManager(state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	binding, err := manager.Bind(workspace.BindInput{Identity: workspace.IdentityInput{SourceServerID: "zcode-desktop", WorkspacePath: root}, WorkspacePath: root, HostWorkspaceKey: "host", DisplayName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	actor, _ := manager.Workspace(binding.WorkspaceKey)
	binding, err = actor.Enable(workspace.ActivationEvidence{TrustPassed: true, LifecyclePassed: true, BidirectionalHistoryPassed: true, InteractiveCompatible: true, ConnectionGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	generated, err := bootstrap.Generate(state, filepath.Join(root, "identities"), binding, "sess_identity_test", auth.RoleTARS, 1)
	if err != nil {
		t.Fatal(err)
	}
	registration, err := bootstrap.Confirm(state, generated.Registration, bootstrap.HostObservation{SessionRegistered: true, WorkspaceMatchesBinding: true, ActivationEvidence: "nativeActivationObserved"})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := IssueProof(stateRoot, registration)
	if err != nil {
		t.Fatal(err)
	}
	identity, privateKey, err := clientauth.LoadIdentity(generated.IdentityFile)
	if err != nil {
		t.Fatal(err)
	}
	proof := auth.ConnectionProof{ConnectionID: pending.ConnectionID, ClientNonce: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration, KeyID: identity.KeyID, ProofAlgorithm: auth.Algorithm}
	nonce, err := decodeNonce(pending.ServerNonce)
	if err != nil {
		t.Fatal(err)
	}
	proof.Signature, err = auth.SignConnectionProof(privateKey, proof, nonce)
	if err != nil {
		t.Fatal(err)
	}
	proofPath := filepath.Join(root, "proof.json")
	encoded, _ := json.Marshal(proof)
	if err := os.WriteFile(proofPath, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := Activate(IdentityOptions{StateRoot: stateRoot, ProofPath: proofPath})
	if err != nil || preview.State != auth.PrincipalStarting || preview.Applied {
		t.Fatalf("preview: %#v %v", preview, err)
	}
	var current bootstrap.Registration
	if err := state.ReadJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), &current); err != nil || current.State != auth.PrincipalPendingProof {
		t.Fatalf("preview mutated registration: %#v %v", current, err)
	}
	activated, err := Activate(IdentityOptions{StateRoot: stateRoot, ProofPath: proofPath, Apply: true})
	if err != nil || activated.State != auth.PrincipalStarting || activated.HookObservation != "NOT_RUN" {
		t.Fatalf("activation: %#v %v", activated, err)
	}
	current = bootstrap.Registration{}
	if err := state.ReadJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), &current); err != nil || current.State != auth.PrincipalStarting {
		t.Fatalf("stored activation: %#v %v", current, err)
	}
	if _, err := Activate(IdentityOptions{StateRoot: stateRoot, ProofPath: proofPath, Apply: true}); err == nil {
		t.Fatal("activation proof replay accepted")
	}
	revocationPreview, err := Revoke(IdentityOptions{StateRoot: stateRoot, PrincipalID: registration.PrincipalID, Generation: 1})
	if err != nil || revocationPreview.Applied {
		t.Fatalf("revoke preview: %#v %v", revocationPreview, err)
	}
	current = bootstrap.Registration{}
	_ = state.ReadJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), &current)
	if current.State != auth.PrincipalStarting {
		t.Fatal("revocation preview mutated registration")
	}
	if failed, err := Revoke(IdentityOptions{StateRoot: stateRoot, PrincipalID: registration.PrincipalID, Generation: 1, Apply: true}); api.ErrorCode(err) != "principalRevocationFailed" || failed.RuntimeInvalidation != "NOT_RUN" {
		t.Fatalf("revocation without live fence reported success: %#v %v", failed, err)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, "projects", registration.WorkspaceKey, "receipts", "revocation-"+registration.PrincipalID+".json")); !os.IsNotExist(err) {
		t.Fatalf("failed revocation wrote success receipt: %v", err)
	}
	otherProofPath := "projects/" + registration.WorkspaceKey + "/proofs/other-principal.json"
	if err := state.WriteJSON(otherProofPath, auth.ConnectionChallenge{ConnectionID: "conn_other", ServerNonce: pending.ServerNonce, ProtocolVersion: auth.ProtocolVersion, ProofAlgorithm: auth.Algorithm, ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	calledID := ""
	calledGeneration := uint64(0)
	revoked, err := Revoke(IdentityOptions{StateRoot: stateRoot, PrincipalID: registration.PrincipalID, Generation: 1, Apply: true, LiveRevoke: func(principalID string, generation uint64) error {
		calledID, calledGeneration = principalID, generation
		return nil
	}})
	if err != nil || revoked.State != auth.PrincipalRevoked || revoked.RuntimeInvalidation != "VERIFIED" || calledID != registration.PrincipalID || calledGeneration != 1 {
		t.Fatalf("revocation: %#v %v, target=%s/%d", revoked, err, calledID, calledGeneration)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, filepath.FromSlash(otherProofPath))); err != nil {
		t.Fatalf("revocation invalidated another principal proof: %v", err)
	}
	var tombstone auth.Revocation
	if err := state.ReadJSON("projects/"+registration.WorkspaceKey+"/principals/"+registration.PrincipalID+"/revocation.json", &tombstone); err != nil || tombstone.PrincipalID != registration.PrincipalID {
		t.Fatalf("revocation tombstone: %#v %v", tombstone, err)
	}
	var activationReceipt IdentityResult
	if err := state.ReadJSON("projects/"+registration.WorkspaceKey+"/receipts/activation-"+registration.PrincipalID+".json", &activationReceipt); err != nil || activationReceipt.CreatedAt.IsZero() {
		t.Fatalf("activation receipt: %#v %v", activationReceipt, err)
	}
	_ = time.Now
}
