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

type hookReadBackend struct {
	testBackend
	routeStarted chan struct{}
	release      chan struct{}
}

func (b *hookReadBackend) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	if req.Method == "route" {
		close(b.routeStarted)
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return b.testBackend.Dispatch(ctx, req)
}

func TestRecipientCanCheckRosterDuringDesktopAdmission(t *testing.T) {
	s := NewService(nil)
	b := &hookReadBackend{routeStarted: make(chan struct{}), release: make(chan struct{})}
	const key = "ws1_aaaaaaaaaaaaaaaaaaaa"
	if err := s.Register(key, b); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	call := func(method string) <-chan error {
		done := make(chan error, 1)
		go func() { _, err := s.Handle(ctx, api.Request{WorkspaceKey: key, Method: method}); done <- err }()
		return done
	}
	route := call("route")
	<-b.routeStarted
	mutation := call("role_release")
	read := call("role_list")
	select {
	case err := <-read:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("roster lookup blocked by its own Desktop turn")
	}
	select {
	case <-mutation:
		t.Fatal("role mutation entered during send")
	default:
	}
	close(b.release)
	if err := <-route; err != nil {
		t.Fatal(err)
	}
	if err := <-mutation; err != nil {
		t.Fatal(err)
	}
}

func TestDetachFencesRequestsAndProbes(t *testing.T) {
	ctx := context.Background()
	s := NewService(nil)
	defer s.Close(ctx)
	a := &testBackend{dispatchStarted: make(chan struct{}), releaseDispatch: make(chan struct{})}
	b := &testBackend{}
	if s.Register("a", a) != nil || s.Register("b", b) != nil {
		t.Fatal("registration failed")
	}
	done := make(chan error, 1)
	go func() { _, err := s.Handle(ctx, api.Request{Method: "route", WorkspaceKey: "a"}); done <- err }()
	<-a.dispatchStarted
	removed := false
	persist := func() error { removed = true; return nil }
	if err := s.Detach(ctx, "a", persist); api.ErrorCode(err) != "workspaceBusy" || removed {
		t.Fatal("in-flight delivery did not block removal")
	}
	close(a.releaseDispatch)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.Detach(ctx, "a", func() error { return api.Reject("storageRejected") }); err == nil {
		t.Fatal("storage failure hidden")
	}
	if err := s.Detach(ctx, "a", persist); err != nil || !removed {
		t.Fatal("removal failed", err)
	}
	if _, err := s.Handle(ctx, api.Request{Method: "role_list", WorkspaceKey: "a"}); api.ErrorCode(err) != "workspaceUnknown" {
		t.Fatal("retired roster exposed")
	}
	s.probeAll(ctx)
	if a.probes != 0 || b.probes != 1 {
		t.Fatal("wrong workspace recovered")
	}
	if err := s.RegisterPrepared("a", &testBackend{}, func() error { return api.Reject("storageRejected") }); err == nil {
		t.Fatal("published unverified rebind")
	}
	if err := s.Register("a", &testBackend{}); err != nil {
		t.Fatal(err)
	}
}
