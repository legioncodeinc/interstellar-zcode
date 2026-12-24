package main

import (
	"strings"
	"testing"
)

func TestDecodeHookInputRejectsBodyAndExtraJSON(t *testing.T) {
	for _, input := range []string{
		`{"session_id":"sess_test","cwd":"/tmp","prompt":"secret"}`,
		`{"session_id":"sess_test","cwd":"/tmp"} {}`,
		`{"session_id":"sess_test"}`,
	} {
		if _, err := decodeHookInput(strings.NewReader(input)); err == nil {
			t.Fatalf("decodeHookInput(%q) accepted malformed authority input", input)
		}
	}
}

func TestDecodeHookInputAcceptsOnlyHostMetadata(t *testing.T) {
	input, err := decodeHookInput(strings.NewReader(`{"session_id":"sess_test","cwd":"/tmp"}`))
	if err != nil {
		t.Fatal(err)
	}
	if input.SessionID != "sess_test" || input.CWD != "/tmp" {
		t.Fatalf("unexpected host metadata: %#v", input)
	}
}
