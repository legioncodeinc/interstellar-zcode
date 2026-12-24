package nativeprotocol

import (
	"context"
	"encoding/json"
	"testing"
)

func TestDesktopIntentCorrelatesOnlyLegacySend(t *testing.T) {
	const id = "01234567-89ab-4cde-8fab-0123456789ab"
	intent := map[string]any{"clientId": "legacy-session-send", "sourceCommandId": id}
	input := map[string]any{"conversationInputIntent": intent, "inputIntent": intent}
	read := func() (MessageMetadata, bool) {
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return nativeMessageMetadata(raw)
	}
	if got, ok := read(); !ok || got.InputID != id {
		t.Fatal("native source command missing")
	}
	input["inputId"] = "another-input"
	if _, ok := read(); ok {
		t.Fatal("conflicting input accepted")
	}
	delete(input, "inputId")
	intent["clientId"] = "another-client"
	if got, ok := read(); !ok || got.InputID != "" {
		t.Fatal("unrelated client supplied an input")
	}
}

func TestSendForwardsValidatedCallerInputID(t *testing.T) {
	connection, server, _ := connectionPair(t, testConfig())
	const inputID = "01234567-89ab-4cde-8fab-0123456789ab"
	done := make(chan error, 1)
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
		if err := respond(server, request, map[string]any{"settings": map[string]any{"model": map[string]any{"available": []any{map[string]any{"ref": map[string]any{"providerId": "provider/main", "modelId": "model/main"}, "reasoning": map[string]any{"levels": []any{map[string]any{"value": "high", "label": "high"}}, "defaultLevel": "high"}}}}}}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/send")
		if err != nil {
			done <- err
			return
		}
		var params struct {
			InputID string `json:"inputId"`
		}
		if json.Unmarshal(request.params, &params) != nil || params.InputID != inputID {
			done <- errorf(CodeInvalidResponse, "caller input ID was not preserved")
			return
		}
		done <- respond(server, request, map[string]any{"accepted": true, "sessionId": "sess_test", "stateRevision": 2})
	}()
	receipt, err := connection.Send(context.Background(), SendRequest{SessionID: "sess_test", InputID: inputID, Content: "synthetic input", ModelSelection: ModelSelection{ProviderID: "provider/main", ModelID: "model/main", Options: ModelOptions{ReasoningLevel: "high"}}, ProviderRefreshReason: "synthetic test"})
	if err != nil || !receipt.Accepted || receipt.NativeOperationID != "" {
		t.Fatalf("input ID send = %#v, %v", receipt, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSetupSendUsesBoundInventoryAndRuntimeRevision(t *testing.T) {
	for _, mode := range []string{"ok", "other workspace", "stale receipt"} {
		t.Run(mode, func(t *testing.T) {
			config := testConfig()
			connection, server, peer := connectionPair(t, config)
			defer peer.Close()
			done := make(chan error, 1)
			go func() {
				call := func(method string, result any) error {
					request, err := readMethod(server, method)
					if err != nil {
						return err
					}
					return respond(server, request, result)
				}
				if err := call("provider/refreshRegistry", map[string]bool{"refreshed": true}); err != nil {
					done <- err
					return
				}
				if err := call("session/read", json.RawMessage(`{"settings":{"model":{"available":[]}}}`)); err != nil {
					done <- err
					return
				}
				binding := config.Workspace
				if mode == "other workspace" {
					binding.WorkspaceKey = "other"
				}
				err := call("session/resume", map[string]any{
					"session":  map[string]any{"sessionId": "sess_test", "workspace": binding},
					"runtime":  map[string]int{"stateRevision": 0},
					"settings": json.RawMessage(`{"model":{"available":[{"ref":{"providerId":"fixture","modelId":"test"},"reasoning":{"levels":[{"label":"max","value":"max"}]}}]}}`),
				})
				if err != nil || mode == "other workspace" {
					done <- err
					return
				}
				request, err := readMethod(server, "session/send")
				var params struct {
					Expected *uint64 `json:"expectedRevision"`
				}
				if err != nil || json.Unmarshal(request.params, &params) != nil || params.Expected == nil || *params.Expected != 0 {
					done <- errorf(CodeInvalidInput, "missing initial revision")
					return
				}
				revision := 1
				if mode == "stale receipt" {
					revision = 0
				}
				done <- respond(server, request, map[string]any{"accepted": true, "sessionId": "sess_test", "stateRevision": revision})
			}()
			receipt, err := connection.Send(context.Background(), SendRequest{
				SessionID: "sess_test", Content: "probe", ProviderRefreshReason: "verification", RequireNextStateRevision: true,
				ModelSelection: ModelSelection{ProviderID: "fixture", ModelID: "test", Options: ModelOptions{ReasoningLevel: "max"}},
			})
			waitServer(t, done)
			if mode == "ok" && (err != nil || !receipt.Accepted) ||
				mode == "other workspace" && errorCode(err) != CodeModelUnavailable ||
				mode == "stale receipt" && errorCode(err) != CodeReconcileRequired {
				t.Fatalf("unexpected admission: %#v, %v", receipt, err)
			}
		})
	}
}

func TestSendRejectsMalformedInputIDBeforeAdmission(t *testing.T) {
	connection, _, _ := connectionPair(t, testConfig())
	for _, inputID := range []string{"fixture-input", "01234567-89ab-4cde-8fab-0123456789ab\n", "01234567-89ab-6cde-8fab-0123456789ab"} {
		if _, err := connection.Send(context.Background(), SendRequest{SessionID: "sess_test", InputID: inputID, Content: "synthetic input", ModelSelection: ModelSelection{ProviderID: "provider/main", ModelID: "model/main", Options: ModelOptions{ReasoningLevel: "high"}}, ProviderRefreshReason: "synthetic test"}); errorCode(err) != CodeInvalidInput {
			t.Fatalf("malformed input ID error = %v", err)
		}
	}
}
