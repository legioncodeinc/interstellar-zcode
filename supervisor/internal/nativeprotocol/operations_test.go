package nativeprotocol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

func respond(server *codec, request message, result any) error {
	return server.writeMessage(map[string]any{"id": request.id, "result": result})
}

func TestLifecycleHistoryAndExplicitSend(t *testing.T) {
	config := testConfig()
	config.ModelResolver = ModelResolverFunc(func(_ context.Context, selection ModelSelection) error {
		if selection.ProviderID != "provider/main" || selection.ModelID != "model/main" || selection.Options.ReasoningLevel != "high" {
			return errors.New("unexpected model")
		}
		return nil
	})
	connection, server, serverSide := connectionPair(t, config)
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "session/list")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"sessions": []any{
			map[string]any{"sessionId": "sess_other", "status": "ready", "title": "Other", "workspace": map[string]string{"workspacePath": "/other", "workspaceKey": "ws1_other"}},
			map[string]any{"sessionId": "sess_test", "status": "unloaded", "title": "Bound", "workspace": map[string]string{"workspacePath": "/workspace", "workspaceKey": "ws1_0123456789abcdef0123"}},
		}}); err != nil {
			done <- err
			return
		}

		request, err = readMethod(server, "session/lifecycle/getState")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"sessionId": "sess_test", "state": "unloaded", "generation": 0, "revision": 0, "lastError": nil}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/lifecycle/ensureReady")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"completed": true}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/lifecycle/getState")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"sessionId": "sess_test", "state": "ready", "generation": 2, "revision": 3, "lastError": nil}); err != nil {
			done <- err
			return
		}

		request, err = readMethod(server, "provider/refreshRegistry")
		if err != nil {
			done <- err
			return
		}
		var refresh struct {
			Reason string `json:"reason"`
		}
		if err := decodeStrict(request.params, &refresh); err != nil || refresh.Reason == "" {
			done <- errors.New("provider refresh reason missing")
			return
		}
		if err := respond(server, request, map[string]bool{"refreshed": true}); err != nil {
			done <- err
			return
		}

		request, err = readMethod(server, "session/messages")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"messages": []any{
			map[string]any{"info": map[string]any{"messageId": "msg_visible", "sessionId": "sess_test", "role": "user", "agent": "fixture", "model": "model/fixture", "semantics": map[string]any{}, "source": "fixture", "system": []any{}, "time": map[string]any{"created": 1}, "tools": map[string]any{}, "synthetic": false, "visibility": "visible", "metadata": map[string]string{"inputId": "input-1"}}, "parts": []any{map[string]string{"type": "text", "text": "Visible body"}}},
			map[string]any{"info": map[string]any{"messageId": "msg_hidden", "sessionId": "sess_test", "role": "assistant", "synthetic": false, "visibility": false}, "parts": []any{map[string]string{"type": "text", "text": "Hidden body"}}},
			map[string]any{"info": map[string]any{"messageId": "msg_synthetic", "sessionId": "sess_test", "role": "assistant", "synthetic": true, "visibility": true, "metadata": map[string]string{}}, "parts": []any{map[string]string{"type": "text", "text": "Synthetic body"}}},
		}}); err != nil {
			done <- err
			return
		}

		request, err = readMethod(server, "session/events")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"events": []any{
			map[string]any{"eventId": "evt_1", "type": "lifecycle/changed", "sessionId": "sess_test", "timestamp": 1797238445314, "seq": 101, "traceId": "trace-1", "payload": map[string]any{"state": "ready"}},
			map[string]any{"eventId": "evt_2", "type": "message/visible", "sessionId": "sess_test", "timestamp": 1797238445315, "seq": 102, "traceId": "trace-2", "payload": map[string]any{"messageId": "msg_visible"}},
		}}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/events")
		if err != nil {
			done <- err
			return
		}
		var eventParams struct {
			SessionID string `json:"sessionId"`
			AfterSeq  uint64 `json:"afterSeq"`
			Limit     int    `json:"limit"`
		}
		if err := decodeStrict(request.params, &eventParams); err != nil || eventParams.AfterSeq != 102 {
			done <- errors.New("event cursor was not exclusive")
			return
		}
		if err := respond(server, request, map[string]any{"events": []any{}}); err != nil {
			done <- err
			return
		}

		request, err = readMethod(server, "provider/refreshRegistry")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]bool{"refreshed": true}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/read")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"settings": map[string]any{"model": map[string]any{"available": []any{map[string]any{"ref": map[string]any{"providerId": "provider/main", "modelId": "model/main"}, "reasoning": map[string]any{"levels": []any{map[string]any{"value": "high", "label": "high"}}, "defaultLevel": "high"}}}}}}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/send")
		if err != nil {
			done <- err
			return
		}
		var sendParams struct {
			SessionID      string         `json:"sessionId"`
			Content        string         `json:"content"`
			ToolDenylist   []string       `json:"toolDenylist"`
			ModelSelection ModelSelection `json:"modelSelection"`
		}
		if err := decodeStrict(request.params, &sendParams); err != nil || sendParams.Content != "Work body" || sendParams.ModelSelection.ProviderID != "provider/main" || len(sendParams.ToolDenylist) != 1 {
			done <- fmt.Errorf("invalid explicit send params")
			return
		}
		done <- respond(server, request, map[string]any{"accepted": true, "sessionId": "sess_test", "stateRevision": 4})
	}()

	sessions, err := connection.ListSessions(context.Background(), config.Workspace, 200)
	if err != nil || len(sessions) != 1 || sessions[0].SessionID != "sess_test" {
		t.Fatalf("exact workspace discovery failed: %#v, %v", sessions, err)
	}
	if _, err := connection.ListSessions(context.Background(), WorkspaceBinding{WorkspacePath: "/other", WorkspaceKey: "other"}, 1); errorCode(err) != CodeWorkspaceRejected {
		t.Fatalf("cross-scope discovery error = %v", err)
	}
	state, err := connection.LifecycleState(context.Background(), "sess_test")
	if err != nil || state.State != "unloaded" {
		t.Fatalf("unloaded state failed: %#v, %v", state, err)
	}
	ready, err := connection.EnsureReadyAndGetState(context.Background(), "sess_test")
	if err != nil || ready.Generation != 2 || ready.Revision != 3 || ready.State != "ready" {
		t.Fatalf("confirmed readiness failed: %#v, %v", ready, err)
	}
	if err := connection.ProviderRefresh(context.Background(), "Lifecycle recovery validation"); err != nil {
		t.Fatal(err)
	}
	messages, err := connection.Messages(context.Background(), "sess_test", 20)
	if err != nil || len(messages) != 1 || messages[0].MessageID != "msg_visible" || messages[0].Parts[0].Text != "Visible body" || messages[0].Metadata.InputID != "input-1" {
		t.Fatalf("visible history projection failed: %#v, %v", messages, err)
	}
	events, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test", Limit: 200})
	if err != nil || len(events) != 2 || events[1].EventID != "evt_2" {
		t.Fatalf("event history failed: %#v, %v", events, err)
	}
	cursor, found := connection.EventCursor("sess_test")
	if !found || cursor.Seq != 102 || cursor.EventID != "evt_2" {
		t.Fatalf("event cursor not committed: %#v", cursor)
	}
	after := cursor.Seq
	events, err = connection.Events(context.Background(), EventQuery{SessionID: "sess_test", AfterSeq: &after, Limit: 200})
	if err != nil || len(events) != 0 {
		t.Fatalf("exhausted event cursor failed: %#v, %v", events, err)
	}
	receipt, err := connection.Send(context.Background(), SendRequest{
		SessionID: "sess_test", Content: "Work body", ToolDenylist: []string{"tool/danger"},
		ModelSelection:        ModelSelection{ProviderID: "provider/main", ModelID: "model/main", Options: ModelOptions{ReasoningLevel: "high"}},
		ProviderRefreshReason: "Explicit work send",
	})
	if err != nil || !receipt.Accepted || receipt.StateRevision != 4 {
		t.Fatalf("explicit send failed: %#v, %v", receipt, err)
	}
	if err := connection.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitServer(t, done)
	_ = serverSide.Close()
}

func TestCapabilityGate(t *testing.T) {
	connection, server, serverSide := connectionPair(t, testConfig())
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "runtime/capabilities")
		if err != nil {
			done <- err
			return
		}
		done <- respond(server, request, map[string]bool{"sessionLifecycleWorkspace": true, "sessionWorkspaceRouting": false})
	}()
	if _, err := connection.Capabilities(context.Background()); errorCode(err) != CodeUnsupportedCap {
		t.Fatalf("capability gate error = %v", err)
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}

func TestSendUncertainOutcomeDoesNotReplay(t *testing.T) {
	config := testConfig()
	config.ModelResolver = ModelResolverFunc(func(context.Context, ModelSelection) error { return nil })
	connection, server, serverSide := connectionPair(t, config)
	done := make(chan error, 1)
	sendReads := make(chan int, 1)
	go func() {
		request, err := readMethod(server, "provider/refreshRegistry")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]bool{"refreshed": true}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/read")
		if err != nil {
			done <- err
			return
		}
		if err := respond(server, request, map[string]any{"settings": map[string]any{"model": map[string]any{"available": []any{map[string]any{"ref": map[string]any{"providerId": "provider", "modelId": "model"}, "reasoning": map[string]any{"levels": []any{}}}}}}}); err != nil {
			done <- err
			return
		}
		count := 0
		for {
			incoming, err := server.readMessage()
			if err != nil {
				sendReads <- count
				done <- nil
				return
			}
			if incoming.hasMethod && incoming.method == "session/send" {
				count++
				// Keep the accepted outcome unknown. The adapter must not retry.
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err := connection.Send(ctx, SendRequest{
		SessionID: "sess_test", Content: "Exactly once",
		ModelSelection:        ModelSelection{ProviderID: "provider", ModelID: "model"},
		ProviderRefreshReason: "Work send",
	})
	if errorCode(err) != CodeReconcileRequired {
		t.Fatalf("uncertain send error = %v", err)
	}
	_ = connection.Close(context.Background())
	if count := <-sendReads; count != 1 {
		t.Fatalf("session/send count = %d, want 1", count)
	}
	waitServer(t, done)
	_ = serverSide.Close()
}

func TestEventScopeFailureDoesNotAdvanceCursor(t *testing.T) {
	connection, server, serverSide := connectionPair(t, testConfig())
	done := make(chan error, 1)
	go func() {
		for _, sessionID := range []string{"sess_other", "sess_test"} {
			request, err := readMethod(server, "session/events")
			if err != nil {
				done <- err
				return
			}
			if err := respond(server, request, map[string]any{"events": []any{map[string]any{
				"eventId": "evt_" + sessionID, "type": "lifecycle/changed", "sessionId": sessionID,
				"timestamp": 1, "seq": 1, "traceId": "trace", "payload": map[string]any{"state": "ready"},
			}}}); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test"}); errorCode(err) != CodeEventScopeRejected {
		t.Fatalf("event scope error = %v", err)
	}
	if _, found := connection.EventCursor("sess_test"); found {
		t.Fatal("rejected event advanced cursor")
	}
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test"}); err != nil {
		t.Fatal(err)
	}
	if cursor, found := connection.EventCursor("sess_test"); !found || cursor.EventID != "evt_sess_test" {
		t.Fatalf("valid event did not advance cursor: %#v", cursor)
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}

func TestMessageResultAllowlist(t *testing.T) {
	connection, server, serverSide := connectionPair(t, testConfig())
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "session/messages")
		if err != nil {
			done <- err
			return
		}
		done <- server.writeMessage(json.RawMessage(`{"id":` + request.id.raw + `,"result":{"messages":[{"info":{"messageId":"msg","sessionId":"sess_test","role":"user","synthetic":false,"visibility":true,"metadata":{},"privateTranscript":"drop"},"parts":[]}]}}`))
	}()
	if _, err := connection.Messages(context.Background(), "sess_test", 1); errorCode(err) != CodeInvalidResponse {
		t.Fatalf("unknown message field error = %v", err)
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}
