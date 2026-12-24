package nativeprotocol

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DiscoverWorkspace is limited to the directory selected by the operator.
// Never return session metadata for other projects to the tray.
func (c *Connection) DiscoverWorkspace(ctx context.Context) (WorkspaceBinding, error) {
	raw, _, err := c.call(ctx, "session/list", struct {
		Limit int `json:"limit"`
	}{maxMessages}, metadataReadTimeout)
	if err != nil {
		return WorkspaceBinding{}, err
	}
	var page struct {
		Sessions []wireSession `json:"sessions"`
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		err = decodeStrict(raw, &page.Sessions)
	} else {
		err = decodeStrict(raw, &page)
	}
	if err != nil || len(page.Sessions) > maxMessages {
		return WorkspaceBinding{}, errorf(CodeInvalidResponse, "invalid discovery response")
	}
	var result WorkspaceBinding
	for _, s := range page.Sessions {
		if s.Workspace.WorkspacePath != c.binding.WorkspacePath || validateSessionID(s.SessionID) != nil {
			continue
		}
		b := WorkspaceBinding{s.Workspace.WorkspacePath, s.Workspace.WorkspaceKey}
		if b.validate() != nil || !filepath.IsAbs(b.WorkspacePath) || result.WorkspaceKey != "" && result != b {
			return WorkspaceBinding{}, errorf(CodeWorkspaceRejected, "ambiguous workspace")
		}
		result = b
	}
	if result.WorkspaceKey == "" {
		return result, errorf(CodeWorkspaceRejected, "open a task in this folder in ZCode first")
	}
	return result, nil
}

// CreateDesktopSession creates a new immediate session, never an existing chat.
func (c *Connection) CreateDesktopSession(ctx context.Context, model *ModelSelection) (string, []ModelSelection, error) {
	params := struct {
		Workspace   WorkspaceBinding `json:"workspace"`
		Persistence string           `json:"persistence"`
		Model       *ModelSelection  `json:"model,omitempty"`
	}{c.binding, "immediate", model}
	raw, _, err := c.call(ctx, "session/create", params, readyTimeout)
	if err != nil {
		return "", nil, err
	}
	var response struct {
		Session struct {
			ID        string           `json:"sessionId"`
			Workspace WorkspaceBinding `json:"workspace"`
		} `json:"session"`
	}
	if json.Unmarshal(raw, &response) != nil || validateSessionID(response.Session.ID) != nil || response.Session.Workspace != c.binding {
		return "", nil, errorf(CodeInvalidResponse, "new task scope mismatch")
	}
	options, err := decodeAvailableModels(raw)
	if err != nil {
		return "", nil, err
	}
	return response.Session.ID, options, nil
}

func NewInputID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// WaitForReply joins the exact input to a completed, visible child message.
func (c *Connection) WaitForReply(ctx context.Context, sessionID, inputID string) (string, error) {
	if !inputIDPattern.MatchString(inputID) {
		return "", errorf(CodeInvalidInput, "invalid input")
	}
	ticker := time.NewTicker(450 * time.Millisecond)
	defer ticker.Stop()
	for {
		messages, err := c.Messages(ctx, sessionID, 100)
		if err != nil {
			return "", err
		}
		var parent string
		for _, msg := range messages {
			if msg.Role == "user" && msg.Metadata.InputID == inputID {
				if parent != "" {
					return "", errorf(CodeReconcileRequired, "ambiguous turn")
				}
				parent = msg.MessageID
			}
		}
		if parent != "" {
			for _, msg := range messages {
				if msg.Role != "assistant" || msg.ParentMessageID != parent {
					continue
				}
				if msg.Failed {
					return "", errorf(CodeInvalidResponse, "model turn failed")
				}
				if !msg.Completed {
					continue
				}
				text := ""
				for _, p := range msg.Parts {
					if p.Type == "text" {
						text += p.Text
					}
				}
				if text != "" {
					return text, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

// DesktopProjects returns canonical local projects without exposing chat text.
func (c *Connection) DesktopProjects(ctx context.Context) ([]WorkspaceBinding, error) {
	raw, _, err := c.call(ctx, "session/list", map[string]int{"limit": maxMessages}, metadataReadTimeout)
	if err != nil {
		return nil, err
	}
	var page struct {
		Sessions []wireSession `json:"sessions"`
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		err = decodeStrict(raw, &page.Sessions)
	} else {
		err = decodeStrict(raw, &page)
	}
	if err != nil || len(page.Sessions) > maxMessages {
		return nil, errorf(CodeInvalidResponse, "invalid discovery response")
	}
	result := []WorkspaceBinding{}
	seen := map[string]string{}
	for _, s := range page.Sessions {
		b := WorkspaceBinding{s.Workspace.WorkspacePath, s.Workspace.WorkspaceKey}
		if b.validate() != nil || validateSessionID(s.SessionID) != nil || !filepath.IsAbs(b.WorkspacePath) || strings.ContainsAny(b.WorkspacePath, "\n\r\x00") {
			continue
		}
		if _, ok := seen[b.WorkspacePath]; ok {
			continue
		}
		if info, err := os.Stat(b.WorkspacePath); err != nil || !info.IsDir() {
			continue
		}
		if canonical, err := filepath.EvalSymlinks(b.WorkspacePath); err != nil || canonical != b.WorkspacePath {
			continue
		}
		seen[b.WorkspacePath] = b.WorkspaceKey
		result = append(result, b)
	}
	return result, nil
}

// DesktopCatalog looks up a registered project through its existing idle
// task. Model discovery never creates a second, invisible session.
func (c *Connection) DesktopCatalog(ctx context.Context) (string, []ModelSelection, error) {
	rows, err := c.ListSessions(ctx, c.binding, maxMessages)
	if err != nil {
		return "", nil, err
	}
	for _, row := range rows {
		if row.Status != "idle" {
			continue
		}
		raw, err := c.resumeModelSnapshot(ctx, row.SessionID)
		if err != nil {
			return "", nil, err
		}
		choices, err := decodeAvailableModels(raw)
		return row.SessionID, choices, err
	}
	return "", nil, errorf(CodeWorkspaceRejected, "no idle project task")
}
