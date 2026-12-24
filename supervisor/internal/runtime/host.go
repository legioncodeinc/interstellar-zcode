package runtime

import (
	"context"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

// Host is the native surface used by the runtime. History reads are deliberately absent.
type Host interface {
	ListSessions(context.Context, nativeprotocol.WorkspaceBinding, int) ([]nativeprotocol.SessionSummary, error)
	LifecycleState(context.Context, string) (nativeprotocol.LifecycleState, error)
	EnsureReady(context.Context, string) error
	Send(context.Context, nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error)
	Close(context.Context) error
}

var _ Host = (nativeprotocol.NativeSession)(nil)

// HostFactory opens a host for the current durable workspace binding.
type HostFactory func(context.Context, workspace.Binding) (Host, error)

// HostInventoryFunc adapts a function to HostInventory.
type HostInventoryFunc func(context.Context) ([]nativeprotocol.ModelSelection, error)

func (f HostInventoryFunc) AvailableModels(ctx context.Context) ([]nativeprotocol.ModelSelection, error) {
	return f(ctx)
}
