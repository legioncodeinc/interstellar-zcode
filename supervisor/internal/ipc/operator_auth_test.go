package ipc

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

type operatorTestHandler struct {
	mu    sync.Mutex
	calls int
}

func (h *operatorTestHandler) Generation() uint64 { return 7 }

func (h *operatorTestHandler) Handle(context.Context, api.Request) (json.RawMessage, error) {
	h.mu.Lock()
	h.calls++
	h.mu.Unlock()
	return api.JSON(map[string]any{"ok": true})
}

func TestOperatorTransportRejectsSameUserWithoutProof(t *testing.T) {
	handler := &operatorTestHandler{}
	temporary, err := os.MkdirTemp("", "ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(temporary)
	root, err := filepath.EvalSymlinks(temporary)
	if err != nil {
		t.Fatal(err)
	}
	server, err := Listen(root, 7, 1, handler)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(context.Background()) }()
	defer server.Close()
	conn, err := net.Dial("unix", server.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(conn).Encode(api.Request{ProtocolVersion: api.ProtocolVersion, Generation: 7, Method: "operator_shutdown"})
	_ = conn.(*net.UnixConn).CloseWrite()
	var response api.Response
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if response.Error == nil || response.Error.Code != "principalProofRequired" {
		t.Fatalf("unauthenticated response = %#v", response)
	}
	handler.mu.Lock()
	calls := handler.calls
	handler.mu.Unlock()
	if calls != 0 {
		t.Fatalf("unauthenticated request reached handler %d times", calls)
	}
	client := &Client{Root: server.root, Generation: 7}
	if _, err := client.Dispatch(context.Background(), api.Request{Method: "operator_check"}); err != nil {
		t.Fatalf("authenticated operator transport failed: %v", err)
	}
}
