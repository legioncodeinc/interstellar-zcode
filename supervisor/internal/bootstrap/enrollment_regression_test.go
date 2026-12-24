package bootstrap

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
)

func TestGenerateRegistrationFailureRemovesOnlyOwnedIdentity(t *testing.T) {
	fixture := newDelegationFixture(t, "generate_cleanup")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clientRoot := filepath.Join(root, "identities")
	sibling := filepath.Join(clientRoot, "prin_unrelated", "identity.json")
	if err := os.MkdirAll(filepath.Dir(sibling), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sibling, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	failedPrincipalID := ""
	_, err = generate(fixture.state, clientRoot, fixture.binding, fixture.child.SessionID, fixture.child.Role, fixture.child.PrincipalGeneration, func(_ string, value any) error {
		failedPrincipalID = value.(Registration).PrincipalID
		return errors.New("injected registration write failure")
	})
	if api.ErrorCode(err) != "storageRejected" {
		t.Fatalf("registration write failure = %v", err)
	}
	if failedPrincipalID == "" {
		t.Fatal("registration writer was not called")
	}
	if _, err := os.Stat(filepath.Join(clientRoot, failedPrincipalID)); !os.IsNotExist(err) {
		t.Fatalf("owned private identity directory remains: %v", err)
	}
	data, err := os.ReadFile(sibling)
	if err != nil || string(data) != "unrelated" {
		t.Fatalf("unrelated identity was damaged: %q %v", data, err)
	}
}

func TestRestorePromotesOnlyCompletedProofStates(t *testing.T) {
	for _, test := range []struct {
		name      string
		state     auth.PrincipalState
		wantState auth.PrincipalState
		wantError string
	}{
		{name: "pending_verification", state: auth.PrincipalPendingVerification, wantState: auth.PrincipalPendingVerification},
		{name: "pending_proof", state: auth.PrincipalPendingProof, wantState: auth.PrincipalPendingVerification},
		{name: "starting", state: auth.PrincipalStarting, wantState: auth.PrincipalPendingProof},
		{name: "owned", state: auth.PrincipalOwned, wantState: auth.PrincipalPendingProof},
		{name: "ready", state: auth.PrincipalReady, wantState: auth.PrincipalPendingProof},
		{name: "unknown", state: auth.PrincipalState("invented"), wantError: "principalProofRejected"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDelegationFixture(t, "restore_"+test.name)
			registration, err := NewDelegationRegistration(fixture.request)
			if err != nil {
				t.Fatal(err)
			}
			registration.State = test.state
			if err := fixture.state.WriteJSON(RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), registration); err != nil {
				t.Fatal(err)
			}
			engine, err := auth.NewEngine(auth.Config{})
			if err != nil {
				t.Fatal(err)
			}
			err = Restore(fixture.state, engine)
			if test.wantError != "" {
				if api.ErrorCode(err) != test.wantError {
					t.Fatalf("Restore error = %v, want %q", err, test.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("Restore failed: %v", err)
			}
			principal, found := engine.Principal(registration.PrincipalID)
			if !found || principal.State != test.wantState {
				t.Fatalf("restored principal = %+v, found=%t", principal, found)
			}
		})
	}
}
