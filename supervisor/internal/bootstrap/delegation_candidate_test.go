package bootstrap

import (
	"crypto/ed25519"
	"encoding/base64"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

func TestDelegationAcceptsPendingKeyCandidateOnly(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	request := DelegationRequest{SchemaVersion: 1, Operation: "delegate-principal", DelegationID: "deleg_candidate_001", WorkspaceKey: "ws1_aaaaaaaaaaaaaaaaaaaa", Parent: DelegationParent{PrincipalID: "prin_test", Role: auth.RoleTARS, SessionID: "sess_tars", ClaimGeneration: 1}, Child: DelegationChild{SessionID: "sess_coop", Role: auth.RoleCOOP, PrincipalGeneration: 1, PublicKey: base64.RawURLEncoding.EncodeToString(public), ProofAlgorithm: auth.Algorithm, Scope: "fixture"}}
	registration, err := NewDelegationRegistration(request)
	if err != nil {
		t.Fatal(err)
	}
	candidate := registration
	candidate.State = auth.PrincipalPendingVerification
	if err := state.WriteJSON(RegistrationPath(candidate.WorkspaceKey, candidate.PrincipalID), candidate); err != nil {
		t.Fatal(err)
	}
	duplicate, err := CheckDelegation(state, request)
	if err != nil || duplicate {
		t.Fatalf("pending candidate was not admitted exactly once: duplicate=%t err=%v", duplicate, err)
	}
	candidate.State = auth.PrincipalPendingProof
	if err := state.WriteJSON(RegistrationPath(candidate.WorkspaceKey, candidate.PrincipalID), candidate); err != nil {
		t.Fatal(err)
	}
	if duplicate, err = CheckDelegation(state, request); err == nil || duplicate {
		t.Fatalf("independently active principal was allowed: duplicate=%t err=%v", duplicate, err)
	}
}
