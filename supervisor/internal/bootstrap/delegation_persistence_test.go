package bootstrap

import (
	"crypto/ed25519"
	"encoding/base64"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestSaveDelegationPromotesExactlyOnePendingCandidate(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	request := DelegationRequest{SchemaVersion: 1, Operation: "delegate-principal", DelegationID: "deleg_persistence_001", WorkspaceKey: "ws1_aaaaaaaaaaaaaaaaaaaa", Parent: DelegationParent{PrincipalID: "prin_test", Role: auth.RoleTARS, SessionID: "sess_tars", ClaimGeneration: 1}, Child: DelegationChild{SessionID: "sess_coop", Role: auth.RoleCOOP, PrincipalGeneration: 1, PublicKey: base64.RawURLEncoding.EncodeToString(public), ProofAlgorithm: auth.Algorithm, Scope: "fixture"}}
	registration, err := NewDelegationRegistration(request)
	if err != nil {
		t.Fatal(err)
	}
	candidate := registration
	candidate.State = auth.PrincipalPendingVerification
	if err := state.WriteJSON(RegistrationPath(candidate.WorkspaceKey, candidate.PrincipalID), candidate); err != nil {
		t.Fatal(err)
	}
	roster := workspace.Roster{SchemaVersion: 1, WorkspaceKey: request.WorkspaceKey, Generation: 1, Claims: []workspace.Claim{{Role: string(request.Parent.Role), SessionID: request.Parent.SessionID, State: "owned", ClaimGeneration: 1}}}
	if err := state.WriteJSON("projects/"+request.WorkspaceKey+"/roster.json", roster); err != nil {
		t.Fatal(err)
	}
	_, duplicate, err := SaveDelegation(state, request)
	if err != nil || duplicate {
		t.Fatalf("exact pending candidate was rejected: duplicate=%t err=%v", duplicate, err)
	}
	var stored Registration
	if err := state.ReadJSON(RegistrationPath(candidate.WorkspaceKey, candidate.PrincipalID), &stored); err != nil || stored.State != auth.PrincipalPendingProof {
		t.Fatalf("candidate did not advance to pending proof: %+v err=%v", stored, err)
	}
	_, duplicate, err = SaveDelegation(state, request)
	if err != nil || !duplicate {
		t.Fatalf("delegation replay was not idempotent: duplicate=%t err=%v", duplicate, err)
	}
}
