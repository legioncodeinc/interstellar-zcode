// Package runtime connects authenticated supervisor calls to one workspace actor and host.
package runtime

import (
	"context"
	"encoding/json"
	"regexp"
	"sync"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

var workspaceKeyPattern = regexp.MustCompile(`^ws1_[0-9a-f]{20}$`)

type WorkspaceActor interface {
	Binding() workspace.Binding
	Roster() workspace.Roster
	Claim(workspace.ClaimEvidence) (workspace.Claim, error)
	ConfirmClaim(workspace.ClaimEvidence) (workspace.Claim, error)
	Release(workspace.ReleaseRequest) error
	Route(workspace.RouteInput) (workspace.RouteReceipt, error)
	MailboxRead(workspace.Recipient, workspace.ReadQuery) ([]workspace.Message, error)
	MailboxStatus() workspace.MailboxStatus
	Transition(workspace.TransitionRequest) (workspace.Message, error)
	Health() workspace.Health
	ObserveHealth(workspace.Health) error
	Status() workspace.WorkspaceStatus
	Events(workspace.EventQuery) ([]workspace.Event, error)
}

type WorkspaceManager interface {
	Bind(workspace.BindInput) (workspace.Binding, error)
	Workspace(string) (*workspace.Actor, error)
}

type Config struct {
	Desktop          *ipc.Desktop
	WorkspaceKey     string
	Auth             *auth.Engine
	Actor            WorkspaceActor
	Manager          WorkspaceManager
	HostFactory      HostFactory
	OriginalModel    nativeprotocol.ModelSelection
	Inventory        HostInventory
	VerifyActivation func(context.Context, workspace.ClaimEvidence) error
	Now              func() time.Time
}

type Backend struct {
	desktop          *ipc.Desktop
	workspaceKey     string
	auth             *auth.Engine
	actor            WorkspaceActor
	manager          WorkspaceManager
	hostFactory      HostFactory
	model            nativeprotocol.ModelSelection
	resolver         *ModelResolver
	verifyActivation func(context.Context, workspace.ClaimEvidence) error
	now              func() time.Time

	eventReadMu    sync.Mutex
	hostMu         sync.Mutex
	host           Host
	hostGeneration uint64
	closed         bool
	connections    map[string]struct{}
}

func New(config Config) (*Backend, error) {
	if !workspaceKeyPattern.MatchString(config.WorkspaceKey) || config.Auth == nil || config.Actor == nil && config.Manager == nil || config.HostFactory == nil {
		return nil, api.Reject("invalidConfiguration")
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Backend{
		desktop:          config.Desktop,
		workspaceKey:     config.WorkspaceKey,
		auth:             config.Auth,
		actor:            config.Actor,
		manager:          config.Manager,
		hostFactory:      config.HostFactory,
		model:            config.OriginalModel,
		resolver:         NewModelResolver(config.OriginalModel, config.Inventory),
		verifyActivation: config.VerifyActivation,
		now:              now,
		connections:      make(map[string]struct{}),
	}, nil
}

func NewBackend(config Config) (*Backend, error) { return New(config) }

var _ core.Backend = (*Backend)(nil)
var _ core.LifecycleBackend = (*Backend)(nil)

func (b *Backend) workspace() (WorkspaceActor, error) {
	if b.actor != nil {
		return b.actor, nil
	}
	if b.manager == nil {
		return nil, api.Reject("workspaceUnknown")
	}
	actor, err := b.manager.Workspace(b.workspaceKey)
	if err != nil {
		return nil, err
	}
	return actor, nil
}

func nativeBinding(binding workspace.Binding) nativeprotocol.WorkspaceBinding {
	return nativeprotocol.WorkspaceBinding{
		WorkspacePath: binding.Workspace.WorkspacePath,
		WorkspaceKey:  binding.Workspace.WorkspaceKey,
	}
}

func (b *Backend) hostFor(ctx context.Context, binding workspace.Binding) (Host, error) {
	b.hostMu.Lock()
	defer b.hostMu.Unlock()
	if b.closed {
		return nil, api.Reject("workspaceDisabled")
	}
	if b.host != nil && b.hostGeneration == binding.ConnectionGeneration {
		if health, ok := b.host.(interface{ Healthy() bool }); !ok || health.Healthy() {
			return b.host, nil
		}
	}
	if b.host != nil {
		_ = b.host.Close(ctx)
		b.host = nil
	}
	host, err := b.hostFactory(ctx, binding)
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, api.Reject("runtimeNotReady")
	}
	if setter, ok := host.(interface {
		SetModelResolver(nativeprotocol.ModelResolver)
	}); ok {
		setter.SetModelResolver(b.resolver)
	}
	b.host = host
	b.hostGeneration = binding.ConnectionGeneration
	return host, nil
}

func (b *Backend) isClosed() bool {
	b.hostMu.Lock()
	defer b.hostMu.Unlock()
	return b.closed
}

func (b *Backend) trackConnection(connectionID string) error {
	b.hostMu.Lock()
	defer b.hostMu.Unlock()
	if b.closed {
		return api.Reject("workspaceDisabled")
	}
	b.connections[connectionID] = struct{}{}
	return nil
}

func (b *Backend) Close(ctx context.Context) (err error) {
	defer func() { err = safeError(err) }()
	b.hostMu.Lock()
	if b.closed {
		b.hostMu.Unlock()
		return nil
	}
	b.closed = true
	host := b.host
	b.host = nil
	connections := make([]string, 0, len(b.connections))
	for connectionID := range b.connections {
		connections = append(connections, connectionID)
	}
	b.connections = make(map[string]struct{})
	b.hostMu.Unlock()
	for _, connectionID := range connections {
		b.auth.CloseConnection(connectionID)
	}
	if host != nil {
		return host.Close(ctx)
	}
	return nil
}

type snapshotBindingLabels struct {
	DisplayName           string `json:"displayName"`
	Mode                  string `json:"mode"`
	Enabled               bool   `json:"enabled"`
	InteractiveCompatible bool   `json:"interactiveCompatible"`
}

func (b *Backend) Snapshot(ctx context.Context) (result json.RawMessage, err error) {
	defer func() {
		err = safeError(err)
		if err != nil {
			result = nil
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.isClosed() {
		return nil, api.Reject("workspaceDisabled")
	}
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	binding := actor.Binding()
	health := actor.Health()
	roster := actor.Roster()
	mailbox := actor.MailboxStatus()
	healthCounts := map[string]int{"total": len(health.Sessions)}
	lastErrorCode := ""
	if mailbox.LastErrorCode != nil {
		lastErrorCode = *mailbox.LastErrorCode
	}
	for _, session := range health.Sessions {
		healthCounts[session.State]++
		if session.LastErrorCode != nil {
			lastErrorCode = *session.LastErrorCode
		}
	}
	roleCounts := map[string]int{"total": len(roster.Claims)}
	for _, claim := range roster.Claims {
		roleCounts[claim.State]++
	}
	return api.JSON(map[string]any{
		"schemaVersion": 1,
		"workspaceKey":  b.workspaceKey,
		"bindingLabels": snapshotBindingLabels{
			DisplayName: binding.DisplayName, Mode: binding.Mode,
			Enabled: binding.Enabled, InteractiveCompatible: binding.InteractiveCompatible,
		},
		"state":                health.State,
		"observedAt":           health.ObservedAt,
		"connectionGeneration": health.ConnectionGeneration,
		"lastErrorCode":        lastErrorCode,
		"health":               healthCounts,
		"roles":                roleCounts,
		"mailbox":              map[string]int{"pending": mailbox.Pending, "priorityPending": mailbox.PriorityPending, "delivered": mailbox.Delivered, "deadLetter": mailbox.DeadLetter},
	})
}
