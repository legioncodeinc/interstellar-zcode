package nativeprotocol

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestDesktopDiscoveryOnlyAcceptsUnambiguousProject(t *testing.T) {
	for _, mode := range []string{"exact", "conflicting", "absent"} {
		t.Run(mode, func(t *testing.T) {
			config := testConfig()
			c, server, peer := connectionPair(t, config)
			defer peer.Close()
			done := make(chan error, 1)
			go func() {
				req, err := readMethod(server, "session/list")
				if err != nil {
					done <- err
					return
				}
				rows := []any{map[string]any{"sessionId": "sess_unrelated", "workspace": WorkspaceBinding{"/other", "other"}}}
				if mode != "absent" {
					rows = append(rows, map[string]any{"sessionId": "sess_right", "workspace": config.Workspace, "model": map[string]any{"modelId": "test", "providerId": "fixture"}})
				}
				if mode == "conflicting" {
					rows = append(rows, map[string]any{"sessionId": "sess_another", "workspace": WorkspaceBinding{config.Workspace.WorkspacePath, "other"}})
				}
				done <- respond(server, req, rows)
			}()
			b, err := c.DiscoverWorkspace(context.Background())
			waitServer(t, done)
			if mode == "exact" && (err != nil || b != config.Workspace) || mode != "exact" && err == nil {
				t.Fatalf("binding %v, %v", b, err)
			}
		})
	}
}

func TestDesktopSessionCreationChecksRequestedScopeAndModel(t *testing.T) {
	config := testConfig()
	c, server, peer := connectionPair(t, config)
	defer peer.Close()
	model := ModelSelection{ProviderID: "fixture", ModelID: "test", Options: ModelOptions{ReasoningLevel: "low"}}
	done := make(chan error, 1)
	go func() {
		req, err := readMethod(server, "session/create")
		if err != nil {
			done <- err
			return
		}
		var p struct {
			Workspace   WorkspaceBinding
			Persistence string
			Model       ModelSelection
		}
		if json.Unmarshal(req.params, &p) != nil || p.Model != model || p.Workspace != config.Workspace || p.Persistence != "immediate" {
			done <- errorf(CodeInvalidInput, "bad create params")
			return
		}
		done <- respond(server, req, map[string]any{"session": map[string]any{"sessionId": "sess_new", "workspace": WorkspaceBinding{"/other", "wrong"}}})
	}()
	_, _, err := c.CreateDesktopSession(context.Background(), &model)
	waitServer(t, done)
	if errorCode(err) != CodeInvalidResponse {
		t.Fatal("accepted wrong task scope")
	}
}

func TestWaitForReplyOnlyReturnsCompletedLinkedAssistant(t *testing.T) {
	config := testConfig()
	c, server, peer := connectionPair(t, config)
	defer peer.Close()
	input, err := NewInputID()
	if err != nil || !inputIDPattern.MatchString(input) {
		t.Fatal("invalid input ID")
	}
	user := nestedInfo("user")
	user["metadata"] = map[string]any{"inputId": input}
	assistant := nestedInfo("assistant")
	assistant["messageId"] = "msg_response"
	assistant["parentMessageId"] = "msg_fixture"
	assistant["time"] = map[string]int{"created": 1, "completed": 2}
	raw := nestedHistory(t, []any{nestedRow(user, []any{}), nestedRow(assistant, []any{map[string]string{"type": "text", "text": "COOP_READY"}})})
	done := make(chan error, 1)
	go func() {
		req, err := readMethod(server, "session/messages")
		if err != nil {
			done <- err
			return
		}
		done <- respond(server, req, raw)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reply, err := c.WaitForReply(ctx, "sess_fixture", input)
	waitServer(t, done)
	if err != nil || reply != "COOP_READY" {
		t.Fatalf("reply %q %v", reply, err)
	}
}
