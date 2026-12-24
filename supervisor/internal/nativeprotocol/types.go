package nativeprotocol

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	CodeInvalidProtocol       = "invalidProtocolEnvelope"
	CodeUnsupportedCap        = "unsupportedCapability"
	CodeRuntimeNotReady       = "runtimeNotReady"
	CodeStaleBinding          = "staleBinding"
	CodeRebindUnconfirmed     = "rebindUnconfirmed"
	CodeModelUnavailable      = "modelUnavailable"
	CodeReconcileRequired     = "reconcileRequired"
	CodeEventScopeRejected    = "eventScopeRejected"
	CodeInvalidEvent          = "invalidEvent"
	CodeInvalidResponse       = "invalidResponse"
	CodeTimeout               = "timeout"
	CodeConnectionClosed      = "connectionClosed"
	CodeWorkspaceRejected     = "workspaceScopeRejected"
	CodeInvalidInput          = "invalidInput"
	CodeCredentialUnavailable = "credentialUnavailable"
)

const (
	DefaultMaxFrameBytes = 1 << 20
	maxMaxFrameBytes     = 16 << 20
	maxMessages          = 200
	maxEvents            = 200
	maxEventTypes        = 256
)

var (
	sessionIDPattern = regexp.MustCompile(`^sess_[A-Za-z0-9_-]{1,128}$`)
	inputIDPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-5][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)
	modelIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$`)
)

// Error is a safe adapter failure. Native messages and callback payloads are never retained.
type Error struct {
	Code       string `json:"code"`
	NativeCode *int   `json:"-"`
	detail     string
	cause      error
}

func (e *Error) Error() string {
	if e.Code == "" {
		return CodeInvalidProtocol
	}
	if e.detail != "" {
		return e.Code + ": " + e.detail
	}
	return e.Code
}

func (e *Error) Unwrap() error { return e.cause }

func errorf(code string, detail string, _ ...any) *Error {
	return &Error{Code: code, detail: detail}
}

func wrapError(code string, cause error) *Error {
	return &Error{Code: code, cause: cause}
}

func errorCode(err error) string {
	var nativeErr *Error
	if errors.As(err, &nativeErr) {
		return nativeErr.Code
	}
	return ""
}

// WorkspaceBinding is the exact registered workspace scope for a connection.
type WorkspaceBinding struct {
	WorkspacePath string `json:"workspacePath"`
	WorkspaceKey  string `json:"workspaceKey"`
}

func (w WorkspaceBinding) validate() error {
	if w.WorkspacePath == "" || len(w.WorkspacePath) > 4096 || w.WorkspaceKey == "" || len(w.WorkspaceKey) > 128 {
		return errorf(CodeInvalidInput, "invalid workspace binding")
	}
	return nil
}

func sameWorkspace(a, b WorkspaceBinding) bool {
	return a.WorkspacePath == b.WorkspacePath && a.WorkspaceKey == b.WorkspaceKey
}

// Capabilities preserves the observed set while exposing the two required gates.
type Capabilities struct {
	SessionLifecycleWorkspace bool
	SessionWorkspaceRouting   bool
	Values                    map[string]bool
}

func (c Capabilities) Enabled(name string) bool { return c.Values[name] }

// SessionSummary is one native session discovered in the bound workspace.
type SessionSummary struct {
	SessionID string
	Status    string
	Title     string
	Workspace WorkspaceBinding
}

// LifecycleError contains only a fixed native code, never native error text.
type LifecycleError struct {
	Code string `json:"code"`
}

// LifecycleState is the authoritative lifecycle observation for a session.
type LifecycleState struct {
	SessionID  string
	State      string
	Generation uint64
	Revision   uint64
	LastError  *LifecycleError
}

// ModelOptions is the supported explicit model option set.
type ModelOptions struct {
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
}

// ModelSelection must identify a currently available provider and model.
type ModelSelection struct {
	ProviderID string       `json:"providerId"`
	ModelID    string       `json:"modelId"`
	Options    ModelOptions `json:"options"`
}

func (m ModelSelection) validate() error {
	if !modelIDPattern.MatchString(m.ProviderID) || !modelIDPattern.MatchString(m.ModelID) {
		return errorf(CodeModelUnavailable, "invalid model selection")
	}
	switch m.Options.ReasoningLevel {
	case "", "minimal", "low", "medium", "high", "xhigh":
		return nil
	default:
		return errorf(CodeModelUnavailable, "invalid reasoning level")
	}
}

// ModelResolver validates selection against a current host model inventory.
type ModelResolver interface {
	ResolveModel(context.Context, ModelSelection) error
}

// ModelResolverFunc adapts a function to ModelResolver.
type ModelResolverFunc func(context.Context, ModelSelection) error

func (f ModelResolverFunc) ResolveModel(ctx context.Context, selection ModelSelection) error {
	return f(ctx, selection)
}

// SendRequest is an explicit, at-most-once native work submission.
type SendRequest struct {
	RequireNextStateRevision bool
	SessionID                string
	InputID                  string
	Content                  string
	ToolDenylist             []string
	ModelSelection           ModelSelection
	ProviderRefreshReason    string
}

// SendReceipt reports admission only, never completion of an assistant turn.
type SendReceipt struct {
	InputID           string
	Accepted          bool
	SessionID         string
	StateRevision     uint64
	NativeOperationID string
}

// MessagePart is a bounded user-visible native content part.
type MessagePart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// MessageMetadata retains correlation context without granting operation identity.
type MessageMetadata struct {
	InputID     string `json:"inputId,omitempty"`
	QueryID     string `json:"queryId,omitempty"`
	OperationID string `json:"operationId,omitempty"`
}

// VisibleMessage is the redacted display projection of a native history entry.
type VisibleMessage struct {
	Completed       bool            `json:"-"`
	Failed          bool            `json:"-"`
	MessageID       string          `json:"messageId"`
	Role            string          `json:"role"`
	Parts           []MessagePart   `json:"parts"`
	Metadata        MessageMetadata `json:"metadata"`
	ParentMessageID string          `json:"parentMessageId,omitempty"`
}

// EventQuery is an exclusive-sequence native event history query.
type EventQuery struct {
	SessionID string
	AfterSeq  *uint64
	Limit     int
}

// ProtocolEvent is internal native evidence. Payload must not enter generic status or logs.
type ProtocolEvent struct {
	EventID   string
	Type      string
	SessionID string
	Timestamp int64
	Seq       uint64
	TraceID   string
	Payload   json.RawMessage
}

// EventCursor is accepted native history progress for one session.
type EventCursor struct {
	Seq     uint64
	EventID string
}

// Notification is a validated native lifecycle notification.
type Notification struct {
	Method     string
	SessionID  string
	State      string
	Generation uint64
	Revision   uint64
}

// RuntimePreferences contains only non-secret host preferences.
type RuntimePreferences struct {
	NativeSearchEnhancementsEnabled bool `json:"nativeSearchEnhancementsEnabled"`
}

// Config controls one workspace-bound connection.
type Config struct {
	Workspace           WorkspaceBinding
	Generation          uint64
	MaxFrameBytes       int
	RuntimePreferences  RuntimePreferences
	ModelResolver       ModelResolver
	SupportedEventTypes []string
}

// NativeSession is the typed internal boundary consumed by supervisor core.
type NativeSession interface {
	Capabilities(ctx context.Context) (Capabilities, error)
	ListSessions(ctx context.Context, workspace WorkspaceBinding, limit int) ([]SessionSummary, error)
	LifecycleState(ctx context.Context, sessionID string) (LifecycleState, error)
	EnsureReady(ctx context.Context, sessionID string) error
	ProviderRefresh(ctx context.Context, reason string) error
	Send(ctx context.Context, req SendRequest) (SendReceipt, error)
	Messages(ctx context.Context, sessionID string, limit int) ([]VisibleMessage, error)
	Events(ctx context.Context, req EventQuery) ([]ProtocolEvent, error)
	Close(ctx context.Context) error
}

func validateSessionID(sessionID string) error {
	if !sessionIDPattern.MatchString(sessionID) {
		return errorf(CodeInvalidInput, "invalid session ID")
	}
	return nil
}

func boundedLimit(limit int) int {
	if limit <= 0 {
		return 100
	}
	if limit > maxMessages {
		return maxMessages
	}
	return limit
}

func validateIdentifier(value string, max int) bool {
	return value != "" && len(value) <= max && !strings.ContainsAny(value, "\x00\r\n")
}

func withDefaultDeadline(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}
