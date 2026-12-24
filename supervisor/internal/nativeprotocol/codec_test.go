package nativeprotocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	return Config{
		Workspace:           WorkspaceBinding{WorkspacePath: "/workspace", WorkspaceKey: "ws1_0123456789abcdef0123"},
		Generation:          1,
		SupportedEventTypes: []string{"lifecycle/changed", "message/visible"},
		RuntimePreferences:  RuntimePreferences{NativeSearchEnhancementsEnabled: false},
	}
}

func connectionPair(t *testing.T, config Config) (*Connection, *codec, net.Conn) {
	t.Helper()
	clientSide, serverSide := net.Pipe()
	connection, err := NewConnection(config, clientSide, clientSide)
	if err != nil {
		t.Fatal(err)
	}
	server, err := newCodec(serverSide, serverSide, DefaultMaxFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	return connection, server, serverSide
}

func readMethod(server *codec, method string) (message, error) {
	incoming, err := server.readMessage()
	if err != nil {
		return message{}, err
	}
	if !incoming.hasMethod || !incoming.hasID || incoming.method != method {
		return message{}, errors.New("unexpected native method")
	}
	return incoming, nil
}

func waitServer(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fake app-server did not exit")
	}
}

func TestInterleavedHostRequestsAndIDCollision(t *testing.T) {
	connection, server, serverSide := connectionPair(t, testConfig())
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "runtime/capabilities")
		if err != nil {
			done <- err
			return
		}
		sharedID := request.id.raw
		hostPreference := `{"id":` + sharedID + `,"method":"session/requestRuntimePreferences","params":{"sessionId":"sess_test","scope":"runtime-materialization","workspace":{"workspacePath":"/workspace","workspaceKey":"ws1_0123456789abcdef0123"}},"trace":{"fixture":true}}`
		preferenceMessage, err := decodeMessage([]byte(hostPreference))
		if err != nil {
			done <- err
			return
		}
		if err := server.writeMessage(map[string]any{
			"id": request.id, "method": "session/requestRuntimePreferences",
			"params": map[string]any{"sessionId": "sess_test", "scope": "runtime-materialization"},
		}); err != nil {
			done <- err
			return
		}
		_ = preferenceMessage
		preferenceResponse, err := server.readMessage()
		if err != nil || preferenceResponse.hasMethod || preferenceResponse.id.key != request.id.key {
			done <- errors.New("host preference response did not correlate independently")
			return
		}
		var preferences RuntimePreferences
		if err := json.Unmarshal(preferenceResponse.result, &preferences); err != nil || preferences.NativeSearchEnhancementsEnabled {
			done <- errors.New("nativeSearchEnhancementsEnabled:false was not preserved")
			return
		}
		if err := server.writeMessage(map[string]any{"id": "preference-exec", "method": "session/requestRuntimePreferences", "params": map[string]any{"sessionId": "sess_test", "scope": "user-execution"}}); err != nil {
			done <- err
			return
		}
		executionPrefs, err := server.readMessage()
		if err != nil || executionPrefs.nativeError != nil || string(executionPrefs.result) != `{"nativeSearchEnhancementsEnabled":false}` {
			done <- errors.New("user-execution preference response was rejected")
			return
		}
		if err := server.writeMessage(map[string]any{"id": "language-1", "method": "session/readReplyLanguage", "params": map[string]any{"sessionId": "sess_test"}}); err != nil {
			done <- err
			return
		}
		languageResponse, err := server.readMessage()
		if err != nil || languageResponse.nativeError != nil || string(languageResponse.result) != `{"language":null}` {
			done <- errors.New("reply language did not use the accepted nullable schema")
			return
		}
		if err := server.writeMessage(map[string]any{
			"id": "credential-1", "method": "interaction/requestCredentialCipher",
			"params": map[string]any{"challenge": "synthetic-secret-value"},
		}); err != nil {
			done <- err
			return
		}
		credentialUnavailableFixture := func() error {
			response, err := server.readMessage()
			if err != nil {
				return err
			}
			if response.nativeError == nil || response.nativeError.Message != CodeCredentialUnavailable {
				return errors.New("credential callback did not return structured unavailable evidence")
			}
			if connection.LastEffectCode() != CodeCredentialUnavailable {
				return errors.New("credential callback effect was not recorded")
			}
			return nil
		}

		if err := credentialUnavailableFixture(); err != nil {
			done <- err
			return
		}
		if err := server.writeMessage(map[string]any{"method": "startup/storageState", "params": map[string]any{"phase": "checking"}}); err != nil {
			done <- err
			return
		}
		if err := server.writeMessage(map[string]any{"method": "v4/telemetry/model-request-metrics", "params": map[string]any{"requestCount": 0}}); err != nil {
			done <- err
			return
		}
		if err := server.writeMessage(map[string]any{"method": "session/lifecycle/changed", "params": map[string]any{"sessionId": "sess_test", "state": "future-state", "generation": 1, "revision": 1, "lastError": nil}}); err != nil {
			done <- err
			return
		}
		if err := server.writeMessage(map[string]any{"method": "session/lifecycle/changed", "params": map[string]any{
			"sessionId": "sess_test", "state": "loading", "generation": 1, "revision": 1, "lastError": nil,
		}}); err != nil {
			done <- err
			return
		}
		done <- server.writeMessage(map[string]any{"id": request.id, "result": map[string]bool{
			"sessionLifecycleWorkspace": true, "sessionWorkspaceRouting": true, "futureCapability": true,
		}})
	}()

	capabilities, err := connection.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !capabilities.Enabled("futureCapability") || !capabilities.SessionLifecycleWorkspace {
		t.Fatal("observed capabilities were not retained")
	}
	notification := <-connection.Notifications()
	if notification.SessionID != "sess_test" || notification.State != "loading" {
		t.Fatalf("unexpected notification: %#v", notification)
	}
	if err := connection.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitServer(t, done)
	_ = serverSide.Close()
}

func TestStrictNDJSONCodec(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{name: "MCP envelope", line: `{"jsonrpc":"2.0","id":1,"method":"runtime/capabilities","params":{}}`},
		{name: "duplicate ID", line: `{"id":1,"id":2,"result":{}}`},
		{name: "fractional ID", line: `{"id":1.5,"result":{}}`},
		{name: "null params", line: `{"id":1,"method":"runtime/capabilities","params":null}`},
		{name: "both results", line: `{"id":1,"result":{},"error":{"code":1,"message":"x"}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := decodeMessage([]byte(test.line)); err == nil {
				t.Fatal("invalid native envelope was accepted")
			}
		})
	}

	numeric, err := decodeMessage([]byte(`{"id":7,"result":{"ok":true}}`))
	if err != nil || numeric.id.key != "n:7" {
		t.Fatalf("numeric ID was not preserved: %v", err)
	}
	text, err := decodeMessage([]byte(`{"id":"server-7","error":{"code":-32603,"message":"failed","data":{"name":"safe"}}}`))
	if err != nil || text.id.key != "s:server-7" || text.nativeError == nil {
		t.Fatalf("string ID was not preserved: %v", err)
	}

	codec, err := newCodec(strings.NewReader(""+strings.Repeat(" ", 129)+"\n"), io.Discard, 128)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := codec.readMessage(); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("oversized frame error = %v", err)
	}

	unterminated, err := newCodec(strings.NewReader(`{"id":1,"result":{}}`), io.Discard, 128)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unterminated.readMessage(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("unterminated NDJSON error = %v", err)
	}
}

func TestOutboundFrameBound(t *testing.T) {
	var output bytes.Buffer
	codec, err := newCodec(strings.NewReader(""), &output, 128)
	if err != nil {
		t.Fatal(err)
	}
	if err := codec.writeMessage(map[string]string{"body": strings.Repeat("x", 200)}); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("oversized outbound error = %v", err)
	}
	if output.Len() != 0 {
		t.Fatal("oversized outbound frame was partially executed")
	}
}
