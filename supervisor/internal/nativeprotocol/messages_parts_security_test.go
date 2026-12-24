package nativeprotocol

import (
	"strings"
	"testing"
)

func TestNestedNativeTextPartVisibilityAndScopeProjection(t *testing.T) {
	parts := []any{
		map[string]any{"type": "text", "text": "ordinary"},
		map[string]any{"type": "text", "text": "explicit inclusion", "synthetic": false, "ignored": false},
		map[string]any{
			"type": "text", "text": "exact scope", "messageId": "msg_fixture", "sessionId": "sess_fixture",
			"synthetic": false, "ignored": false,
		},
		map[string]any{"type": "text", "text": strings.Repeat("x", 65537), "synthetic": true},
		map[string]any{"type": "text", "text": strings.Repeat("x", 65537), "ignored": true},
		map[string]any{"type": "reasoning", "text": "private", "synthetic": "invalid", "ignored": nil},
	}
	messages, err := decodeMessageHistory(nestedHistory(t, []any{nestedRow(nestedInfo("assistant"), parts)}), "sess_fixture", 1)
	if err != nil {
		t.Fatal(err)
	}
	partCount := -1
	if len(messages) == 1 {
		partCount = len(messages[0].Parts)
	}
	if len(messages) != 1 || partCount != 3 {
		t.Fatalf("message/part count = %d/%d", len(messages), partCount)
	}
	for index, expected := range []string{"ordinary", "explicit inclusion", "exact scope"} {
		if messages[0].Parts[index].Text != expected {
			t.Fatalf("valid sibling text mismatch at index %d", index)
		}
	}
}

func TestNestedNativeTextPartMarkersRejectPresentInvalidValues(t *testing.T) {
	tests := []struct {
		name   string
		field  string
		value  any
		hidden bool
	}{
		{name: "null synthetic", field: "synthetic", value: nil},
		{name: "string synthetic", field: "synthetic", value: "true"},
		{name: "numeric synthetic", field: "synthetic", value: 1},
		{name: "null ignored", field: "ignored", value: nil},
		{name: "string ignored", field: "ignored", value: "false"},
		{name: "object ignored", field: "ignored", value: map[string]any{}},
		{name: "hidden null synthetic", field: "synthetic", value: nil, hidden: true},
		{name: "hidden invalid ignored", field: "ignored", value: "true", hidden: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			info := nestedInfo("user")
			if test.hidden {
				info["visibility"] = "model-only"
			}
			part := map[string]any{"type": "text", "text": "not projected", test.field: test.value}
			messages, err := decodeMessageHistory(nestedHistory(t, []any{nestedRow(info, []any{part})}), "sess_fixture", 1)
			if messages != nil || errorCode(err) != CodeInvalidResponse {
				t.Fatalf("invalid text part produced history: error = %v", err)
			}
		})
	}
}

func TestNestedNativeTextPartScopeMustMatchContainingMessage(t *testing.T) {
	tests := []struct {
		name  string
		field string
		value any
	}{
		{name: "wrong message", field: "messageId", value: "msg_other"},
		{name: "null message", field: "messageId", value: nil},
		{name: "numeric message", field: "messageId", value: 7},
		{name: "malformed message", field: "messageId", value: "bad\nmessage"},
		{name: "wrong session", field: "sessionId", value: "sess_other"},
		{name: "null session", field: "sessionId", value: nil},
		{name: "boolean session", field: "sessionId", value: false},
		{name: "malformed session", field: "sessionId", value: "bad\nsession"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			part := map[string]any{"type": "text", "text": "not returned", test.field: test.value}
			raw := nestedHistory(t, []any{nestedRow(nestedInfo("assistant"), []any{part})})
			messages, err := decodeMessageHistory(raw, "sess_fixture", 1)
			if messages != nil || errorCode(err) != CodeInvalidResponse {
				t.Fatalf("invalid text part produced history: error = %v", err)
			}
		})
	}
}

func TestNestedNativeTextPartScopeValidationPrecedesHiddenSkip(t *testing.T) {
	info := nestedInfo("assistant")
	info["visibility"] = "model-only"
	part := map[string]any{"type": "text", "text": "hidden", "sessionId": "sess_other"}
	raw := nestedHistory(t, []any{nestedRow(info, []any{part})})
	if messages, err := decodeMessageHistory(raw, "sess_fixture", 1); messages != nil || errorCode(err) != CodeInvalidResponse {
		t.Fatalf("invalid text part produced history: error = %v", err)
	}
}
