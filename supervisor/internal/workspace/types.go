// Package workspace implements isolated durable actors for workspace state and mail.
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const SchemaVersion = 1

// MaxConfiguredWorkspaces is the hard ceiling for this protocol version.
const MaxConfiguredWorkspaces = 50

var (
	ErrWorkspaceUnknown           = errors.New("workspaceUnknown")
	ErrWorkspaceScopeRejected     = errors.New("workspaceScopeRejected")
	ErrWorkspaceDisabled          = errors.New("workspaceDisabled")
	ErrWorkspaceCollision         = errors.New("workspaceIdentityCollision")
	ErrWorkspaceLimitExceeded     = errors.New("workspaceLimitExceeded")
	ErrWorkspaceVerification      = errors.New("workspaceVerificationRequired")
	ErrTargetUnknown              = errors.New("targetUnknown")
	ErrRoleNotClaimed             = errors.New("roleNotClaimed")
	ErrRoleClaimConflict          = errors.New("roleClaimConflict")
	ErrStaleClaim                 = errors.New("staleClaim")
	ErrStaleObservation           = errors.New("staleObservation")
	ErrStaleGeneration            = errors.New("staleGeneration")
	ErrMessageConflict            = errors.New("messageConflict")
	ErrMailboxFull                = errors.New("mailboxFull")
	ErrPriorityCapacityExhausted  = errors.New("priorityCapacityExhausted")
	ErrStoreFull                  = errors.New("storeFull")
	ErrRetentionFull              = errors.New("retentionFull")
	ErrMailboxConsumerRejected    = errors.New("mailboxConsumerRejected")
	ErrInvalidTransition          = errors.New("invalidMessageTransition")
	ErrOperatorResolutionRequired = errors.New("operatorResolutionRequired")
	ErrEventPersistenceFailed     = errors.New("healthWriteFailed")
	ErrInvalidInput               = errors.New("invalidInput")
)

var (
	workspaceKeyPattern = regexp.MustCompile(`^ws1_[0-9a-f]{20}$`)
	sessionIDPattern    = regexp.MustCompile(`^sess_[A-Za-z0-9_-]{1,160}$`)
)

var roleSet = map[string]struct{}{
	"TARS": {}, "COOP": {}, "MURPH": {}, "KIPP": {}, "LADY": {},
	"MOON": {}, "OWEL": {}, "RANGER": {}, "BRAND": {}, "CASE": {},
}

var kindSet = map[string]struct{}{
	"progress": {}, "notice": {}, "handoff": {}, "owner-decision": {},
	"blocker": {}, "checkpoint": {}, "gate": {}, "pass": {}, "fail": {},
	"verdict": {}, "intervention": {}, "hold": {}, "deployed": {},
	"deploy-verdict": {}, "incident": {}, "correction": {}, "interruption": {},
}

// Roles returns the fixed role allowlist in stable order.
func Roles() []string {
	roles := make([]string, 0, len(roleSet))
	for role := range roleSet {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	return roles
}

func ValidRole(role string) bool { _, ok := roleSet[role]; return ok }
func ValidKind(kind string) bool { _, ok := kindSet[kind]; return ok }

// CanonicalIdentity uses exactly one identity source.
type CanonicalIdentity struct {
	Kind           string `json:"kind"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	WorkspacePath  string `json:"workspacePath,omitempty"`
	SourceServerID string `json:"sourceServerId,omitempty"`
}

// IdentityInput expresses the required source precedence.
type IdentityInput struct {
	WorkspaceIdentity string
	ProjectID         string
	WorkspacePath     string
	SourceServerID    string
}

func canonicalPath(path string) (string, error) {
	if path == "" || !utf8.ValidString(path) {
		return "", fmt.Errorf("%w: workspace path", ErrInvalidInput)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("%w: workspace path", ErrInvalidInput)
	}
	if evaluated, evalErr := filepath.EvalSymlinks(absolute); evalErr == nil {
		absolute = evaluated
	}
	return filepath.Clean(absolute), nil
}

func NewCanonicalIdentity(input IdentityInput) (CanonicalIdentity, error) {
	switch {
	case input.WorkspaceIdentity != "":
		return CanonicalIdentity{Kind: "zcode-workspace", WorkspaceID: input.WorkspaceIdentity, SourceServerID: input.SourceServerID}, nil
	case input.ProjectID != "":
		if input.SourceServerID == "" {
			return CanonicalIdentity{}, fmt.Errorf("%w: source server", ErrInvalidInput)
		}
		return CanonicalIdentity{Kind: "desktop-project", ProjectID: input.ProjectID, SourceServerID: input.SourceServerID}, nil
	case input.WorkspacePath != "":
		if input.SourceServerID == "" {
			return CanonicalIdentity{}, fmt.Errorf("%w: source server", ErrInvalidInput)
		}
		path, err := canonicalPath(input.WorkspacePath)
		if err != nil {
			return CanonicalIdentity{}, err
		}
		return CanonicalIdentity{Kind: "workspace-path", WorkspacePath: path, SourceServerID: input.SourceServerID}, nil
	default:
		return CanonicalIdentity{}, fmt.Errorf("%w: missing identity", ErrInvalidInput)
	}
}

func validateIdentity(identity CanonicalIdentity) error {
	validSource := func(value string) bool { return value != "" && utf8.ValidString(value) && len(value) <= 4096 }
	switch identity.Kind {
	case "zcode-workspace":
		if !validSource(identity.WorkspaceID) || identity.ProjectID != "" || identity.WorkspacePath != "" {
			return fmt.Errorf("%w: host identity fields", ErrInvalidInput)
		}
	case "desktop-project":
		if !validSource(identity.ProjectID) || !validSource(identity.SourceServerID) || identity.WorkspaceID != "" || identity.WorkspacePath != "" {
			return fmt.Errorf("%w: project identity fields", ErrInvalidInput)
		}
	case "workspace-path":
		if !validSource(identity.WorkspacePath) || !filepath.IsAbs(identity.WorkspacePath) || !validSource(identity.SourceServerID) || identity.WorkspaceID != "" || identity.ProjectID != "" {
			return fmt.Errorf("%w: path identity fields", ErrInvalidInput)
		}
	default:
		return fmt.Errorf("%w: identity kind", ErrInvalidInput)
	}
	return nil
}

type canonicalIdentityWire struct {
	Schema         string `json:"schema"`
	Kind           string `json:"kind"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	WorkspacePath  string `json:"workspacePath,omitempty"`
	SourceServerID string `json:"sourceServerId,omitempty"`
}

func canonicalIdentityJSON(identity CanonicalIdentity) ([]byte, error) {
	if err := validateIdentity(identity); err != nil {
		return nil, err
	}
	return json.Marshal(canonicalIdentityWire{
		Schema: "interstellar.workspace.identity.v1", Kind: identity.Kind,
		WorkspaceID: identity.WorkspaceID, ProjectID: identity.ProjectID,
		WorkspacePath: identity.WorkspacePath, SourceServerID: identity.SourceServerID,
	})
}

func DeriveWorkspaceKey(identity CanonicalIdentity) (string, error) {
	canonical, err := canonicalIdentityJSON(identity)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return "ws1_" + hex.EncodeToString(digest[:])[:20], nil
}

func HashString(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

type Workspace struct {
	WorkspacePath string `json:"workspacePath"`
	WorkspaceKey  string `json:"workspaceKey"`
}

type Binding struct {
	UnmanagedAt           string            `json:"unmanagedAt,omitempty"`
	SchemaVersion         int               `json:"schemaVersion"`
	WorkspaceKey          string            `json:"workspaceKey"`
	CanonicalIdentity     CanonicalIdentity `json:"canonicalIdentity"`
	Workspace             Workspace         `json:"workspace"`
	WorkspacePathHash     string            `json:"workspacePathHash"`
	DisplayName           string            `json:"displayName"`
	Mode                  string            `json:"mode"`
	InteractiveCompatible bool              `json:"interactiveCompatible"`
	Enabled               bool              `json:"enabled"`
	ConnectionGeneration  uint64            `json:"connectionGeneration"`
	CreatedAt             string            `json:"createdAt"`
	UpdatedAt             string            `json:"updatedAt"`
}

type BindInput struct {
	Identity         IdentityInput
	WorkspacePath    string
	HostWorkspaceKey string
	DisplayName      string
}

func NewBinding(input BindInput, now time.Time) (Binding, error) {
	identity, err := NewCanonicalIdentity(input.Identity)
	if err != nil {
		return Binding{}, err
	}
	return NewBindingForIdentity(identity, input.WorkspacePath, input.HostWorkspaceKey, input.DisplayName, now)
}

func NewBindingForIdentity(identity CanonicalIdentity, workspacePath, hostWorkspaceKey, displayName string, now time.Time) (Binding, error) {
	key, err := DeriveWorkspaceKey(identity)
	if err != nil {
		return Binding{}, err
	}
	path, err := canonicalPath(workspacePath)
	if err != nil {
		return Binding{}, err
	}
	if len(displayName) > 200 || !utf8.ValidString(displayName) || len(hostWorkspaceKey) > 512 {
		return Binding{}, fmt.Errorf("%w: binding metadata", ErrInvalidInput)
	}
	timestamp := now.UTC().Format(time.RFC3339Nano)
	return Binding{
		SchemaVersion: SchemaVersion, WorkspaceKey: key, CanonicalIdentity: identity,
		Workspace:         Workspace{WorkspacePath: path, WorkspaceKey: hostWorkspaceKey},
		WorkspacePathHash: HashString(path), DisplayName: displayName, Mode: "interactive",
		InteractiveCompatible: false, Enabled: false, ConnectionGeneration: 0,
		CreatedAt: timestamp, UpdatedAt: timestamp,
	}, nil
}

func validateBinding(binding Binding) error {
	if binding.SchemaVersion != SchemaVersion || !workspaceKeyPattern.MatchString(binding.WorkspaceKey) || binding.Mode != "interactive" {
		return fmt.Errorf("%w: binding schema", ErrInvalidInput)
	}
	key, err := DeriveWorkspaceKey(binding.CanonicalIdentity)
	if err != nil || key != binding.WorkspaceKey {
		return ErrWorkspaceCollision
	}
	if binding.Workspace.WorkspacePath == "" || !filepath.IsAbs(binding.Workspace.WorkspacePath) || binding.WorkspacePathHash != HashString(binding.Workspace.WorkspacePath) {
		return fmt.Errorf("%w: binding workspace evidence", ErrInvalidInput)
	}
	if binding.UnmanagedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, binding.UnmanagedAt); err != nil || binding.Enabled || !binding.InteractiveCompatible || binding.ConnectionGeneration == 0 {
			return ErrWorkspaceVerification
		}
	}
	if binding.Enabled && !binding.InteractiveCompatible {
		return fmt.Errorf("%w: enabled binding lacks compatibility", ErrInvalidInput)
	}
	return nil
}

type Lifecycle struct {
	State      string  `json:"state"`
	Generation uint64  `json:"generation"`
	Revision   uint64  `json:"revision"`
	LastError  *string `json:"lastError"`
}

type Claim struct {
	Role                 string    `json:"role"`
	SessionID            string    `json:"sessionId"`
	State                string    `json:"state"`
	ClaimGeneration      uint64    `json:"claimGeneration"`
	ClaimedAt            string    `json:"claimedAt"`
	LastObservedAt       string    `json:"lastObservedAt"`
	ConnectionGeneration uint64    `json:"connectionGeneration"`
	Lifecycle            Lifecycle `json:"lifecycle"`
	EvidenceCode         string    `json:"evidenceCode"`
}

type ClaimTombstone struct {
	Role            string `json:"role"`
	SessionID       string `json:"sessionId"`
	ClaimGeneration uint64 `json:"claimGeneration"`
	ReleasedAt      string `json:"releasedAt"`
	EvidenceCode    string `json:"evidenceCode"`
}

type Roster struct {
	SchemaVersion     int              `json:"schemaVersion"`
	WorkspaceKey      string           `json:"workspaceKey"`
	Generation        uint64           `json:"generation"`
	Claims            []Claim          `json:"claims"`
	ReleaseTombstones []ClaimTombstone `json:"releaseTombstones"`
}

type ClaimEvidence struct {
	WorkspaceKey         string
	Role                 string
	SessionID            string
	ClaimGeneration      uint64
	ConnectionGeneration uint64
	ObservedAt           time.Time
	HookVerified         bool
}

type ReleaseRequest struct {
	WorkspaceKey    string
	Role            string
	SessionID       string
	ClaimGeneration uint64
}

type ActivationEvidence struct {
	TrustPassed                bool
	LifecyclePassed            bool
	BidirectionalHistoryPassed bool
	InteractiveCompatible      bool
	ConnectionGeneration       uint64
}

type MessageState string

const (
	Pending           MessageState = "pending"
	ReadyToSend       MessageState = "readyToSend"
	Sending           MessageState = "sending"
	Delivered         MessageState = "delivered"
	PendingRetry      MessageState = "pendingRetry"
	ReconcileRequired MessageState = "reconcileRequired"
	DeadLetter        MessageState = "deadLetter"
)

type DeliveryReceipt struct {
	NativeOperationID string `json:"nativeOperationId,omitempty"`
	AcknowledgedAt    string `json:"acknowledgedAt"`
	Confirmed         bool   `json:"confirmed"`
	Reconciled        bool   `json:"reconciled"`
}

type Message struct {
	SchemaVersion   int              `json:"schemaVersion"`
	MessageID       string           `json:"messageId"`
	WorkspaceKey    string           `json:"workspaceKey"`
	TargetSessionID string           `json:"targetSessionId"`
	TargetRole      string           `json:"targetRole"`
	Sender          string           `json:"sender"`
	Kind            string           `json:"kind"`
	Priority        string           `json:"priority"`
	Text            string           `json:"text"`
	IdempotencyKey  string           `json:"idempotencyKey"`
	PayloadHash     string           `json:"payloadHash"`
	Sequence        uint64           `json:"sequence"`
	State           MessageState     `json:"state"`
	CreatedAt       string           `json:"createdAt"`
	Attempts        uint64           `json:"attempts"`
	NextAttemptAt   *string          `json:"nextAttemptAt"`
	LastErrorCode   *string          `json:"lastErrorCode"`
	Receipt         *DeliveryReceipt `json:"receipt,omitempty"`
}

type RouteInput struct {
	WorkspaceKey    string
	TargetRole      string
	TargetSessionID string
	Sender          string
	Kind            string
	Priority        string
	Text            string
	IdempotencyKey  string
}

type RouteReceipt struct {
	OK        bool            `json:"ok"`
	Duplicate bool            `json:"duplicate"`
	Via       string          `json:"via"`
	Message   MessageMetadata `json:"message"`
}

type MessageMetadata struct {
	MessageID       string       `json:"messageId"`
	WorkspaceKey    string       `json:"workspaceKey"`
	TargetSessionID string       `json:"targetSessionId"`
	TargetRole      string       `json:"targetRole"`
	Sender          string       `json:"sender"`
	Kind            string       `json:"kind"`
	Priority        string       `json:"priority"`
	Sequence        uint64       `json:"sequence"`
	State           MessageState `json:"state"`
	CreatedAt       string       `json:"createdAt"`
	Attempts        uint64       `json:"attempts"`
	LastErrorCode   *string      `json:"lastErrorCode,omitempty"`
}

func Metadata(message Message) MessageMetadata {
	return MessageMetadata{
		MessageID: message.MessageID, WorkspaceKey: message.WorkspaceKey,
		TargetSessionID: message.TargetSessionID, TargetRole: message.TargetRole,
		Sender: message.Sender, Kind: message.Kind, Priority: message.Priority,
		Sequence: message.Sequence, State: message.State, CreatedAt: message.CreatedAt,
		Attempts: message.Attempts, LastErrorCode: cloneString(message.LastErrorCode),
	}
}

// Recipient is verified principal evidence supplied by the authenticated API layer.
type Recipient struct {
	WorkspaceKey         string
	SessionID            string
	Role                 string
	ClaimGeneration      uint64
	ConnectionGeneration uint64
}

type ReadQuery struct {
	AfterSequence uint64
	Limit         int
	States        []MessageState
}

type MailboxStatus struct {
	Pending               int     `json:"pending"`
	PriorityPending       int     `json:"priorityPending"`
	Delivered             int     `json:"delivered"`
	DeadLetter            int     `json:"deadLetter"`
	OldestPendingSequence *uint64 `json:"oldestPendingSequence,omitempty"`
	LastErrorCode         *string `json:"lastErrorCode"`
	RoutineBytes          int64   `json:"routineBytes"`
	PriorityBytes         int64   `json:"priorityBytes"`
}

type TransitionRequest struct {
	MessageID        string
	From             MessageState
	To               MessageState
	ExpectedSequence uint64
	Recipient        Recipient
	NextAttemptAt    *time.Time
	LastErrorCode    *string
	Receipt          *DeliveryReceipt
	OperatorApproved bool
}

type ExportReceipt struct {
	MessageID       string
	SourceSHA256    string
	ArchiveApproved bool
	Inspected       bool
}

type SessionHealth struct {
	SessionID     string  `json:"sessionId"`
	State         string  `json:"state"`
	Generation    uint64  `json:"generation"`
	Revision      uint64  `json:"revision"`
	WakeAttempted bool    `json:"wakeAttempted"`
	WakeSucceeded bool    `json:"wakeSucceeded"`
	EvidenceCode  string  `json:"evidenceCode"`
	LastErrorCode *string `json:"lastErrorCode,omitempty"`
}

type Health struct {
	SchemaVersion        int             `json:"schemaVersion"`
	WorkspaceKey         string          `json:"workspaceKey"`
	State                string          `json:"state"`
	ObservedAt           string          `json:"observedAt"`
	ConnectionGeneration uint64          `json:"connectionGeneration"`
	Sessions             []SessionHealth `json:"sessions"`
}

type EventDetails struct {
	NativeGeneration     uint64 `json:"nativeGeneration,omitempty"`
	NativeRevision       uint64 `json:"nativeRevision,omitempty"`
	LifecycleGeneration  uint64 `json:"lifecycleGeneration,omitempty"`
	ConnectionGeneration uint64 `json:"connectionGeneration,omitempty"`
	MessageSequence      uint64 `json:"messageSequence,omitempty"`
	Attempts             uint64 `json:"attempts,omitempty"`
	State                string `json:"state,omitempty"`
	ErrorCode            string `json:"errorCode,omitempty"`
}

type Event struct {
	At                   string       `json:"at"`
	WorkspaceKey         string       `json:"workspaceKey"`
	Code                 string       `json:"code"`
	SessionIDHash        string       `json:"sessionIdHash,omitempty"`
	ConnectionGeneration uint64       `json:"connectionGeneration"`
	Sequence             uint64       `json:"sequence"`
	Details              EventDetails `json:"details"`
}

type EventQuery struct {
	AfterSequence uint64
	Code          string
	SessionID     string
	From          *time.Time
	To            *time.Time
	Limit         int
}

type Limits struct {
	MaxPendingPerWorkspace            int
	MaxPriorityPendingPerWorkspace    int
	MaxDeliveredRetainedPerWorkspace  int
	MaxDeadLetterRetainedPerWorkspace int
	MaxBodyChars                      int
	MaxMessageBytes                   int64
	MaxBytesPerWorkspace              int64
	ReservedPriorityBytesPerWorkspace int64
	MaxSessionsPerHealthSnapshot      int
	MaxEventBytesPerWorkspace         int64
	MaxEventFileBytes                 int64
	MaxWorkspaces                     int
	Global                            GlobalLimits
}

type GlobalLimits struct {
	MaxBytesAllWorkspaces              int64
	ReservedPriorityBytesAllWorkspaces int64
}

func DefaultLimits() Limits {
	return Limits{
		MaxPendingPerWorkspace: 100, MaxPriorityPendingPerWorkspace: 20,
		MaxDeliveredRetainedPerWorkspace: 500, MaxDeadLetterRetainedPerWorkspace: 200,
		MaxBodyChars: 4000, MaxMessageBytes: 16384,
		MaxBytesPerWorkspace: 536870912, ReservedPriorityBytesPerWorkspace: 67108864,
		MaxSessionsPerHealthSnapshot: 10,
		MaxEventBytesPerWorkspace:    134217728, MaxEventFileBytes: 1048576,
		MaxWorkspaces: MaxConfiguredWorkspaces,
		Global:        GlobalLimits{MaxBytesAllWorkspaces: 1073741824, ReservedPriorityBytesAllWorkspaces: 268435456},
	}
}

func normalizeLimits(limits Limits) Limits {
	defaults := DefaultLimits()
	positiveInt := func(value *int, fallback int) {
		if *value <= 0 {
			*value = fallback
		}
	}
	positiveInt64 := func(value *int64, fallback int64) {
		if *value <= 0 {
			*value = fallback
		}
	}
	positiveInt(&limits.MaxPendingPerWorkspace, defaults.MaxPendingPerWorkspace)
	positiveInt(&limits.MaxPriorityPendingPerWorkspace, defaults.MaxPriorityPendingPerWorkspace)
	positiveInt(&limits.MaxDeliveredRetainedPerWorkspace, defaults.MaxDeliveredRetainedPerWorkspace)
	positiveInt(&limits.MaxDeadLetterRetainedPerWorkspace, defaults.MaxDeadLetterRetainedPerWorkspace)
	positiveInt(&limits.MaxBodyChars, defaults.MaxBodyChars)
	positiveInt64(&limits.MaxMessageBytes, defaults.MaxMessageBytes)
	positiveInt64(&limits.MaxBytesPerWorkspace, defaults.MaxBytesPerWorkspace)
	positiveInt64(&limits.ReservedPriorityBytesPerWorkspace, defaults.ReservedPriorityBytesPerWorkspace)
	positiveInt(&limits.MaxSessionsPerHealthSnapshot, defaults.MaxSessionsPerHealthSnapshot)
	positiveInt(&limits.MaxWorkspaces, defaults.MaxWorkspaces)
	positiveInt64(&limits.MaxEventBytesPerWorkspace, defaults.MaxEventBytesPerWorkspace)
	positiveInt64(&limits.MaxEventFileBytes, defaults.MaxEventFileBytes)
	positiveInt64(&limits.Global.MaxBytesAllWorkspaces, defaults.Global.MaxBytesAllWorkspaces)
	positiveInt64(&limits.Global.ReservedPriorityBytesAllWorkspaces, defaults.Global.ReservedPriorityBytesAllWorkspaces)
	return limits
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func validMessageState(state MessageState) bool {
	switch state {
	case Pending, ReadyToSend, Sending, Delivered, PendingRetry, ReconcileRequired, DeadLetter:
		return true
	default:
		return false
	}
}

func validPriority(priority string) bool  { return priority == "normal" || priority == "urgent" }
func activeState(state MessageState) bool { return state != Delivered && state != DeadLetter }

func boundedOpaque(value string, minimum, maximum int) bool {
	length := utf8.RuneCountInString(value)
	if length < minimum || length > maximum || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return strings.TrimSpace(value) != ""
}
