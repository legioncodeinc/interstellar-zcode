package runtime

import (
	"context"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

// confirmNativeDelivery joins an admitted native operation to independently read
// history and the current lifecycle fence. No message bodies become evidence.
func (b *Backend) confirmNativeDelivery(ctx context.Context, actor WorkspaceActor, before hostObservation, claim workspace.Claim, receipt nativeprotocol.SendReceipt) error {
	if !receipt.Accepted || receipt.SessionID != claim.SessionID || receipt.NativeOperationID == "" && receipt.InputID == "" {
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
	if receipt.NativeOperationID == "" {
		if err != nil || state.SessionID != claim.SessionID || state.Generation != before.state.Generation || state.Revision < before.state.Revision || state.LastError != nil || (state.State != "ready" && state.State != "busy") || receipt.StateRevision == 0 {
			return api.Reject(nativeprotocol.CodeReconcileRequired)
		}
		deadline, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		for {
			rows, readErr := history.Messages(deadline, claim.SessionID, 100)
			if readErr != nil {
				return api.Reject(nativeprotocol.CodeReconcileRequired)
			}
			matches := 0
			for _, row := range rows {
				if row.Role == "user" && row.Metadata.InputID == receipt.InputID {
					matches++
				}
			}
			if matches == 1 {
				return nil
			}
			if matches > 1 {
				return api.Reject(nativeprotocol.CodeReconcileRequired)
			}
			select {
			case <-deadline.Done():
				return api.Reject(nativeprotocol.CodeReconcileRequired)
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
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

// Wait on the live sender's connection. A second connection may retain the
// snapshot from before a response was streamed.
func (b *Backend) CheckCrewReply(ctx context.Context, session, input, expected string) error {
	actor, err := b.workspace()
	if err != nil {
		return err
	}
	for _, claim := range actor.Roster().Claims {
		if claim.State != "owned" || claim.SessionID != session {
			continue
		}
		host, err := b.hostFor(ctx, actor.Binding())
		if err != nil {
			return err
		}
		reader, ok := host.(interface {
			WaitForReply(context.Context, string, string) (string, error)
		})
		if !ok {
			return api.Reject("unsupportedCapability")
		}
		reply, err := reader.WaitForReply(ctx, session, input)
		if err != nil {
			return err
		}
		if strings.TrimSpace(reply) != expected {
			return api.Reject("unexpectedCrewReply")
		}
		return nil
	}
	return api.Reject("roleNotClaimed")
}
