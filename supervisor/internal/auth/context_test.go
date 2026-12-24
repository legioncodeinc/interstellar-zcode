package auth

import (
	"context"
	"testing"
	"time"
)

func TestAuthenticatedContextRevocationAndTampering(t *testing.T) {
	now := time.UnixMilli(1797238445314)
	engine := newTestEngine(t, func() time.Time { return now })
	client := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleOWEL, 1, 88)
	proveTestClient(t, context.Background(), engine, &client)
	authenticated, found := engine.ActiveConnection(client.result.ConnectionID)
	if !found {
		t.Fatal("connection is not active")
	}
	ctx := WithAuthenticatedContext(context.Background(), authenticated)
	if _, err := engine.ValidateContext(ctx); err != nil {
		t.Fatalf("valid authenticated context rejected: %v", err)
	}
	tampered := authenticated
	tampered.Role = RoleTARS
	if _, err := engine.ValidateContext(WithAuthenticatedContext(context.Background(), tampered)); CodeOf(err) != CodePrincipalProofRejected {
		t.Fatalf("tampered context accepted: %v", err)
	}
	if _, err := engine.RevokePrincipal(client.principal.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ValidateContext(ctx); CodeOf(err) != CodePrincipalProofRequired {
		t.Fatalf("revoked context accepted: %v", err)
	}
}
