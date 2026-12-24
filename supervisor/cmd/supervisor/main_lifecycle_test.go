package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
)

type fakeCoreServer struct {
	serve      func(context.Context) error
	serveDone  chan struct{}
	serveOnce  sync.Once
	closeCalls atomic.Int32
}

func (s *fakeCoreServer) Serve(ctx context.Context) error {
	if s.serveDone != nil {
		s.serveOnce.Do(func() { close(s.serveDone) })
	}
	return s.serve(ctx)
}

func (s *fakeCoreServer) Close() error {
	s.closeCalls.Add(1)
	return nil
}

type closeTrackingBackend struct{ closeCalls atomic.Int32 }

func (b *closeTrackingBackend) Dispatch(context.Context, api.Request) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}
func (b *closeTrackingBackend) Snapshot(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"state":"healthy"}`), nil
}
func (b *closeTrackingBackend) Close(context.Context) error {
	b.closeCalls.Add(1)
	return nil
}

func TestSuperviseCoreClosesServiceAfterIPCError(t *testing.T) {
	serveFailure := errors.New("ipc serve failure")
	server := &fakeCoreServer{serve: func(context.Context) error { return serveFailure }}
	service := core.NewService(nil)
	backend := &closeTrackingBackend{}
	if err := service.Register("ws1_ipcfailuretest0001", backend); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	tray := func(ctx context.Context, _ *core.Service, _ string, _ func()) error {
		<-ctx.Done()
		return nil
	}
	if err := superviseCore(ctx, stop, service, server, "/unused", true, tray); !errors.Is(err, serveFailure) {
		t.Fatalf("superviseCore error = %v", err)
	}
	if got := backend.closeCalls.Load(); got != 1 {
		t.Fatalf("backend close calls = %d, want 1", got)
	}
	if got := server.closeCalls.Load(); got != 1 {
		t.Fatalf("server close calls = %d, want 1", got)
	}
}

func TestSuperviseCoreClosesServiceAfterTrayError(t *testing.T) {
	trayFailure := errors.New("tray failure")
	server := &fakeCoreServer{serve: func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}}
	service := core.NewService(nil)
	backend := &closeTrackingBackend{}
	if err := service.Register("ws1_trayfailuretest01", backend); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	tray := func(context.Context, *core.Service, string, func()) error { return trayFailure }
	if err := superviseCore(ctx, stop, service, server, "/unused", true, tray); !errors.Is(err, trayFailure) {
		t.Fatalf("superviseCore error = %v", err)
	}
	if got := backend.closeCalls.Load(); got != 1 {
		t.Fatalf("backend close calls = %d, want 1", got)
	}
	if got := server.closeCalls.Load(); got != 1 {
		t.Fatalf("server close calls = %d, want 1", got)
	}
}

func TestSuperviseCoreConcurrentShutdownIsIdempotent(t *testing.T) {
	server := &fakeCoreServer{
		serveDone: make(chan struct{}),
		serve: func(ctx context.Context) error {
			<-ctx.Done()
			return nil
		},
	}
	service := core.NewService(nil)
	backend := &closeTrackingBackend{}
	if err := service.Register("ws1_concurrentshutdown", backend); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	result := make(chan error, 1)
	go func() { result <- superviseCore(ctx, stop, service, server, "/unused", false, nil) }()
	<-server.serveDone
	var callers sync.WaitGroup
	for range 32 {
		callers.Add(1)
		go func() {
			defer callers.Done()
			if _, err := service.Handle(context.Background(), api.Request{Method: "operator_shutdown"}); err != nil {
				t.Errorf("operator_shutdown: %v", err)
			}
		}()
	}
	callers.Wait()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if got := backend.closeCalls.Load(); got != 1 {
		t.Fatalf("backend close calls = %d, want 1", got)
	}
	if got := server.closeCalls.Load(); got != 1 {
		t.Fatalf("server close calls = %d, want 1", got)
	}
}

func TestLogsRootUsesMacOSLibraryLogs(t *testing.T) {
	stateRoot := "/Users/test/Library/Application Support/Interstellar Supervisor/state"
	want := "/Users/test/Library/Logs/Interstellar Supervisor"
	if got := logsRoot(stateRoot); got != want {
		t.Fatalf("logsRoot() = %q, want %q", got, want)
	}
}
