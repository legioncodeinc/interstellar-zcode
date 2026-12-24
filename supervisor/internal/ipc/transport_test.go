//go:build darwin

package ipc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

type handler struct{ generation uint64 }

func (h handler) Generation() uint64 { return h.generation }
func (h handler) Handle(_ context.Context, req api.Request) (json.RawMessage, error) {
	if req.Method == "invokePrivate" {
		return nil, api.Reject("principalProofRequired")
	}
	return api.JSON(map[string]any{"method": req.Method, "generation": req.Generation})
}

func TestSameUserRoundTripAndSingleInstance(t *testing.T) {
	root := shortTempDir(t)
	server, err := Listen(root, 41, os.Getpid(), handler{generation: 41})
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(context.Background())
	defer server.Close()
	if _, err := Listen(root, 42, os.Getpid(), handler{generation: 42}); api.ErrorCode(err) != "instanceConflict" {
		t.Fatalf("second instance error %v", err)
	}
	generation, err := CurrentGeneration(root)
	if err != nil || generation != 41 {
		t.Fatalf("generation %d %v", generation, err)
	}
	client := &Client{Root: root, Generation: generation}
	result, err := client.Dispatch(context.Background(), api.Request{ProtocolVersion: 1, Method: "status"})
	if err != nil {
		t.Fatal(err)
	}
	if string(result) != `{"generation":41,"method":"status"}` {
		t.Fatalf("unexpected result %s", result)
	}
	if _, err := client.Dispatch(context.Background(), api.Request{ProtocolVersion: 1, Method: "invokePrivate"}); api.ErrorCode(err) != "principalProofRequired" {
		t.Fatalf("unexpected error %v", err)
	}
	stale := &Client{Root: root, Generation: 40}
	if _, err := stale.Dispatch(context.Background(), api.Request{ProtocolVersion: 1, Generation: 40, Method: "status"}); api.ErrorCode(err) != "staleGeneration" {
		t.Fatalf("stale generation accepted: %v", err)
	}
}

func TestDeadOwnedLockRecoveryWithoutUnknownProcessTermination(t *testing.T) {
	root := shortTempDir(t)
	if err := os.MkdirAll(filepath.Join(root, "control"), 0o700); err != nil {
		t.Fatal(err)
	}
	lock := `{"schemaVersion":1,"generation":1,"pid":99999999}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "control", "core.lock"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	instance := `{"schemaVersion":1,"generation":49,"pid":99999999}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "control", "instance.json"), []byte(instance), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := Listen(root, 50, os.Getpid(), handler{generation: 50})
	if err != nil {
		t.Fatal(err)
	}
	generation, err := CurrentGeneration(root)
	if err != nil || generation != 50 {
		t.Fatalf("recovered generation = %d, %v", generation, err)
	}
	if _, err := Listen(root, 51, os.Getpid(), handler{generation: 51}); api.ErrorCode(err) != "instanceConflict" {
		t.Fatalf("second live instance error = %v", err)
	}
	generation, err = CurrentGeneration(root)
	if err != nil || generation != 50 {
		t.Fatalf("live generation metadata changed to %d, %v", generation, err)
	}
	go server.Serve(context.Background())
	time.Sleep(10 * time.Millisecond)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "is-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}
