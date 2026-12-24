package auth

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentReplayAndRevocationAreAtomic(t *testing.T) {
	now := time.UnixMilli(1797238445314)
	engine := newTestEngine(t, func() time.Time { return now })
	client := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleKIPP, 1, 101)
	proveTestClient(t, context.Background(), engine, &client)
	params := map[string]any{"workspaceKey": client.principal.WorkspaceKey}
	proof := signTestRequest(t, client, "keepalive", IntegerRPCID(1), params, 1, now.UnixMilli())
	runDuplicates := func(proof ToolProof, id int64) int32 {
		var successes atomic.Int32
		var wait sync.WaitGroup
		for index := 0; index < 20; index++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				if _, err := engine.VerifyToolProof(context.Background(), "keepalive", IntegerRPCID(id), params, proof); err == nil {
					successes.Add(1)
				}
			}()
		}
		wait.Wait()
		return successes.Load()
	}
	if successes := runDuplicates(proof, 1); successes != 1 {
		t.Fatalf("duplicate requests succeeded %d times, want exactly one", successes)
	}
	proof = signTestRequest(t, client, "keepalive", IntegerRPCID(2), params, 2, now.Add(time.Millisecond).UnixMilli())
	start := make(chan struct{})
	var successes atomic.Int32
	var wait sync.WaitGroup
	for index := 0; index < 20; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			if _, err := engine.VerifyToolProof(context.Background(), "keepalive", IntegerRPCID(2), params, proof); err == nil {
				successes.Add(1)
			}
		}()
	}
	wait.Add(1)
	go func() {
		defer wait.Done()
		<-start
		_, _ = engine.RevokePrincipal(client.principal.ID, 1)
	}()
	close(start)
	wait.Wait()
	if got := successes.Load(); got > 1 {
		t.Fatalf("revoked duplicate proof succeeded %d times", got)
	}
	if _, err := engine.VerifyToolProof(context.Background(), "keepalive", IntegerRPCID(2), params, proof); CodeOf(err) != CodePrincipalRevoked {
		t.Fatalf("proof remained usable after revocation: %v", err)
	}
}
