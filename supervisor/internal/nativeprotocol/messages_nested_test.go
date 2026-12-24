package nativeprotocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func nestedInfo(role string) map[string]any {
	return map[string]any{
		"messageId": "msg_fixture", "sessionId": "sess_fixture", "role": role,
		"synthetic": false, "visibility": "user-visible",
	}
}

func nestedRow(info map[string]any, parts any) map[string]any {
	return map[string]any{"info": info, "parts": parts}
}

func nestedHistory(t *testing.T, rows any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"messages": rows})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestNestedNativeUserAndAssistantHistory(t *testing.T) {
	user := nestedInfo("user")
	for key, value := range map[string]any{
		"agent": "fixture", "model": "model/fixture", "semantics": map[string]any{},
		"source": "fixture", "system": []any{}, "time": map[string]any{"created": 1},
		"tools": map[string]any{}, "metadata": map[string]any{
			"inputId": "input_fixture", "queryId": "query_fixture", "operationId": "op_fixture",
			"untrustedDetail": map[string]any{"ignored": true},
		},
	} {
		user[key] = value
	}
	assistant := nestedInfo("assistant")
	assistant["messageId"] = "msg_assistant"
	for key, value := range map[string]any{
		"agent": "fixture", "cost": 0.0, "error": nil, "finish": "stop",
		"model":           map[string]any{"providerId": "provider/fixture", "modelId": "model/fixture"},
		"parentMessageId": "msg_user", "path": map[string]any{}, "semantics": map[string]any{},
		"structured": map[string]any{}, "time": map[string]any{"created": 2, "completed": 3},
		"tokens": map[string]any{"input": 1, "output": 1},
	} {
		assistant[key] = value
	}
	rows := []any{
		nestedRow(user, []any{map[string]any{
			"type": "text", "text": "Fixture request", "messageId": "msg_fixture", "partId": "part_user",
			"sessionId": "sess_fixture", "ignored": false, "metadata": map[string]any{}, "synthetic": false,
		}}),
		nestedRow(assistant, []any{
			map[string]any{"type": "reasoning", "text": "private reasoning", "time": map[string]any{}},
			map[string]any{"type": "text", "text": "Fixture answer", "partId": "part_assistant"},
		}),
	}
	messages, err := decodeMessageHistory(nestedHistory(t, rows), "sess_fixture", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || len(messages[0].Parts) != 1 || len(messages[1].Parts) != 1 {
		t.Fatalf("unexpected projection: %#v", messages)
	}
	if messages[0].Metadata.InputID != "input_fixture" || messages[0].Metadata.QueryID != "query_fixture" || messages[0].Metadata.OperationID != "op_fixture" {
		t.Fatalf("correlation projection failed: %#v", messages[0].Metadata)
	}
	if messages[1].Metadata != (MessageMetadata{}) {
		t.Fatalf("absent metadata invented correlation: %#v", messages[1].Metadata)
	}
	if messages[1].Parts[0].Text != "Fixture answer" {
		t.Fatalf("nontext payload contaminated text: %#v", messages[1].Parts)
	}
}

func TestNestedNativeHistoryFiltersHiddenAndSynthetic(t *testing.T) {
	hidden := nestedInfo("assistant")
	hidden["messageId"] = "msg_hidden"
	hidden["visibility"] = "model-only"
	synthetic := nestedInfo("user")
	synthetic["messageId"] = "msg_synthetic"
	synthetic["visibility"] = "visible"
	synthetic["synthetic"] = true
	visible := nestedInfo("user")
	visible["messageId"] = "msg_visible"
	visible["visibility"] = "user-visible"
	rows := []any{
		nestedRow(hidden, []any{map[string]any{"type": "text", "text": "hidden fixture"}}),
		nestedRow(synthetic, []any{map[string]any{"type": "text", "text": "synthetic fixture"}}),
		nestedRow(visible, []any{map[string]any{"type": "text", "text": "visible fixture"}}),
	}
	messages, err := decodeMessageHistory(nestedHistory(t, rows), "sess_fixture", 3)
	if err != nil || len(messages) != 1 || messages[0].MessageID != "msg_visible" {
		t.Fatalf("filtering failed: %#v, %v", messages, err)
	}
}

func TestNestedNativeNontextPartsProduceBoundedMetadataOnlyMessage(t *testing.T) {
	parts := []any{
		map[string]any{"type": "reasoning", "text": "private reasoning", "metadata": map[string]any{}},
		map[string]any{"type": "file", "mime": "text/plain", "filename": "fixture.txt", "url": "file:///fixture", "source": map[string]any{"text": "private file"}},
		map[string]any{"type": "tool", "callID": "call_fixture", "tool": "fixture_tool", "state": map[string]any{"input": map[string]any{"secret": "private tool"}}},
		map[string]any{"type": "step-start", "snapshot": "private snapshot", "messageId": "msg_fixture"},
	}
	messages, err := decodeMessageHistory(nestedHistory(t, []any{nestedRow(nestedInfo("assistant"), parts)}), "sess_fixture", 1)
	if err != nil || len(messages) != 1 || messages[0].Parts == nil || len(messages[0].Parts) != 0 {
		t.Fatalf("nontext projection failed: %#v, %v", messages, err)
	}
}

func TestNestedNativeHistoryRejectsInvalidInput(t *testing.T) {
	second := nestedInfo("assistant")
	second["messageId"] = "msg_second"
	mismatch := nestedInfo("user")
	mismatch["sessionId"] = "sess_other"
	invalidCorrelation := nestedInfo("user")
	invalidCorrelation["metadata"] = map[string]any{"operationId": "bad\nidentifier"}
	invalidMarker := nestedInfo("user")
	invalidMarker["synthetic"] = nil
	invalidVisibility := nestedInfo("user")
	invalidVisibility["visibility"] = "arbitrary-future-value"
	nullVisibility := nestedInfo("user")
	nullVisibility["visibility"] = nil
	longParts := make([]any, 5)
	for index := range longParts {
		longParts[index] = map[string]any{"type": "text", "text": strings.Repeat("x", 65536)}
	}
	tests := []struct {
		name  string
		raw   json.RawMessage
		limit int
	}{
		{name: "absent messages", raw: json.RawMessage(`{}`), limit: 1},
		{name: "over limit", raw: nestedHistory(t, []any{nestedRow(nestedInfo("user"), []any{}), nestedRow(second, []any{})}), limit: 1},
		{name: "unknown outer field", raw: json.RawMessage(`{"messages":[],"future":{}}`), limit: 1},
		{name: "duplicate message IDs", raw: nestedHistory(t, []any{nestedRow(nestedInfo("user"), []any{}), nestedRow(nestedInfo("assistant"), []any{})}), limit: 2},
		{name: "session mismatch", raw: nestedHistory(t, []any{nestedRow(mismatch, []any{})}), limit: 1},
		{name: "invalid correlation", raw: nestedHistory(t, []any{nestedRow(invalidCorrelation, []any{})}), limit: 1},
		{name: "missing concrete synthetic", raw: nestedHistory(t, []any{nestedRow(invalidMarker, []any{})}), limit: 1},
		{name: "unknown visibility", raw: nestedHistory(t, []any{nestedRow(invalidVisibility, []any{})}), limit: 1},
		{name: "null visibility", raw: nestedHistory(t, []any{nestedRow(nullVisibility, []any{})}), limit: 1},
		{name: "text part bound", raw: nestedHistory(t, []any{nestedRow(nestedInfo("user"), []any{map[string]any{"type": "text", "text": strings.Repeat("x", 65537)}})}), limit: 1},
		{name: "total text bound", raw: nestedHistory(t, []any{nestedRow(nestedInfo("user"), longParts)}), limit: 1},
		{name: "flattened malformed row", raw: json.RawMessage(`{"messages":[{"messageId":"msg_fixture","sessionId":"sess_fixture","role":"user","synthetic":false,"visibility":true,"parts":[]}]}`), limit: 1},
		{name: "malformed text part", raw: nestedHistory(t, []any{nestedRow(nestedInfo("user"), []any{map[string]any{"type": "text", "text": 17}})}), limit: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			messages, err := decodeMessageHistory(test.raw, "sess_fixture", test.limit)
			if messages != nil || errorCode(err) != CodeInvalidResponse {
				t.Fatalf("messages = %#v, error = %v", messages, err)
			}
		})
	}
}

func TestNestedNativeInputMarkerDefaults(t *testing.T) {
	assistant := nestedInfo("assistant")
	delete(assistant, "visibility")
	delete(assistant, "synthetic")
	messages, err := decodeMessageHistory(nestedHistory(t, []any{nestedRow(assistant, []any{map[string]any{"type": "text", "text": "Visible answer"}})}), "sess_fixture", 1)
	if err != nil || len(messages) != 1 || len(messages[0].Parts) != 1 || messages[0].Parts[0].Text != "Visible answer" {
		t.Fatalf("assistant input-marker defaults = %#v, %v", messages, err)
	}
	hidden := nestedInfo("assistant")
	hidden["visibility"] = "model-only"
	hidden["messageId"] = "msg_hidden"
	synthetic := nestedInfo("assistant")
	synthetic["synthetic"] = true
	synthetic["messageId"] = "msg_synthetic"
	filtered, err := decodeMessageHistory(nestedHistory(t, []any{nestedRow(hidden, []any{}), nestedRow(synthetic, []any{})}), "sess_fixture", 2)
	if err != nil || len(filtered) != 0 {
		t.Fatalf("explicit assistant filters = %#v, %v", filtered, err)
	}
	user := nestedInfo("user")
	delete(user, "visibility")
	delete(user, "synthetic")
	messages, err = decodeMessageHistory(nestedHistory(t, []any{nestedRow(user, []any{map[string]any{"type": "text", "text": "Ordinary request"}})}), "sess_fixture", 1)
	if err != nil || len(messages) != 1 || len(messages[0].Parts) != 1 || messages[0].Parts[0].Text != "Ordinary request" {
		t.Fatalf("user omitted visibility default = %#v, %v", messages, err)
	}
}

func TestNestedNativeModelOnlyVisibilityIsExcluded(t *testing.T) {
	row := nestedInfo("assistant")
	row["visibility"] = "model-only"
	messages, err := decodeMessageHistory(nestedHistory(t, []any{nestedRow(row, []any{map[string]any{"type": "text", "text": "model-only payload"}})}), "sess_fixture", 1)
	if err != nil || len(messages) != 0 {
		t.Fatalf("model-only visibility = %#v, %v", messages, err)
	}
}
