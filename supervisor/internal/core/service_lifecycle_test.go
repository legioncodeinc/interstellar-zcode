package core

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

type lifecycleProbeBackend struct {
	testBackend
	started chan struct{}
	effects chan string
	release chan struct{}
	starts  atomic.Int32
}

func (b *lifecycleProbeBackend) Probe(ctx context.Context) {
	b.starts.Add(1)
	b.started <- struct{}{}
	select {
	case <-ctx.Done():
		b.effects <- "probe-cancelled"
	case <-b.release:
		b.effects <- "external-side-effect"
	}
}

func (b *lifecycleProbeBackend) Close(context.Context) error {
	b.effects <- "backend-closed"
	return nil
}

func TestOperatorCheckHonorsPauseCloseAndSingleFlight(t *testing.T) {
	backend := &lifecycleProbeBackend{
		started: make(chan struct{}, 4),
		effects: make(chan string, 8),
		release: make(chan struct{}),
	}
	service := NewService(nil)
	if err := service.Register("ws1_lifecycleprobe00001", backend); err != nil {
		t.Fatal(err)
	}
	service.SetPaused(true)
	if _, err := service.Handle(context.Background(), api.Request{Method: "operator_check"}); api.ErrorCode(err) != "lifecyclePaused" {
		t.Fatalf("paused operator_check error = %v", err)
	}
	if got := backend.starts.Load(); got != 0 {
		t.Fatalf("paused check started %d probes", got)
	}
	service.SetPaused(false)
	if _, err := service.Handle(context.Background(), api.Request{Method: "operator_check"}); err != nil {
		t.Fatal(err)
	}
	awaitProbeStart(t, backend.started)
	if _, err := service.Handle(context.Background(), api.Request{Method: "operator_check"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-backend.started:
		t.Fatal("repeated operator_check stacked another sweep")
	case <-time.After(25 * time.Millisecond):
	}
	service.SetPaused(true)
	awaitProbeEvent(t, backend.effects, "probe-cancelled")
	service.probeMu.Lock()
	probeDone := service.probeDone
	service.probeMu.Unlock()
	awaitProbeFinished(t, probeDone)
	service.SetPaused(false)
	if _, err := service.Handle(context.Background(), api.Request{Method: "operator_check"}); err != nil {
		t.Fatal(err)
	}
	awaitProbeStart(t, backend.started)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Close(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	awaitProbeEvent(t, backend.effects, "probe-cancelled")
	awaitProbeEvent(t, backend.effects, "backend-closed")
	if _, err := service.Handle(context.Background(), api.Request{Method: "operator_check"}); api.ErrorCode(err) != "supervisorUnavailable" {
		t.Fatalf("closed operator_check error = %v", err)
	}
	if got := backend.starts.Load(); got != 2 {
		t.Fatalf("probe starts = %d, want 2", got)
	}
	select {
	case effect := <-backend.effects:
		t.Fatalf("unexpected external side effect: %s", effect)
	default:
	}
}

func awaitProbeStart(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("probe did not start")
	}
}

func awaitProbeFinished(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("probe did not finish")
	}
}

func awaitProbeEvent(t *testing.T, effects <-chan string, want string) {
	t.Helper()
	select {
	case got := <-effects:
		if got != want {
			t.Fatalf("external event = %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %q", want)
	}
}
