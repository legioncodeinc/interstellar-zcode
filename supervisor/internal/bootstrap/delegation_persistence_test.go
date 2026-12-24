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

func TestSaveDelegationRepairsPartialWritesOnRetry(t *testing.T) {
	fixture := newDelegationFixture(t, "partial_retry")
	registration, err := NewDelegationRegistration(fixture.request)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.state.WriteJSON(RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), registration); err != nil {
		t.Fatal(err)
	}
	if _, duplicate, err := SaveDelegation(fixture.state, fixture.request); err != nil || duplicate {
		t.Fatalf("missing delegation record was not repaired: duplicate=%t err=%v", duplicate, err)
	}
	if err := fixture.state.Remove(delegationReceiptPath(fixture.request.WorkspaceKey, fixture.request.DelegationID)); err != nil {
		t.Fatal(err)
	}
	if _, duplicate, err := SaveDelegation(fixture.state, fixture.request); err != nil || !duplicate {
		t.Fatalf("matching delegation replay failed: duplicate=%t err=%v", duplicate, err)
	}
	var receipt DelegationReceipt
	if err := fixture.state.ReadJSON(delegationReceiptPath(fixture.request.WorkspaceKey, fixture.request.DelegationID), &receipt); err != nil {
		t.Fatalf("missing receipt was not repaired: %v", err)
	}
	if receipt.DelegationID != fixture.request.DelegationID || receipt.RequestHash == "" || receipt.CreatedAt.IsZero() {
		t.Fatalf("repaired receipt is incomplete: %+v", receipt)
	}
}

func TestCheckDelegationRepairsRegistrationOnlyState(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	registration, err := NewDelegationRegistration(fixture.request)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.state.WriteJSON(RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), registration); err != nil {
		t.Fatal(err)
	}
	if err := RecordDelegationRuntimeAcceptance(fixture.state, fixture.request); err != nil {
		t.Fatal(err)
	}
	duplicate, err := CheckDelegation(fixture.state, fixture.request)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate {
		t.Fatal("registration-only state unexpectedly looked like a completed delegation")
	}
	if _, duplicate, err := SaveDelegation(fixture.state, fixture.request); err != nil || duplicate {
		t.Fatalf("command preflight blocked exact registration repair: duplicate=%t err=%v", duplicate, err)
	}
}
