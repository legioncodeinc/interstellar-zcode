package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

type recordingDispatcher struct {
	mu       sync.Mutex
	requests []api.Request
	result   string
	err      error
}

func (d *recordingDispatcher) Dispatch(_ context.Context, req api.Request) (json.RawMessage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, req)
	if d.err != nil {
		return nil, d.err
	}
	if d.result == "" {
		d.result = `{"ok":true}`
	}
	return json.RawMessage(d.result), nil
}

func TestNegotiatedStructuredToolResult(t *testing.T) {
	dispatcher := &recordingDispatcher{}
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"route","arguments":{"kind":"interruption","text":"STOP","idempotencyKey":"fixture_000001","proof":{}}}}`,
	}, "\n") + "\n"
	var output bytes.Buffer
	if err := New(dispatcher, "ws1_0123456789abcdef0123", strings.NewReader(input), &output).Serve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(dispatcher.requests) != 1 {
		t.Fatalf("got %d dispatched calls", len(dispatcher.requests))
	}
	request := dispatcher.requests[0]
	if request.WorkspaceKey != "ws1_0123456789abcdef0123" || request.Method != "route" {
		t.Fatalf("wrong dispatch: %#v", request)
	}
	if !strings.Contains(output.String(), `"structuredContent":{"ok":true}`) {
		t.Fatalf("missing structured result: %s", output.String())
	}
	if !strings.Contains(output.String(), `"name":"keepalive"`) {
		t.Fatal("missing keepalive tool")
	}
}

func TestDomainFailureNegotiation(t *testing.T) {
	for _, test := range []struct {
		version    string
		structured bool
	}{
		{"2024-11-05", false}, {"2025-03-26", false}, {"2025-06-18", true},
	} {
		t.Run(test.version, func(t *testing.T) {
			dispatcher := &recordingDispatcher{err: api.Reject("messageConflict")}
			input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + test.version + `","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}` + "\n" +
				`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"route","arguments":{"kind":"handoff","text":"test","idempotencyKey":"fixture_000002","proof":{}}}}` + "\n"
			var output bytes.Buffer
			if err := New(dispatcher, "", strings.NewReader(input), &output).Serve(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), `"isError":true`) || !strings.Contains(output.String(), `"text":"messageConflict"`) {
				t.Fatalf("missing domain error: %s", output.String())
			}
			if test.structured && !strings.Contains(output.String(), `"structuredContent":{"error":{"code":"messageConflict"`) {
				t.Fatalf("missing structured error: %s", output.String())
			}
		})
	}
}

func TestMalformedAndUnknownMethods(t *testing.T) {
	dispatcher := &recordingDispatcher{}
	input := "{not-json}\n" + `{"jsonrpc":"2.0","id":"1","method":"unknown"}` + "\n"
	var output bytes.Buffer
	if err := New(dispatcher, "", strings.NewReader(input), &output).Serve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"code":-32700`) || !strings.Contains(output.String(), `"code":-32601`) {
		t.Fatalf("missing protocol errors: %s", output.String())
	}
}

func TestReadLineRejectsOversizedNoNewlineStream(t *testing.T) {
	reader := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", maxLineBytes+1)), 64*1024)
	line, err := readLine(reader)
	if api.ErrorCode(err) != "requestTooLarge" {
		t.Fatalf("oversized line error = %v", err)
	}
	if line != nil {
		t.Fatalf("oversized line returned %d bytes", len(line))
	}
}

func TestServeHandlesFinalJSONWithoutNewline(t *testing.T) {
	input := strings.NewReader(`{"jsonrpc":"2.0","method":"ping","id":1}`)
	var output bytes.Buffer
	server := New(nil, "", input, &output)
	if err := server.Serve(context.Background()); err != nil {
		t.Fatal(err)
	}
	var response wireResponse
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &response); err != nil {
		t.Fatalf("response = %q: %v", output.String(), err)
	}
	if response.Error != nil || string(response.ID) != "1" || response.Result == nil {
		t.Fatalf("unexpected ping response: %s", output.String())
	}
}
