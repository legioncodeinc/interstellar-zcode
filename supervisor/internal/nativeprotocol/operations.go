package nativeprotocol

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	Model           *ModelSelection `json:"model,omitempty"`
	SessionID       string          `json:"sessionId"`
	Status          string          `json:"status"`
	Title           string          `json:"title"`
	CreatedAt       int64           `json:"createdAt"`
	UpdatedAt       int64           `json:"updatedAt"`
	Mode            string          `json:"mode"`
	SessionKind     string          `json:"sessionKind"`
	TraceID         string          `json:"traceId"`
	TitleSource     string          `json:"titleSource"`
	ParentSessionID string          `json:"parentSessionId"`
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

// availableModelsForSession reads the current session's registry-backed options.
// session/read uses modelAvailability=current and therefore scopes the public
// settings.model.available inventory to this session's active model.
func (c *Connection) availableModelsForSession(ctx context.Context, sessionID string) ([]ModelSelection, error) {
	result, err := c.modelSnapshot(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return decodeAvailableModels(result)
}

func (c *Connection) modelSnapshot(ctx context.Context, sessionID string) (json.RawMessage, error) {
	result, _, err := c.call(ctx, "session/read", struct {
		SessionID string `json:"sessionId"`
	}{SessionID: sessionID}, metadataReadTimeout)
	if err != nil {
		return nil, err
	}
	var scoped struct {
		Settings struct {
			Model struct {
				Available []json.RawMessage `json:"available"`
			} `json:"model"`
		} `json:"settings"`
	}
	if json.Unmarshal(result, &scoped) != nil || scoped.Settings.Model.Available == nil || len(scoped.Settings.Model.Available) > 0 {
		return result, nil
	}
	// Desktop can restore lastUsed without a current selection. session/read
	// lists only the current model. Resume the same ready session to obtain
	// its full inventory without changing its selected model.
	return c.resumeModelSnapshot(ctx, sessionID)
}
func (c *Connection) resumeModelSnapshot(ctx context.Context, sessionID string) (json.RawMessage, error) {
	full, _, err := c.call(ctx, "session/resume", struct {
		SessionID string           `json:"sessionId"`
		Workspace WorkspaceBinding `json:"workspace"`
	}{sessionID, c.binding}, readyTimeout)
	if err != nil {
		return nil, err
	}
	var response struct {
		Session struct {
			SessionID string           `json:"sessionId"`
			Workspace WorkspaceBinding `json:"workspace"`
		} `json:"session"`
	}
	if json.Unmarshal(full, &response) != nil || response.Session.SessionID != sessionID || response.Session.Workspace != c.binding {
		return nil, errorf(CodeInvalidResponse, "resumed model inventory scope mismatch")
	}
	return full, nil
}

func nextSnapshotRevision(snapshot json.RawMessage) (uint64, error) {
	var envelope struct {
		Runtime struct {
			StateRevision *uint64 `json:"stateRevision"`
		} `json:"runtime"`
	}
	if json.Unmarshal(snapshot, &envelope) != nil || envelope.Runtime.StateRevision == nil || *envelope.Runtime.StateRevision == ^uint64(0) {
		return 0, errorf(CodeInvalidResponse, "invalid snapshot state revision")
	}
	return *envelope.Runtime.StateRevision + 1, nil
}

func decodeAvailableModels(result json.RawMessage) ([]ModelSelection, error) {
	current := make(map[string]json.RawMessage)
	if json.Unmarshal(result, &current) != nil || current == nil {
		return nil, errorf(CodeInvalidResponse, "invalid model inventory")
	}
	for _, name := range []string{"settings", "model"} {
		encoded, found := current[name]
		if !found || json.Unmarshal(encoded, &current) != nil || current == nil {
			return nil, errorf(CodeInvalidResponse, "invalid model inventory")
		}
	}
	encoded, found := current["available"]
	if !found {
		return nil, errorf(CodeInvalidResponse, "invalid model inventory")
	}
	var rows []map[string]json.RawMessage
	if json.Unmarshal(encoded, &rows) != nil || len(rows) == 0 || len(rows) > maxMessages {
		return nil, errorf(CodeInvalidResponse, "invalid model inventory")
	}
	available := make([]ModelSelection, 0, len(rows))
	seen := make(map[ModelSelection]struct{})
	for _, row := range rows {
		var ref ModelSelection
		if decodeStrict(row["ref"], &ref) != nil || !modelIDPattern.MatchString(ref.ProviderID) || !modelIDPattern.MatchString(ref.ModelID) {
			return nil, errorf(CodeInvalidResponse, "invalid model identity inventory")
		}
		var reasoning map[string]json.RawMessage
		if json.Unmarshal(row["reasoning"], &reasoning) != nil || reasoning == nil {
			return nil, errorf(CodeInvalidResponse, "invalid model reasoning inventory")
		}
		var levels []map[string]json.RawMessage
		if json.Unmarshal(reasoning["levels"], &levels) != nil || len(levels) > maxMessages {
			return nil, errorf(CodeInvalidResponse, "invalid model reasoning inventory")
		}
		seenLevels := make(map[string]struct{}, len(levels))
		for _, level := range levels {
			var value, label string
			if json.Unmarshal(level["value"], &value) != nil || json.Unmarshal(level["label"], &label) != nil || value != label || !validateIdentifier(value, 128) {
				return nil, errorf(CodeInvalidResponse, "invalid model reasoning inventory")
			}
			if _, duplicate := seenLevels[value]; duplicate {
				return nil, errorf(CodeInvalidResponse, "duplicate model reasoning inventory")
			}
			seenLevels[value] = struct{}{}
			selection := ref
			selection.Options.ReasoningLevel = value
			if _, duplicate := seen[selection]; duplicate {
				return nil, errorf(CodeInvalidResponse, "duplicate model inventory entry")
			}
			seen[selection] = struct{}{}
			available = append(available, selection)
		}
		if len(levels) == 0 {
			if _, duplicate := seen[ref]; duplicate {
				return nil, errorf(CodeInvalidResponse, "duplicate model inventory entry")
			}
			seen[ref] = struct{}{}
			available = append(available, ref)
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
	if request.InputID != "" && !inputIDPattern.MatchString(request.InputID) {
		return SendReceipt{}, errorf(CodeInvalidInput, "invalid input ID")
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
	// Desktop may advertise provider-specific levels such as "max". The
	// exact tuple still has to appear in this session's refreshed registry.
	selection := request.ModelSelection
	if !modelIDPattern.MatchString(selection.ProviderID) || !modelIDPattern.MatchString(selection.ModelID) ||
		(selection.Options.ReasoningLevel != "" && !validateIdentifier(selection.Options.ReasoningLevel, 128)) {
		return SendReceipt{}, errorf(CodeModelUnavailable, "invalid model selection")
	}
	ctx, cancel := withDefaultDeadline(ctx, sendTimeout)
	defer cancel()
	if err := c.ProviderRefresh(ctx, request.ProviderRefreshReason); err != nil {
		return SendReceipt{}, wrapError(CodeRuntimeNotReady, err)
	}
	snapshot, err := c.modelSnapshot(ctx, request.SessionID)
	if err != nil {
		return SendReceipt{}, wrapError(CodeModelUnavailable, err)
	}
	var expectedRevision uint64
	if request.RequireNextStateRevision {
		expectedRevision, err = nextSnapshotRevision(snapshot)
		if err != nil {
			return SendReceipt{}, err
		}
	}
	available, err := decodeAvailableModels(snapshot)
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
		ExpectedRevision *uint64        `json:"expectedRevision,omitempty"`
		SessionID        string         `json:"sessionId"`
		InputID          string         `json:"inputId,omitempty"`
		Content          string         `json:"content"`
		ToolDenylist     []string       `json:"toolDenylist"`
		ModelSelection   ModelSelection `json:"modelSelection"`
	}{
		SessionID:      request.SessionID,
		InputID:        request.InputID,
		Content:        request.Content,
		ToolDenylist:   denyList,
		ModelSelection: request.ModelSelection,
	}
	if request.RequireNextStateRevision {
		before := expectedRevision - 1
		params.ExpectedRevision = &before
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
	if request.RequireNextStateRevision && acknowledgement.StateRevision != expectedRevision {
		return SendReceipt{}, errorf(CodeReconcileRequired, "unexpected send state revision")
	}
	if acknowledgement.OperationID != "" && !validateIdentifier(acknowledgement.OperationID, 256) {
		return SendReceipt{}, &Error{Code: CodeReconcileRequired, cause: errorf(CodeInvalidResponse, "invalid native operation identity")}
	}
	receipt := SendReceipt{Accepted: true, SessionID: acknowledgement.SessionID, StateRevision: acknowledgement.StateRevision, NativeOperationID: acknowledgement.OperationID}
	if request.RequireNextStateRevision {
		receipt.InputID = request.InputID
	}
	return receipt, nil
}

type wireMessageInfo struct {
	MessageID       string          `json:"messageId"`
	Role            string          `json:"role"`
	SessionID       string          `json:"sessionId"`
	Synthetic       json.RawMessage `json:"synthetic"`
	Visibility      json.RawMessage `json:"visibility"`
	Metadata        json.RawMessage `json:"metadata"`
	Agent           json.RawMessage `json:"agent"`
	Model           json.RawMessage `json:"model"`
	Semantics       json.RawMessage `json:"semantics"`
	Source          json.RawMessage `json:"source"`
	System          json.RawMessage `json:"system"`
	Time            json.RawMessage `json:"time"`
	Tools           json.RawMessage `json:"tools"`
	Cost            json.RawMessage `json:"cost"`
	Error           json.RawMessage `json:"error"`
	Finish          json.RawMessage `json:"finish"`
	ParentMessageID json.RawMessage `json:"parentMessageId"`
	Path            json.RawMessage `json:"path"`
	Structured      json.RawMessage `json:"structured"`
	Tokens          json.RawMessage `json:"tokens"`
}

type wireMessagePart struct {
	Type        string          `json:"type"`
	Text        json.RawMessage `json:"text"`
	MessageID   json.RawMessage `json:"messageId"`
	PartID      json.RawMessage `json:"partId"`
	SessionID   json.RawMessage `json:"sessionId"`
	Ignored     json.RawMessage `json:"ignored"`
	Metadata    json.RawMessage `json:"metadata"`
	Synthetic   json.RawMessage `json:"synthetic"`
	Time        json.RawMessage `json:"time"`
	MIME        json.RawMessage `json:"mime"`
	Filename    json.RawMessage `json:"filename"`
	URL         json.RawMessage `json:"url"`
	Source      json.RawMessage `json:"source"`
	Path        json.RawMessage `json:"path"`
	CallID      json.RawMessage `json:"callID"`
	CallIDAlt   json.RawMessage `json:"callId"`
	Tool        json.RawMessage `json:"tool"`
	State       json.RawMessage `json:"state"`
	Snapshot    json.RawMessage `json:"snapshot"`
	Reason      json.RawMessage `json:"reason"`
	Cost        json.RawMessage `json:"cost"`
	Tokens      json.RawMessage `json:"tokens"`
	Hash        json.RawMessage `json:"hash"`
	Files       json.RawMessage `json:"files"`
	Name        json.RawMessage `json:"name"`
	Prompt      json.RawMessage `json:"prompt"`
	Description json.RawMessage `json:"description"`
	Agent       json.RawMessage `json:"agent"`
	Auto        json.RawMessage `json:"auto"`
	Attempt     json.RawMessage `json:"attempt"`
	Error       json.RawMessage `json:"error"`
}

type wireMessage struct {
	Info  wireMessageInfo   `json:"info"`
	Parts []wireMessagePart `json:"parts"`
}

// The installed protocol uses user-visible/model-only. Legacy boolean,
// visible/hidden, and debug markers remain supported; arbitrary strings are invalid.
func nativeMessageVisible(raw json.RawMessage) (bool, bool) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	var state string
	if json.Unmarshal(raw, &state) == nil && (state == "visible" || state == "hidden" || state == "debug" || state == "user-visible" || state == "model-only") {
		return state == "visible" || state == "user-visible", true
	}
	return false, false
}

func nativeMessageSynthetic(raw json.RawMessage) (bool, bool) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func nativeTextPartIdentity(raw json.RawMessage, expected string, session bool) bool {
	if len(raw) == 0 {
		return true
	}
	var value *string
	if json.Unmarshal(raw, &value) != nil || value == nil || *value != expected {
		return false
	}
	if session {
		return validateSessionID(*value) == nil
	}
	return validateIdentifier(*value, 256)
}

func nativeMessageMetadata(raw json.RawMessage) (MessageMetadata, bool) {
	var metadata MessageMetadata
	if len(raw) == 0 {
		return metadata, true
	}
	if !isJSONObject(raw) {
		return metadata, false
	}
	var fields map[string]json.RawMessage
	if decodeStrict(raw, &fields) != nil || fields == nil {
		return metadata, false
	}
	correlations := []struct {
		name        string
		destination *string
	}{
		{name: "inputId", destination: &metadata.InputID},
		{name: "queryId", destination: &metadata.QueryID},
		{name: "operationId", destination: &metadata.OperationID},
	}
	for _, correlation := range correlations {
		encoded, found := fields[correlation.name]
		if !found {
			continue
		}
		var value *string
		if json.Unmarshal(encoded, &value) != nil || value == nil || !validateIdentifier(*value, 256) {
			return MessageMetadata{}, false
		}
		*correlation.destination = *value
	}
	// Desktop persists the caller's inputId as the source command of the
	// legacy send intent. Do not infer an input from the text or queue ID.
	for _, name := range []string{"conversationInputIntent", "inputIntent"} {
		rawIntent, found := fields[name]
		if !found {
			continue
		}
		var intent struct {
			ClientID        string `json:"clientId"`
			SourceCommandID string `json:"sourceCommandId"`
		}
		if json.Unmarshal(rawIntent, &intent) != nil || intent.ClientID != "legacy-session-send" {
			continue
		}
		if !inputIDPattern.MatchString(intent.SourceCommandID) || metadata.InputID != "" && metadata.InputID != intent.SourceCommandID {
			return MessageMetadata{}, false
		}
		metadata.InputID = intent.SourceCommandID
	}
	return metadata, true
}

func decodeMessageHistory(result json.RawMessage, sessionID string, limit int) ([]VisibleMessage, error) {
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
		if !validateIdentifier(row.Info.MessageID, 256) || (row.Info.Role != "user" && row.Info.Role != "assistant") || row.Info.SessionID != sessionID || row.Parts == nil {
			return nil, errorf(CodeInvalidResponse, "invalid visible message metadata")
		}
		if _, duplicate := seen[row.Info.MessageID]; duplicate {
			return nil, errorf(CodeInvalidResponse, "duplicate message")
		}
		seen[row.Info.MessageID] = struct{}{}
		metadata, valid := nativeMessageMetadata(row.Info.Metadata)
		if !valid {
			return nil, errorf(CodeInvalidResponse, "invalid message correlation metadata")
		}
		var parentMessageID string
		if len(row.Info.ParentMessageID) > 0 && !bytes.Equal(bytes.TrimSpace(row.Info.ParentMessageID), []byte("null")) {
			if json.Unmarshal(row.Info.ParentMessageID, &parentMessageID) != nil || !validateIdentifier(parentMessageID, 256) {
				return nil, errorf(CodeInvalidResponse, "invalid parent message identity")
			}
		}
		visible, valid := nativeMessageVisible(row.Info.Visibility)
		if !valid && len(row.Info.Visibility) == 0 {
			// The public mapper defaults ordinary user and assistant presentation
			// after scoped hidden, synthetic, and provider-context exclusions.
			// Only omission defaults here; null and unknown values remain invalid.
			visible, valid = true, true
		}
		if !valid {
			return nil, errorf(CodeInvalidResponse, "invalid visibility")
		}
		synthetic, valid := nativeMessageSynthetic(row.Info.Synthetic)
		if !valid && len(row.Info.Synthetic) == 0 {
			// The public mapper treats only an explicit true marker as synthetic;
			// omitted user and assistant markers use the ordinary fallback.
			synthetic, valid = false, true
		}
		if !valid {
			return nil, errorf(CodeInvalidResponse, "invalid synthetic marker")
		}
		for _, part := range row.Parts {
			if !validateIdentifier(part.Type, 128) {
				return nil, errorf(CodeInvalidResponse, "invalid message part")
			}
			if part.Type != "text" {
				continue
			}
			if _, valid := nativeMessageSynthetic(part.Ignored); !valid && len(part.Ignored) != 0 {
				return nil, errorf(CodeInvalidResponse, "invalid message part visibility marker")
			}
			if _, valid := nativeMessageSynthetic(part.Synthetic); !valid && len(part.Synthetic) != 0 {
				return nil, errorf(CodeInvalidResponse, "invalid message part visibility marker")
			}
			if !nativeTextPartIdentity(part.MessageID, row.Info.MessageID, false) || !nativeTextPartIdentity(part.SessionID, sessionID, true) {
				return nil, errorf(CodeInvalidResponse, "message part scope mismatch")
			}
		}
		if !visible || synthetic {
			continue
		}
		parts := make([]MessagePart, 0, len(row.Parts))
		for _, part := range row.Parts {
			if part.Type != "text" {
				continue
			}
			ignored, _ := nativeMessageSynthetic(part.Ignored)
			partSynthetic, _ := nativeMessageSynthetic(part.Synthetic)
			if ignored || partSynthetic {
				continue
			}
			var text *string
			if !utf8.Valid(part.Text) || json.Unmarshal(part.Text, &text) != nil || text == nil || !utf8.ValidString(*text) || len(*text) > 65536 {
				return nil, errorf(CodeInvalidResponse, "unsupported visible message part")
			}
			totalText += len(*text)
			if totalText > 262144 {
				return nil, errorf(CodeInvalidResponse, "visible history too large")
			}
			parts = append(parts, MessagePart{Type: part.Type, Text: *text})
		}
		message := VisibleMessage{MessageID: row.Info.MessageID, Role: row.Info.Role, Parts: parts, Metadata: metadata, ParentMessageID: parentMessageID}
		if message.Role == "assistant" {
			var times struct {
				Created   int64 `json:"created"`
				Completed int64 `json:"completed"`
			}
			message.Completed = json.Unmarshal(row.Info.Time, &times) == nil && times.Created >= 0 && times.Completed > 0 && times.Completed >= times.Created
			message.Failed = len(row.Info.Error) > 0 && !bytes.Equal(bytes.TrimSpace(row.Info.Error), []byte("null"))
		}
		messages = append(messages, message)
	}
	return messages, nil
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
	return decodeMessageHistory(result, sessionID, limit)
}

type wireEvent struct {
	DeliveryKind string          `json:"deliveryKind"`
	TurnID       string          `json:"turnId"`
	EventID      string          `json:"eventId"`
	Type         string          `json:"type"`
	SessionID    string          `json:"sessionId"`
	Timestamp    int64           `json:"timestamp"`
	Seq          uint64          `json:"seq"`
	TraceID      string          `json:"traceId"`
	Payload      json.RawMessage `json:"payload"`
}

// Events validates operational event envelopes and advances the cursor only
// after the full batch is accepted. Raw payloads are hashed for replay state
// and always projected as empty objects for lifecycle-only consumers.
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
		if row.TurnID != "" && !validateIdentifier(row.TurnID, 256) || row.DeliveryKind != "" && !validateIdentifier(row.DeliveryKind, 64) {
			return nil, errorf(CodeInvalidEvent, "invalid event context")
		}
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
		fingerprint := sha256.Sum256(compact.Bytes())
		fingerprints[row.EventID] = hex.EncodeToString(fingerprint[:])
		events = append(events, ProtocolEvent{
			EventID: row.EventID, Type: row.Type, SessionID: row.SessionID,
			Timestamp: row.Timestamp, Seq: row.Seq, TraceID: row.TraceID,
			Payload: json.RawMessage(`{}`),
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
