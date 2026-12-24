package runtime

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type scopeParams struct {
	WorkspaceKey string `json:"workspaceKey,omitempty"`
}

type routeParams struct {
	WorkspaceKey    string `json:"workspaceKey,omitempty"`
	TargetRole      string `json:"targetRole,omitempty"`
	TargetSessionID string `json:"targetSessionId,omitempty"`
	Sender          string `json:"sender,omitempty"`
	Kind            string `json:"kind"`
	Priority        string `json:"priority,omitempty"`
	Text            string `json:"text"`
	IdempotencyKey  string `json:"idempotencyKey"`
}

type roleParams struct {
	WorkspaceKey    string `json:"workspaceKey,omitempty"`
	SessionID       string `json:"sessionId"`
	Role            string `json:"role"`
	ClaimGeneration uint64 `json:"claimGeneration"`
}

type keepaliveParams struct {
	WorkspaceKey    string `json:"workspaceKey,omitempty"`
	TargetRole      string `json:"targetRole,omitempty"`
	TargetSessionID string `json:"targetSessionId,omitempty"`
	AllCrew         *bool  `json:"allCrew,omitempty"`
}

type bindParams struct {
	Workspace         nativeprotocol.WorkspaceBinding `json:"workspace"`
	WorkspaceIdentity string                          `json:"workspaceIdentity,omitempty"`
	ProjectID         string                          `json:"projectId,omitempty"`
	SourceServerID    string                          `json:"sourceServerId"`
}

type eventParams struct {
	WorkspaceKey  string `json:"workspaceKey,omitempty"`
	AfterSequence uint64 `json:"afterSequence,omitempty"`
	Code          string `json:"code,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	From          string `json:"from,omitempty"`
	To            string `json:"to,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

type mailboxReadParams struct {
	WorkspaceKey  string                   `json:"workspaceKey,omitempty"`
	MessageID     string                   `json:"messageId,omitempty"`
	AfterSequence uint64                   `json:"afterSequence,omitempty"`
	Limit         int                      `json:"limit,omitempty"`
	States        []workspace.MessageState `json:"states,omitempty"`
}

func strictParams(data []byte, target any) error {
	if len(data) == 0 {
		data = []byte("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return api.Reject("invalidToolInput")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return api.Reject("invalidToolInput")
	}
	return nil
}

var sessionPattern = regexp.MustCompile(`^sess_[A-Za-z0-9_-]{1,128}$`)
var messageIDPattern = regexp.MustCompile(`^msg_[0-9a-f]{64}$`)
var metadataCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

func validScope(scoped, supplied string) bool {
	return scoped != "" && (supplied == "" || supplied == scoped)
}

func validSession(sessionID string) bool { return sessionPattern.MatchString(sessionID) }

func validOpaque(value string, minimum, maximum int) bool {
	length := utf8.RuneCountInString(value)
	if length < minimum || length > maximum || !utf8.ValidString(value) || strings.TrimSpace(value) == "" {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func (b *Backend) validateApplicationParams(method string, data json.RawMessage) error {
	invalid := func() error { return api.Reject("invalidToolInput") }
	switch method {
	case "route":
		var value routeParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if !validScope(b.workspaceKey, value.WorkspaceKey) {
			return api.Reject("workspaceScopeRejected")
		}
		if (value.TargetRole == "") == (value.TargetSessionID == "") || value.TargetRole != "" && !workspace.ValidRole(value.TargetRole) || value.TargetSessionID != "" && !validSession(value.TargetSessionID) {
			return invalid()
		}
		if value.Sender != "" && !workspace.ValidRole(value.Sender) || !workspace.ValidKind(value.Kind) || value.Priority != "" && value.Priority != "normal" && value.Priority != "urgent" || strings.TrimSpace(value.Text) == "" || utf8.RuneCountInString(value.Text) > 4000 || !validOpaque(value.IdempotencyKey, 8, 128) {
			return invalid()
		}
		return nil
	case "role_claim", "role_release":
		var value roleParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if !validScope(b.workspaceKey, value.WorkspaceKey) {
			return api.Reject("workspaceScopeRejected")
		}
		if !validSession(value.SessionID) || !workspace.ValidRole(value.Role) || value.ClaimGeneration == 0 {
			return invalid()
		}
		return nil
	case "role_list", "workspace_status", "mailbox_status":
		var value scopeParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if !validScope(b.workspaceKey, value.WorkspaceKey) {
			return api.Reject("workspaceScopeRejected")
		}
		return nil
	case "keepalive":
		var value keepaliveParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if !validScope(b.workspaceKey, value.WorkspaceKey) {
			return api.Reject("workspaceScopeRejected")
		}
		if value.AllCrew != nil && !*value.AllCrew || value.AllCrew != nil && (value.TargetRole != "" || value.TargetSessionID != "") || value.TargetRole != "" && value.TargetSessionID != "" || value.TargetRole != "" && !workspace.ValidRole(value.TargetRole) || value.TargetSessionID != "" && !validSession(value.TargetSessionID) {
			return invalid()
		}
		return nil
	case "workspace_bind":
		var value bindParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if value.SourceServerID == "" || value.WorkspaceIdentity == "" && value.ProjectID == "" || value.Workspace.WorkspacePath == "" || value.Workspace.WorkspaceKey == "" {
			return invalid()
		}
		return nil
	case "event_list":
		var value eventParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if !validScope(b.workspaceKey, value.WorkspaceKey) {
			return api.Reject("workspaceScopeRejected")
		}
		if value.Limit < 0 || value.Limit > 200 || value.Code != "" && !metadataCodePattern.MatchString(value.Code) || value.SessionID != "" && !validSession(value.SessionID) {
			return invalid()
		}
		from, to, err := eventTimes(value.From, value.To)
		if err != nil || from != nil && to != nil && from.After(*to) {
			return invalid()
		}
		return nil
	case "mailbox_read":
		var value mailboxReadParams
		if err := strictParams(data, &value); err != nil {
			return err
		}
		if !validScope(b.workspaceKey, value.WorkspaceKey) {
			return api.Reject("workspaceScopeRejected")
		}
		if value.MessageID != "" && !messageIDPattern.MatchString(value.MessageID) || value.Limit < 0 || value.Limit > 100 {
			return invalid()
		}
		for _, state := range value.States {
			switch state {
			case workspace.Pending, workspace.ReadyToSend, workspace.Sending, workspace.Delivered, workspace.PendingRetry, workspace.ReconcileRequired, workspace.DeadLetter:
			default:
				return invalid()
			}
		}
		return nil
	default:
		return api.Reject("methodUnknown")
	}
}

func eventTimes(fromValue, toValue string) (*time.Time, *time.Time, error) {
	var from, to *time.Time
	if fromValue != "" {
		parsed, err := time.Parse(time.RFC3339Nano, fromValue)
		if err != nil {
			return nil, nil, err
		}
		from = &parsed
	}
	if toValue != "" {
		parsed, err := time.Parse(time.RFC3339Nano, toValue)
		if err != nil {
			return nil, nil, err
		}
		to = &parsed
	}
	return from, to, nil
}
