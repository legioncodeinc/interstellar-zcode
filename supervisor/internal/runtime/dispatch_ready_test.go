package runtime

import (
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
)

func TestClaimAcceptsReadyPrincipal(t *testing.T) {
	fixture := newRuntimeFixture(t)
	client := fixture.clients["a:coop"]
	principalID, err := auth.PrincipalID(client.identity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.engine.TransitionPrincipal(principalID, client.identity.PrincipalGeneration, auth.PrincipalReady); err != nil {
		t.Fatal(err)
	}
	if _, err := client.call(fixture.ctx, "role_claim", map[string]any{
		"sessionId": client.identity.SessionID, "role": client.identity.Role,
		"claimGeneration": 2,
	}); err != nil {
		t.Fatalf("ready principal claim was rejected after roster mutation: %v", err)
	}
	principal, found := fixture.engine.Principal(principalID)
	if !found || principal.State != auth.PrincipalReady {
		t.Fatalf("ready principal was unexpectedly transitioned: %+v, found=%t", principal, found)
	}
}
