package runtime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func (b *Backend) route(ctx context.Context, authenticated auth.AuthenticatedContext, params routeParams) (json.RawMessage, error) {
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	binding := actor.Binding()
	claim, err := b.verifiedRouteTarget(actor.Roster(), binding, params)
	if err != nil {
		return nil, err
	}
	recipient := workspace.Recipient{
		WorkspaceKey: b.workspaceKey, Role: claim.Role, SessionID: claim.SessionID,
		ClaimGeneration: claim.ClaimGeneration, ConnectionGeneration: claim.ConnectionGeneration,
	}
	receipt, err := actor.Route(workspace.RouteInput{
		WorkspaceKey: b.workspaceKey, TargetRole: params.TargetRole, TargetSessionID: params.TargetSessionID,
		Sender: string(authenticated.Role), Kind: params.Kind, Priority: params.Priority,
		Text: params.Text, IdempotencyKey: params.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	metadata := receipt.Message
	switch metadata.State {
	case workspace.Delivered, workspace.Sending, workspace.ReconcileRequired, workspace.DeadLetter:
		return api.JSON(receipt)
	}
	var current workspace.Message
	if metadata.State == workspace.Pending || metadata.State == workspace.PendingRetry {
		current, err = b.transition(actor, workspace.TransitionRequest{
			MessageID: metadata.MessageID, From: metadata.State, To: workspace.ReadyToSend,
			ExpectedSequence: metadata.Sequence, Recipient: recipient,
		})
		if err != nil {
			return nil, err
		}
		metadata = workspace.Metadata(current)
	}
	if metadata.State != workspace.ReadyToSend {
		return nil, api.Reject("invalidMessageTransition")
	}
	// Validate the recipient with the transport that will actually deliver.
	// Desktop rechecks it at admission. The lifecycle probe owns the separate
	// app-server event cursor, which can advance while Desktop is receiving.
	var observation hostObservation
	if b.desktop != nil {
		probe, probeErr := b.desktop.Call(ctx, ipc.DesktopRequest{Action: "inspect", Path: binding.Workspace.WorkspacePath, SessionID: claim.SessionID, RequestID: "inspect-" + metadata.MessageID})
		if probeErr == nil && probe.SessionID != claim.SessionID {
			probeErr = api.Reject("desktop-mismatch")
		}
		if probeErr == nil && probe.State != "idle" {
			probeErr = api.Reject("desktop-busy")
		}
		if probeErr != nil {
			b.failBeforeSend(actor, recipient, metadata, api.Reject(nativeprotocol.CodeRuntimeNotReady))
			return nil, probeErr
		}
	} else {
		observation, err = b.observeSession(ctx, actor, claim, true)
		if err != nil {
			b.failBeforeSend(actor, recipient, metadata, err)
			return nil, err
		}
	}
	current, err = b.transition(actor, workspace.TransitionRequest{
		MessageID: metadata.MessageID, From: workspace.ReadyToSend, To: workspace.Sending,
		ExpectedSequence: metadata.Sequence, Recipient: recipient,
	})
	if err != nil {
		return nil, err
	}
	if b.desktop != nil {
		// Only Desktop can publish into the open renderer and task index. Never
		// fall through to a standalone app-server after a rejected or unknown write.
		result, err := b.desktop.Call(ctx, ipc.DesktopRequest{Action: "send", Path: binding.Workspace.WorkspacePath, SessionID: claim.SessionID, RequestID: metadata.MessageID, Prompt: params.Text})
		if err != nil || result.SessionID != claim.SessionID || result.CommandID == "" || len(result.CommandID) > 240 {
			if err == nil {
				err = api.Reject("desktop-mismatch")
			}
			code := api.ErrorCode(err)
			switch code {
			case "desktop-busy", "desktopDisconnected", "desktop-not-granted", "desktop-unavailable", "desktop-forbidden", "desktop-rejected", "desktop-missing":
				b.failAfterSend(actor, recipient, current, api.Reject(nativeprotocol.CodeRuntimeNotReady))
			default:
				b.failAfterSend(actor, recipient, current, api.Reject(nativeprotocol.CodeReconcileRequired))
			}
			return nil, err
		}
		receipt.Via = "desktop"
		return b.recordDelivery(actor, recipient, current, receipt, "desktop:"+result.CommandID)
	}
	sendReceipt, err := b.sendToHost(ctx, actor, claim, params.Text)
	if err == nil && (!sendReceipt.Accepted || sendReceipt.SessionID != claim.SessionID) {
		err = api.Reject(nativeprotocol.CodeReconcileRequired)
	}
	if err != nil {
		b.failAfterSend(actor, recipient, current, err)
		return nil, err
	}
	if err := b.confirmNativeDelivery(ctx, actor, observation, claim, sendReceipt); err != nil {
		b.failAfterSend(actor, recipient, current, api.Reject(nativeprotocol.CodeReconcileRequired))
		return nil, err
	}
	if sendReceipt.NativeOperationID == "" && sendReceipt.InputID != "" {
		sendReceipt.NativeOperationID = "input:" + sendReceipt.InputID
	}
	return b.recordDelivery(actor, recipient, current, receipt, sendReceipt.NativeOperationID)
}
func (b *Backend) recordDelivery(actor WorkspaceActor, recipient workspace.Recipient, current workspace.Message, receipt workspace.RouteReceipt, operation string) (json.RawMessage, error) {
	acknowledged := b.now().UTC().Format(time.RFC3339Nano)
	current, err := b.transition(actor, workspace.TransitionRequest{
		MessageID: current.MessageID, From: workspace.Sending, To: workspace.Delivered,
		ExpectedSequence: current.Sequence, Recipient: recipient,
		Receipt: &workspace.DeliveryReceipt{NativeOperationID: operation, AcknowledgedAt: acknowledged, Confirmed: true},
	})
	if err != nil {
		return nil, err
	}
	receipt.Message = workspace.Metadata(current)

	return api.JSON(receipt)
}

func messageMetadata(message workspace.Message) workspace.MessageMetadata {
	return workspace.MessageMetadata{
		MessageID: message.MessageID, WorkspaceKey: message.WorkspaceKey,
		TargetSessionID: message.TargetSessionID, TargetRole: message.TargetRole,
		Sender: message.Sender, Kind: message.Kind, Priority: message.Priority,
		Sequence: message.Sequence, State: message.State, CreatedAt: message.CreatedAt,
		Attempts: message.Attempts, LastErrorCode: message.LastErrorCode,
	}
}

func (b *Backend) verifiedRouteTarget(roster workspace.Roster, binding workspace.Binding, params routeParams) (workspace.Claim, error) {
	var claim workspace.Claim
	found := false
	for _, candidate := range roster.Claims {
		matches := (params.TargetRole != "" || params.TargetSessionID != "") &&
			(params.TargetRole == "" || candidate.Role == params.TargetRole) &&
			(params.TargetSessionID == "" || candidate.SessionID == params.TargetSessionID)
		if matches && (candidate.State == "starting" || candidate.State == "owned") {
			claim = candidate
			found = true
			break
		}
	}
	if !found {
		return workspace.Claim{}, api.Reject("targetUnknown")
	}
	if claim.ConnectionGeneration != binding.ConnectionGeneration {
		return workspace.Claim{}, api.Reject("staleGeneration")
	}
	for _, principal := range b.auth.ListActivePrincipals(b.workspaceKey) {
		if principal.SessionID == claim.SessionID && string(principal.Role) == claim.Role && principal.VerifiedAt != nil &&
			(principal.State == auth.PrincipalStarting || principal.State == auth.PrincipalOwned || principal.State == auth.PrincipalReady) {
			return claim, nil
		}
	}
	return workspace.Claim{}, api.Reject("targetUnknown")
}

func (b *Backend) transition(actor WorkspaceActor, request workspace.TransitionRequest) (workspace.Message, error) {
	message, err := actor.Transition(request)
	if err != nil {
		return workspace.Message{}, err
	}
	return message, nil
}

func (b *Backend) sendToHost(ctx context.Context, actor WorkspaceActor, claim workspace.Claim, text string) (nativeprotocol.SendReceipt, error) {
	host, err := b.hostFor(ctx, actor.Binding())
	if err != nil {
		return nativeprotocol.SendReceipt{}, err
	}
	inputID, err := nativeprotocol.NewInputID()
	if err != nil {
		return nativeprotocol.SendReceipt{}, err
	}
	return host.Send(ctx, nativeprotocol.SendRequest{
		InputID: inputID, RequireNextStateRevision: true,
		SessionID: claim.SessionID, Content: text, ToolDenylist: []string{},
		ModelSelection: b.model, ProviderRefreshReason: "supervisorRoute",
	})
}

func (b *Backend) failBeforeSend(actor WorkspaceActor, recipient workspace.Recipient, message workspace.MessageMetadata, cause error) {
	switch errorCode(cause) {
	case nativeprotocol.CodeConnectionClosed, nativeprotocol.CodeInvalidProtocol, nativeprotocol.CodeInvalidResponse, nativeprotocol.CodeTimeout, nativeprotocol.CodeUnsupportedCap, "nativeRequestFailed", "desktopProjectUnavailable":
		cause = api.Reject(nativeprotocol.CodeRebindUnconfirmed)
	}
	current, err := actor.Transition(workspace.TransitionRequest{
		MessageID: message.MessageID, From: message.State, To: workspace.Sending,
		ExpectedSequence: message.Sequence, Recipient: recipient,
	})
	if err != nil {
		return
	}
	b.failAfterSend(actor, recipient, current, cause)
}

func (b *Backend) failAfterSend(actor WorkspaceActor, recipient workspace.Recipient, message workspace.Message, cause error) {
	code := errorCode(cause)
	request := workspace.TransitionRequest{
		MessageID: message.MessageID, From: workspace.Sending,
		ExpectedSequence: message.Sequence, Recipient: recipient, LastErrorCode: &code,
	}
	switch code {
	case nativeprotocol.CodeReconcileRequired:
		request.To = workspace.ReconcileRequired
	case "sessionBusy", "busy", "staleGeneration", "staleBinding", nativeprotocol.CodeModelUnavailable, nativeprotocol.CodeRuntimeNotReady, nativeprotocol.CodeRebindUnconfirmed:
		request.To = workspace.PendingRetry
		next := b.now().UTC().Add(time.Second)
		request.NextAttemptAt = &next
	default:
		request.To = workspace.DeadLetter
	}
	_, _ = actor.Transition(request)
}
