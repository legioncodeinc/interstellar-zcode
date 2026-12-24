package runtime

import (
	"context"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

// confirmNativeDelivery joins an admitted native operation to independently read
// history and the current lifecycle fence. No message bodies become evidence.
func (b *Backend) confirmNativeDelivery(ctx context.Context, actor WorkspaceActor, before hostObservation, claim workspace.Claim, receipt nativeprotocol.SendReceipt) error {
	if !receipt.Accepted || receipt.SessionID != claim.SessionID || receipt.NativeOperationID == "" {
		return api.Reject(nativeprotocol.CodeReconcileRequired)
	}
	host, err := b.hostFor(ctx, actor.Binding())
	if err != nil {
		return err
	}
	history, ok := host.(historyMarkerHost)
	if !ok {
		return api.Reject(nativeprotocol.CodeReconcileRequired)
	}
	state, err := host.LifecycleState(ctx, claim.SessionID)
	if err != nil || state.SessionID != claim.SessionID || state.Generation != before.state.Generation || state.Revision != receipt.StateRevision || state.Revision < before.state.Revision {
		return api.Reject(nativeprotocol.CodeReconcileRequired)
	}
	messages, err := history.Messages(ctx, claim.SessionID, 200)
	if err != nil {
		return api.Reject(nativeprotocol.CodeReconcileRequired)
	}
	matched := 0
	for _, message := range messages {
		if message.Metadata.OperationID == receipt.NativeOperationID {
			matched++
		}
	}
	if matched != 1 {
		return api.Reject(nativeprotocol.CodeReconcileRequired)
	}
	return nil
}
