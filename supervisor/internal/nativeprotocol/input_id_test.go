package nativeprotocol

import (
	"context"
	"encoding/json"
	"testing"
)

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

func TestSendRejectsMalformedInputIDBeforeAdmission(t *testing.T) {
	connection, _, _ := connectionPair(t, testConfig())
	for _, inputID := range []string{"fixture-input", "01234567-89ab-4cde-8fab-0123456789ab\n", "01234567-89ab-6cde-8fab-0123456789ab"} {
		if _, err := connection.Send(context.Background(), SendRequest{SessionID: "sess_test", InputID: inputID, Content: "synthetic input", ModelSelection: ModelSelection{ProviderID: "provider/main", ModelID: "model/main", Options: ModelOptions{ReasoningLevel: "high"}}, ProviderRefreshReason: "synthetic test"}); errorCode(err) != CodeInvalidInput {
			t.Fatalf("malformed input ID error = %v", err)
		}
	}
}
