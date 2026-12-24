package core

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

type testBackend struct {
	mu              sync.Mutex
	methods         []string
	delay           time.Duration
	probes          int
	dispatchStarted chan struct{}
	releaseDispatch chan struct{}
}

func (b *testBackend) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	if b.dispatchStarted != nil {
		close(b.dispatchStarted)
	}
	if b.releaseDispatch != nil {
		select {
		case <-b.releaseDispatch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if b.delay > 0 {
		select {
		case <-time.After(b.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	b.mu.Lock()
	b.methods = append(b.methods, req.Method)
	b.mu.Unlock()
	return api.JSON(map[string]any{"ok": true, "workspaceKey": req.WorkspaceKey})
}
func (b *testBackend) Snapshot(context.Context) (json.RawMessage, error) {
	return api.JSON(map[string]any{"ready": true})
}
func (b *testBackend) Close(context.Context) error { return nil }
func (b *testBackend) Probe(context.Context) {
	b.mu.Lock()
	b.probes++
	b.mu.Unlock()
}

func TestWorkspaceIsolationAndIndependentScheduling(t *testing.T) {
	service := NewService(nil)
	a := &testBackend{}
	b := &testBackend{}
	if err := service.Register("ws1_aaaaaaaaaaaaaaaaaaaa", a); err != nil {
		t.Fatal(err)
	}
	if err := service.Register("ws1_bbbbbbbbbbbbbbbbbbbb", b); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Handle(context.Background(), api.Request{Method: "route"}); api.ErrorCode(err) != "workspaceScopeRejected" {
		t.Fatalf("unexpected error %v", err)
	}
	if _, err := service.Handle(context.Background(), api.Request{Method: "route", WorkspaceKey: "ws1_aaaaaaaaaaaaaaaaaaaa"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Handle(context.Background(), api.Request{Method: "route", WorkspaceKey: "ws1_bbbbbbbbbbbbbbbbbbbb"}); err != nil {
		t.Fatal(err)
	}
	if len(a.methods) != 1 || len(b.methods) != 1 {
		t.Fatalf("workspace calls leaked: %#v %#v", a.methods, b.methods)
	}
	service.probeAll(context.Background())
	if a.probes != 1 || b.probes != 1 {
		t.Fatalf("scheduler missed backend: %d %d", a.probes, b.probes)
	}
}

func TestWorkspaceFailuresDoNotShareLocks(t *testing.T) {
	service := NewService(nil)
	a := &testBackend{dispatchStarted: make(chan struct{}), releaseDispatch: make(chan struct{})}
	b := &testBackend{}
	_ = service.Register("ws1_aaaaaaaaaaaaaaaaaaaa", a)
	_ = service.Register("ws1_bbbbbbbbbbbbbbbbbbbb", b)
	aFinished := make(chan error, 1)
	go func() {
		_, err := service.Handle(context.Background(), api.Request{Method: "route", WorkspaceKey: "ws1_aaaaaaaaaaaaaaaaaaaa"})
		aFinished <- err
	}()
	<-a.dispatchStarted
	bFinished := make(chan error, 1)
	go func() {
		_, err := service.Handle(context.Background(), api.Request{Method: "route", WorkspaceKey: "ws1_bbbbbbbbbbbbbbbbbbbb"})
		bFinished <- err
	}()
	select {
	case err := <-bFinished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("workspace B blocked on workspace A")
	}
	close(a.releaseDispatch)
	if err := <-aFinished; err != nil {
		t.Fatal(err)
	}
}
