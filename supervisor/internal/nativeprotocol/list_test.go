package nativeprotocol

import (
	"context"
	"errors"
	"testing"
)

func TestListSessionsAcceptsObservedTopLevelArray(t *testing.T) {
	connection, server, serverSide := connectionPair(t, testConfig())
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "session/list")
		if err != nil {
			done <- err
			return
		}
		var query struct {
			Limit int `json:"limit"`
		}
		if err := decodeStrict(request.params, &query); err != nil || query.Limit != 200 {
			done <- errors.New("discovery must inspect the bounded global registry")
			return
		}
		done <- respond(server, request, []any{
			map[string]any{"sessionId": "00000000-0000-4000-8000-000000000000", "status": "idle", "title": "Legacy", "workspace": map[string]string{"workspacePath": "/other", "workspaceKey": "ws1_other"}},
			map[string]any{"sessionId": "sess_test", "status": "ready", "title": "Bound", "createdAt": 1, "traceId": "safe-fixture", "workspace": map[string]string{"workspacePath": "/workspace", "workspaceKey": "ws1_0123456789abcdef0123"}},
		})
	}()
	result, err := connection.ListSessions(context.Background(), testConfig().Workspace, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result[0].SessionID != "sess_test" {
		t.Fatal("bad projection")
	}
	if err := connection.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitServer(t, done)
	_ = serverSide.Close()
}
