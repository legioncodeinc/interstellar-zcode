package nativeprotocol

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Capabilities refreshes and enforces the required feature gate.
func (c *Connection) Capabilities(ctx context.Context) (Capabilities, error) {
	result, _, err := c.call(ctx, "runtime/capabilities", struct{}{}, metadataReadTimeout)
	if err != nil {
		return Capabilities{}, err
	}
	var values map[string]bool
	if !isJSONObject(result) || json.Unmarshal(result, &values) != nil || values == nil {
		return Capabilities{}, errorf(CodeInvalidResponse, "invalid capabilities")
	}
	capabilities := Capabilities{
		SessionLifecycleWorkspace: values["sessionLifecycleWorkspace"],
		SessionWorkspaceRouting:   values["sessionWorkspaceRouting"],
		Values:                    make(map[string]bool, len(values)),
	}
	for name, enabled := range values {
		if !validateIdentifier(name, 128) {
			return Capabilities{}, errorf(CodeInvalidResponse, "invalid capability name")
		}
		capabilities.Values[name] = enabled
	}
	if !capabilities.SessionLifecycleWorkspace || !capabilities.SessionWorkspaceRouting {
		return Capabilities{}, errorf(CodeUnsupportedCap, "required capability missing")
	}
	return capabilities, nil
}

type wireSession struct {
	SessionID       string `json:"sessionId"`
	Status          string `json:"status"`
	Title           string `json:"title"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
	Mode            string `json:"mode"`
	SessionKind     string `json:"sessionKind"`
	TraceID         string `json:"traceId"`
	TitleSource     string `json:"titleSource"`
	ParentSessionID string `json:"parentSessionId"`
	Workspace       struct {
		WorkspacePath string `json:"workspacePath"`
		WorkspaceKey  string `json:"workspaceKey"`
	} `json:"workspace"`
}

// ListSessions discovers globally, validates every row, then returns only exact workspace matches.
func (c *Connection) ListSessions(ctx context.Context, workspace WorkspaceBinding, limit int) ([]SessionSummary, error) {
	if !sameWorkspace(workspace, c.binding) {
		return nil, errorf(CodeWorkspaceRejected, "workspace binding mismatch")
	}
	// Global discovery spans projects, so a small role count must not exclude
	// a valid target below unrelated sessions before exact binding projection.
	limit = maxMessages
	result, _, err := c.call(ctx, "session/list", struct {
		Limit int `json:"limit"`
	}{Limit: limit}, metadataReadTimeout)
	if err != nil {
		return nil, err
	}
	var rows []wireSession
	trimmed := bytes.TrimSpace(result)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := decodeStrict(trimmed, &rows); err != nil {
			return nil, errorf(CodeInvalidResponse, "invalid session list")
		}
	} else {
		var envelope struct {
			Sessions []wireSession `json:"sessions"`
		}
		if err := decodeStrict(result, &envelope); err != nil {
			return nil, errorf(CodeInvalidResponse, "invalid session list")
		}
		rows = envelope.Sessions
	}
	if rows == nil || len(rows) > maxMessages {
		return nil, errorf(CodeInvalidResponse, "invalid session list")
	}
	seen := make(map[string]struct{})
	sessions := make([]SessionSummary, 0)
	for _, row := range rows {
		if !strings.HasPrefix(row.SessionID, "sess_") {
			// Legacy identifiers are never lifecycle targets. Bound discovery to the
			// current native session shape instead of hiding later valid projects.
			continue
		}
		workspace := WorkspaceBinding{WorkspacePath: row.Workspace.WorkspacePath, WorkspaceKey: row.Workspace.WorkspaceKey}
		if validateSessionID(row.SessionID) != nil || !validateIdentifier(row.Status, 64) || len(row.Title) > 512 || strings.ContainsAny(row.Title, "\x00\r\n") || workspace.validate() != nil {
			return nil, errorf(CodeInvalidResponse, "invalid session metadata")
		}
		if _, duplicate := seen[row.SessionID]; duplicate && sameWorkspace(workspace, c.binding) {
			return nil, errorf(CodeInvalidResponse, "duplicate session")
		}
		if sameWorkspace(workspace, c.binding) {
			seen[row.SessionID] = struct{}{}
			sessions = append(sessions, SessionSummary{
				SessionID: row.SessionID,
				Status:    row.Status,
				Title:     row.Title,
				Workspace: workspace,
			})
		}
	}
	return sessions, nil
}

func validLifecycleState(state string) bool {
	switch state {
	case "unloaded", "starting", "loading", "ready", "busy", "error", "stopped":
		return true
	default:
		return false
	}
}

func decodeLifecycleState(result json.RawMessage, sessionID string) (LifecycleState, error) {
	var wire struct {
		SessionID  string          `json:"sessionId"`
		State      string          `json:"state"`
		Generation uint64          `json:"generation"`
		Revision   uint64          `json:"revision"`
		LastError  json.RawMessage `json:"lastError"`
	}
	if err := decodeStrict(result, &wire); err != nil || wire.SessionID != sessionID || !validLifecycleState(wire.State) {
		return LifecycleState{}, errorf(CodeInvalidResponse, "invalid lifecycle state")
	}
	state := LifecycleState{
		SessionID:  wire.SessionID,
		State:      wire.State,
		Generation: wire.Generation,
		Revision:   wire.Revision,
	}
	if len(wire.LastError) > 0 && !bytes.Equal(bytes.TrimSpace(wire.LastError), []byte("null")) {
		var lastError LifecycleError
		if err := decodeStrict(wire.LastError, &lastError); err != nil || !validateIdentifier(lastError.Code, 128) {
			return LifecycleState{}, errorf(CodeInvalidResponse, "invalid lifecycle error")
		}
		state.LastError = &lastError
	}
	return state, nil
}

// LifecycleState performs the native getState read.
func (c *Connection) LifecycleState(ctx context.Context, sessionID string) (LifecycleState, error) {
	if err := validateSessionID(sessionID); err != nil {
		return LifecycleState{}, err
	}
	result, _, err := c.call(ctx, "session/lifecycle/getState", struct {
		SessionID string `json:"sessionId"`
	}{SessionID: sessionID}, metadataReadTimeout)
	if err != nil {
		return LifecycleState{}, err
	}
	return decodeLifecycleState(result, sessionID)
}

// GetState is an explicit alias for LifecycleState.
func (c *Connection) GetState(ctx context.Context, sessionID string) (LifecycleState, error) {
	return c.LifecycleState(ctx, sessionID)
}

// EnsureReady confirms completion with a fresh ready getState on this same connection.
func (c *Connection) EnsureReady(ctx context.Context, sessionID string) error {
	_, err := c.EnsureReadyAndGetState(ctx, sessionID)
	return err
}

// EnsureReadyAndGetState returns the confirmed ready fence.
func (c *Connection) EnsureReadyAndGetState(ctx context.Context, sessionID string) (LifecycleState, error) {
	if err := validateSessionID(sessionID); err != nil {
		return LifecycleState{}, err
	}
	ctx, cancel := withDefaultDeadline(ctx, readyTimeout)
	defer cancel()
	result, _, err := c.call(ctx, "session/lifecycle/ensureReady", struct {
		SessionID string           `json:"sessionId"`
		Workspace WorkspaceBinding `json:"workspace"`
	}{SessionID: sessionID, Workspace: c.binding}, readyTimeout)
	if err != nil {
		return LifecycleState{}, err
	}
	var completion struct {
		Completed bool `json:"completed"`
	}
	if err := decodeStrict(result, &completion); err != nil || !completion.Completed {
		return LifecycleState{}, errorf(CodeRebindUnconfirmed, "ensureReady not completed")
	}
	stateCtx, stateCancel := context.WithTimeout(ctx, metadataReadTimeout)
	defer stateCancel()
	state, err := c.LifecycleState(stateCtx, sessionID)
	if err != nil {
		return LifecycleState{}, err
	}
	if state.State != "ready" || state.LastError != nil {
		return LifecycleState{}, errorf(CodeRuntimeNotReady, "runtime did not become ready")
	}
	if state.Generation == 0 || state.Revision == 0 {
		return LifecycleState{}, errorf(CodeRebindUnconfirmed, "ready observation lacks fresh fences")
	}
	return state, nil
}

// ProviderRefresh refreshes native provider configuration for a nonempty reason.
func (c *Connection) ProviderRefresh(ctx context.Context, reason string) error {
	if strings.TrimSpace(reason) == "" || len(reason) > 256 || strings.ContainsAny(reason, "\x00\r\n") {
		return errorf(CodeInvalidInput, "invalid refresh reason")
	}
	result, _, err := c.call(ctx, "provider/refreshRegistry", struct {
		Reason string `json:"reason"`
	}{Reason: reason}, metadataReadTimeout)
	if err != nil {
		return err
	}
	var refreshed struct {
		Refreshed bool `json:"refreshed"`
	}
	if err := decodeStrict(result, &refreshed); err != nil || !refreshed.Refreshed {
		return errorf(CodeInvalidResponse, "provider refresh not confirmed")
	}
	return nil
}

// AvailableModels reads the live provider registry. It is called after ProviderRefresh.
func (c *Connection) AvailableModels(ctx context.Context) ([]ModelSelection, error) {
	result, _, err := c.call(ctx, "model/list", struct{}{}, metadataReadTimeout)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Models []struct {
			ProviderID      string   `json:"providerId"`
			ModelID         string   `json:"modelId"`
			ReasoningLevels []string `json:"reasoningLevels"`
		} `json:"models"`
	}
	if err := decodeStrict(result, &envelope); err != nil || len(envelope.Models) == 0 || len(envelope.Models) > maxMessages {
		return nil, errorf(CodeInvalidResponse, "invalid model inventory")
	}
	available := make([]ModelSelection, 0, len(envelope.Models))
	seen := make(map[ModelSelection]struct{}, len(envelope.Models))
	for _, row := range envelope.Models {
		selection := ModelSelection{ProviderID: row.ProviderID, ModelID: row.ModelID}
		for _, level := range row.ReasoningLevels {
			selection.Options.ReasoningLevel = level
			if err := selection.validate(); err != nil {
				return nil, errorf(CodeInvalidResponse, "invalid model reasoning inventory")
			}
			if _, duplicate := seen[selection]; duplicate {
				return nil, errorf(CodeInvalidResponse, "duplicate model inventory entry")
			}
			seen[selection] = struct{}{}
			available = append(available, selection)
		}
		if len(row.ReasoningLevels) == 0 {
			if err := selection.validate(); err != nil {
				return nil, errorf(CodeInvalidResponse, "invalid model identity inventory")
			}
			if _, duplicate := seen[selection]; duplicate {
				return nil, errorf(CodeInvalidResponse, "duplicate model inventory entry")
			}
			seen[selection] = struct{}{}
			available = append(available, selection)
		}
	}
	return available, nil
}

// Send performs explicit model resolution and one native submission. An
// inconclusive post-write outcome returns reconcileRequired and is never replayed.
func (c *Connection) Send(ctx context.Context, request SendRequest) (SendReceipt, error) {
	if err := validateSessionID(request.SessionID); err != nil {
		return SendReceipt{}, err
	}
	if !utf8.ValidString(request.Content) || strings.TrimSpace(request.Content) == "" || utf8.RuneCountInString(request.Content) > 4000 {
		return SendReceipt{}, errorf(CodeInvalidInput, "invalid message body")
	}
	if len(request.ToolDenylist) > 128 {
		return SendReceipt{}, errorf(CodeInvalidInput, "invalid denied tools")
	}
	denyList := append([]string{}, request.ToolDenylist...)
	seenTools := make(map[string]struct{}, len(denyList))
	for _, tool := range denyList {
		if !validateIdentifier(tool, 128) {
			return SendReceipt{}, errorf(CodeInvalidInput, "invalid denied tool")
		}
		if _, duplicate := seenTools[tool]; duplicate {
			return SendReceipt{}, errorf(CodeInvalidInput, "duplicate denied tool")
		}
		seenTools[tool] = struct{}{}
	}
	if err := request.ModelSelection.validate(); err != nil {
		return SendReceipt{}, err
	}
	ctx, cancel := withDefaultDeadline(ctx, sendTimeout)
	defer cancel()
	if err := c.ProviderRefresh(ctx, request.ProviderRefreshReason); err != nil {
		return SendReceipt{}, wrapError(CodeRuntimeNotReady, err)
	}
	available, err := c.AvailableModels(ctx)
	if err != nil {
		return SendReceipt{}, wrapError(CodeModelUnavailable, err)
	}
	resolved := false
	for _, candidate := range available {
		if candidate == request.ModelSelection {
			resolved = true
			break
		}
	}
	if !resolved {
		return SendReceipt{}, errorf(CodeModelUnavailable, "model missing from current registry")
	}
	params := struct {
		SessionID      string         `json:"sessionId"`
		Content        string         `json:"content"`
		ToolDenylist   []string       `json:"toolDenylist"`
		ModelSelection ModelSelection `json:"modelSelection"`
	}{
		SessionID:      request.SessionID,
		Content:        request.Content,
		ToolDenylist:   denyList,
		ModelSelection: request.ModelSelection,
	}
	result, sent, err := c.call(ctx, "session/send", params, sendTimeout)
	if err != nil {
		if sent {
			switch errorCode(err) {
			case CodeTimeout, CodeConnectionClosed, CodeInvalidProtocol:
				return SendReceipt{}, &Error{Code: CodeReconcileRequired, cause: err}
			}
		}
		return SendReceipt{}, err
	}
	var acknowledgement struct {
		Accepted      bool   `json:"accepted"`
		SessionID     string `json:"sessionId"`
		StateRevision uint64 `json:"stateRevision"`
		OperationID   string `json:"operationId"`
	}
	if err := decodeStrict(result, &acknowledgement); err != nil || !acknowledgement.Accepted || acknowledgement.SessionID != request.SessionID {
		return SendReceipt{}, &Error{Code: CodeReconcileRequired, cause: errorf(CodeInvalidResponse, "invalid send acknowledgement")}
	}
	if acknowledgement.OperationID != "" && !validateIdentifier(acknowledgement.OperationID, 256) {
		return SendReceipt{}, &Error{Code: CodeReconcileRequired, cause: errorf(CodeInvalidResponse, "invalid native operation identity")}
	}
	return SendReceipt{Accepted: true, SessionID: acknowledgement.SessionID, StateRevision: acknowledgement.StateRevision, NativeOperationID: acknowledgement.OperationID}, nil
}

type wireMessage struct {
	MessageID  string          `json:"messageId"`
	Role       string          `json:"role"`
	Parts      []MessagePart   `json:"parts"`
	Synthetic  json.RawMessage `json:"synthetic"`
	Visibility json.RawMessage `json:"visibility"`
	Metadata   json.RawMessage `json:"metadata"`
}

func nativeMessageVisible(raw json.RawMessage) (bool, bool) {
	var visible bool
	if json.Unmarshal(raw, &visible) == nil {
		return visible, true
	}
	var state string
	if json.Unmarshal(raw, &state) == nil && (state == "visible" || state == "hidden") {
		return state == "visible", true
	}
	return false, false
}

// Messages validates native history metadata and returns only visible text projections.
func (c *Connection) Messages(ctx context.Context, sessionID string, limit int) ([]VisibleMessage, error) {
	if err := validateSessionID(sessionID); err != nil {
		return nil, err
	}
	limit = boundedLimit(limit)
	result, _, err := c.call(ctx, "session/messages", struct {
		SessionID string `json:"sessionId"`
		Limit     int    `json:"limit"`
	}{SessionID: sessionID, Limit: limit}, metadataReadTimeout)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Messages []wireMessage `json:"messages"`
	}
	if err := decodeStrict(result, &envelope); err != nil || envelope.Messages == nil || len(envelope.Messages) > limit {
		return nil, errorf(CodeInvalidResponse, "invalid message history")
	}
	messages := make([]VisibleMessage, 0, len(envelope.Messages))
	seen := make(map[string]struct{})
	totalText := 0
	for _, row := range envelope.Messages {
		if !validateIdentifier(row.MessageID, 256) || (row.Role != "user" && row.Role != "assistant") || row.Parts == nil {
			return nil, errorf(CodeInvalidResponse, "invalid visible message metadata")
		}
		if _, duplicate := seen[row.MessageID]; duplicate {
			return nil, errorf(CodeInvalidResponse, "duplicate message")
		}
		seen[row.MessageID] = struct{}{}
		var metadata MessageMetadata
		if !isJSONObject(row.Metadata) || decodeStrict(row.Metadata, &metadata) != nil {
			return nil, errorf(CodeInvalidResponse, "invalid message metadata")
		}
		visible, valid := nativeMessageVisible(row.Visibility)
		if !valid {
			return nil, errorf(CodeInvalidResponse, "invalid visibility")
		}
		synthetic := false
		if len(row.Synthetic) > 0 && !bytes.Equal(bytes.TrimSpace(row.Synthetic), []byte("null")) {
			if err := json.Unmarshal(row.Synthetic, &synthetic); err != nil {
				return nil, errorf(CodeInvalidResponse, "invalid synthetic marker")
			}
		}
		if !visible || synthetic {
			continue
		}
		parts := make([]MessagePart, 0, len(row.Parts))
		for _, part := range row.Parts {
			if part.Type != "text" || !utf8.ValidString(part.Text) || len(part.Text) > 65536 {
				return nil, errorf(CodeInvalidResponse, "unsupported visible message part")
			}
			totalText += len(part.Text)
			if totalText > 262144 {
				return nil, errorf(CodeInvalidResponse, "visible history too large")
			}
			parts = append(parts, part)
		}
		if !validateIdentifier(metadata.InputID, 256) && metadata.InputID != "" ||
			!validateIdentifier(metadata.QueryID, 256) && metadata.QueryID != "" ||
			!validateIdentifier(metadata.OperationID, 256) && metadata.OperationID != "" {
			return nil, errorf(CodeInvalidResponse, "invalid message correlation metadata")
		}
		messages = append(messages, VisibleMessage{MessageID: row.MessageID, Role: row.Role, Parts: parts, Metadata: metadata})
	}
	return messages, nil
}

type wireEvent struct {
	EventID   string          `json:"eventId"`
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId"`
	Timestamp int64           `json:"timestamp"`
	Seq       uint64          `json:"seq"`
	TraceID   string          `json:"traceId"`
	Payload   json.RawMessage `json:"payload"`
}

// Events returns validated events and advances the cursor only after the full batch is accepted.
func (c *Connection) Events(ctx context.Context, query EventQuery) ([]ProtocolEvent, error) {
	if err := validateSessionID(query.SessionID); err != nil {
		return nil, err
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > maxEvents {
		limit = maxEvents
	}
	c.eventMu.Lock()
	startingCursor, hadCursor := c.cursors[query.SessionID]
	if hadCursor && (query.AfterSeq == nil || *query.AfterSeq != startingCursor.Seq) {
		c.eventMu.Unlock()
		return nil, errorf(CodeInvalidEvent, "event query rewinds accepted cursor")
	}
	c.eventMu.Unlock()
	result, _, err := c.call(ctx, "session/events", struct {
		SessionID string  `json:"sessionId"`
		AfterSeq  *uint64 `json:"afterSeq,omitempty"`
		Limit     int     `json:"limit"`
	}{SessionID: query.SessionID, AfterSeq: query.AfterSeq, Limit: limit}, metadataReadTimeout)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Events []wireEvent `json:"events"`
	}
	if err := decodeStrict(result, &envelope); err != nil || envelope.Events == nil || len(envelope.Events) > limit {
		return nil, errorf(CodeInvalidEvent, "invalid event history")
	}
	events := make([]ProtocolEvent, 0, len(envelope.Events))
	batchIDs := make(map[string]struct{})
	fingerprints := make(map[string]string, len(envelope.Events))
	var previousSeq uint64
	if query.AfterSeq != nil {
		previousSeq = *query.AfterSeq
	}
	c.eventMu.Lock()
	defer c.eventMu.Unlock()
	currentCursor, cursorExists := c.cursors[query.SessionID]
	if hadCursor {
		if !cursorExists || currentCursor != startingCursor {
			return nil, errorf(CodeInvalidEvent, "event cursor changed during query")
		}
	} else if cursorExists {
		return nil, errorf(CodeInvalidEvent, "concurrent initial event query")
	}
	for _, row := range envelope.Events {
		if !validateIdentifier(row.EventID, 256) || !validateIdentifier(row.Type, 128) || !validateIdentifier(row.TraceID, 256) || row.Timestamp < 0 || row.Seq == 0 || row.Seq <= previousSeq {
			return nil, errorf(CodeInvalidEvent, "invalid event metadata")
		}
		if row.SessionID != query.SessionID {
			return nil, errorf(CodeEventScopeRejected, "cross-scope event")
		}
		if _, supported := c.supportedTypes[row.Type]; !supported {
			return nil, errorf(CodeInvalidEvent, "unsupported event type")
		}
		if _, duplicate := batchIDs[row.EventID]; duplicate {
			return nil, errorf(CodeInvalidEvent, "duplicate event")
		}
		if _, duplicate := c.eventIDs[row.EventID]; duplicate {
			return nil, errorf(CodeInvalidEvent, "replayed event identity")
		}
		if !isJSONObject(row.Payload) {
			return nil, errorf(CodeInvalidEvent, "invalid event payload")
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, row.Payload); err != nil {
			return nil, errorf(CodeInvalidEvent, "invalid event payload")
		}
		batchIDs[row.EventID] = struct{}{}
		fingerprints[row.EventID] = compact.String()
		events = append(events, ProtocolEvent{
			EventID: row.EventID, Type: row.Type, SessionID: row.SessionID,
			Timestamp: row.Timestamp, Seq: row.Seq, TraceID: row.TraceID,
			Payload: append(json.RawMessage(nil), row.Payload...),
		})
		previousSeq = row.Seq
	}
	for id, fingerprint := range fingerprints {
		c.eventIDs[id] = fingerprint
		c.eventIDOrder = append(c.eventIDOrder, id)
	}
	for len(c.eventIDOrder) > 4096 {
		oldest := c.eventIDOrder[0]
		c.eventIDOrder = c.eventIDOrder[1:]
		delete(c.eventIDs, oldest)
	}
	if len(events) > 0 {
		last := events[len(events)-1]
		c.cursors[query.SessionID] = EventCursor{Seq: last.Seq, EventID: last.EventID}
	}
	return events, nil
}

// EventCursor returns the last fully accepted event identity for a session.
func (c *Connection) EventCursor(sessionID string) (EventCursor, bool) {
	c.eventMu.Lock()
	defer c.eventMu.Unlock()
	cursor, found := c.cursors[sessionID]
	return cursor, found
}
