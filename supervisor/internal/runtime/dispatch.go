package runtime

import (
	"context"
	"encoding/json"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func (b *Backend) Dispatch(ctx context.Context, req api.Request) (result json.RawMessage, err error) {
	defer func() {
		err = safeError(err)
		if err != nil {
			result = nil
		}
	}()
	if req.WorkspaceKey != b.workspaceKey {
		return nil, api.Reject("workspaceScopeRejected")
	}
	if b.isClosed() {
		return nil, api.Reject("workspaceDisabled")
	}
	requestID, err := auth.ParseRPCID(req.RPCID)
	if err != nil {
		return nil, err
	}
	requestID, err = delegationRPCID(req, requestID)
	if err != nil {
		return nil, err
	}
	authenticated, err := b.auth.VerifyRequest(ctx, req.Method, requestID, req.Params, func(ctx context.Context, params json.RawMessage) error {
		if req.Method == bootstrap.DelegationMethod {
			return validateDelegationParams(params)
		}
		return b.validateApplicationParams(req.Method, params)
	})
	if err != nil {
		return nil, err
	}
	if err := authenticated.RequireWorkspace(b.workspaceKey); err != nil {
		return nil, err
	}
	if err := b.trackConnection(authenticated.ConnectionID); err != nil {
		return nil, err
	}
	ctx = auth.WithAuthenticatedContext(ctx, authenticated)

	switch req.Method {
	case bootstrap.DelegationMethod:
		var request bootstrap.DelegationRequest
		if err := strictParams(withoutProof(req.Params), &request); err != nil {
			return nil, err
		}
		return b.delegate(ctx, authenticated, request)
	case "workspace_bind":
		var params bindParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.bind(params)
	case "role_claim":
		var params roleParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.claim(ctx, authenticated, params)
	case "role_release":
		var params roleParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.release(authenticated, params)
	case "route":
		var params routeParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.route(ctx, authenticated, params)
	case "keepalive":
		var params keepaliveParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.keepalive(ctx, authenticated, params)
	case "role_list":
		actor, err := b.workspace()
		if err != nil {
			return nil, err
		}
		// A persisted claim cannot establish that Desktop is connected. Supply
		// current transport and binding data only to the authenticated caller.
		// Do not ask Desktop to inspect the chat from inside its own hook.
		binding := actor.Binding()
		return api.JSON(struct {
			workspace.Roster
			DesktopConnected     bool   `json:"desktopConnected"`
			ConnectionGeneration uint64 `json:"connectionGeneration"`
			Interactive          bool   `json:"interactive"`
		}{actor.Roster(), b.desktop.Connected(), binding.ConnectionGeneration,
			binding.Enabled && binding.InteractiveCompatible})
	case "workspace_status":
		actor, err := b.workspace()
		if err != nil {
			return nil, err
		}
		return api.JSON(actor.Status())
	case "mailbox_status":
		actor, err := b.workspace()
		if err != nil {
			return nil, err
		}
		return api.JSON(actor.MailboxStatus())
	case "event_list":
		var params eventParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.events(params)
	case "mailbox_read":
		var params mailboxReadParams
		if err := strictParams(withoutProof(req.Params), &params); err != nil {
			return nil, err
		}
		return b.mailboxRead(authenticated, params)
	default:
		return nil, api.Reject("methodUnknown")
	}
}

// withoutProof is used only after VerifyRequest has authenticated the exact raw envelope.
func withoutProof(raw json.RawMessage) json.RawMessage {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil {
		return json.RawMessage("{}")
	}
	delete(envelope, "proof")
	result, err := json.Marshal(envelope)
	if err != nil {
		return json.RawMessage("{}")
	}
	return result
}

func (b *Backend) bind(params bindParams) (json.RawMessage, error) {
	if b.manager == nil {
		return nil, api.Reject("workspaceIdentityCollision")
	}
	input := workspace.BindInput{
		Identity: workspace.IdentityInput{
			WorkspaceIdentity: params.WorkspaceIdentity,
			ProjectID:         params.ProjectID,
			SourceServerID:    params.SourceServerID,
		},
		WorkspacePath:    params.Workspace.WorkspacePath,
		HostWorkspaceKey: params.Workspace.WorkspaceKey,
	}
	identity, err := workspace.NewCanonicalIdentity(input.Identity)
	if err != nil {
		return nil, err
	}
	key, err := workspace.DeriveWorkspaceKey(identity)
	if err != nil {
		return nil, err
	}
	if key != b.workspaceKey {
		return nil, api.Reject("workspaceScopeRejected")
	}
	binding, err := b.manager.Bind(input)
	if err != nil {
		return nil, err
	}
	return api.JSON(binding)
}

func (b *Backend) claim(ctx context.Context, authenticated auth.AuthenticatedContext, params roleParams) (json.RawMessage, error) {
	if authenticated.SessionID != params.SessionID || authenticated.Role != auth.Role(params.Role) {
		return nil, api.Reject("principalProofRejected")
	}
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	binding := actor.Binding()
	claim := workspace.Claim{
		Role: params.Role, SessionID: params.SessionID, ClaimGeneration: params.ClaimGeneration,
		ConnectionGeneration: binding.ConnectionGeneration,
	}
	if _, err := b.observeSession(ctx, actor, claim, true); err != nil {
		return nil, err
	}
	evidence := workspace.ClaimEvidence{
		WorkspaceKey: b.workspaceKey, Role: params.Role, SessionID: params.SessionID,
		ClaimGeneration: params.ClaimGeneration, ConnectionGeneration: binding.ConnectionGeneration,
		ObservedAt: b.now(),
	}
	if b.verifyActivation == nil {
		return nil, api.Reject("principalPendingVerification")
	}
	if err := b.verifyActivation(ctx, evidence); err != nil {
		return nil, err
	}
	evidence.HookVerified = true
	if _, err := actor.Claim(evidence); err != nil {
		return nil, err
	}
	confirmed, err := actor.ConfirmClaim(evidence)
	if err != nil {
		return nil, err
	}
	currentPrincipal, found := b.auth.Principal(authenticated.PrincipalID)
	if !found || currentPrincipal.Identity() != authenticated.Identity() {
		return nil, api.Reject("principalProofRejected")
	}
	if currentPrincipal.State != auth.PrincipalOwned && currentPrincipal.State != auth.PrincipalReady {
		_, err = b.auth.TransitionPrincipal(authenticated.PrincipalID, authenticated.PrincipalGeneration, auth.PrincipalOwned)
		if err != nil {
			return nil, err
		}
	}
	owned, _ := b.auth.Principal(authenticated.PrincipalID)
	if owned.State != auth.PrincipalOwned && owned.State != auth.PrincipalReady {
		return nil, api.Reject("principalProofRejected")
	}
	return api.JSON(confirmed)
}

func (b *Backend) release(authenticated auth.AuthenticatedContext, params roleParams) (json.RawMessage, error) {
	if authenticated.SessionID != params.SessionID || authenticated.Role != auth.Role(params.Role) {
		return nil, api.Reject("principalProofRejected")
	}
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	if err := actor.Release(workspace.ReleaseRequest{
		WorkspaceKey: b.workspaceKey, Role: params.Role, SessionID: params.SessionID,
		ClaimGeneration: params.ClaimGeneration,
	}); err != nil {
		return nil, err
	}
	b.auth.InvalidatePrincipal(authenticated.PrincipalID)
	b.auth.CloseConnection(authenticated.ConnectionID)
	return api.JSON(map[string]any{"ok": true})
}

func (b *Backend) events(params eventParams) (json.RawMessage, error) {
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	from, to, err := eventTimes(params.From, params.To)
	if err != nil {
		return nil, api.Reject("invalidToolInput")
	}
	events, err := actor.Events(workspace.EventQuery{
		AfterSequence: params.AfterSequence, Code: params.Code, SessionID: params.SessionID,
		From: from, To: to, Limit: params.Limit,
	})
	if err != nil {
		return nil, err
	}
	return api.JSON(map[string]any{"events": events})
}

func (b *Backend) mailboxRead(authenticated auth.AuthenticatedContext, params mailboxReadParams) (json.RawMessage, error) {
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	claim, found := rosterClaim(actor.Roster(), string(authenticated.Role), authenticated.SessionID)
	if !found {
		return nil, api.Reject("mailboxConsumerRejected")
	}
	recipient := workspace.Recipient{
		WorkspaceKey: b.workspaceKey, Role: claim.Role, SessionID: claim.SessionID,
		ClaimGeneration: claim.ClaimGeneration, ConnectionGeneration: claim.ConnectionGeneration,
	}
	if recipient.Role != string(authenticated.Role) || recipient.SessionID != authenticated.SessionID {
		return nil, api.Reject("mailboxConsumerRejected")
	}
	if params.MessageID != "" {
		metadataActor, ok := actor.(interface {
			MessageMetadata(string) (workspace.MessageMetadata, error)
		})
		if !ok {
			return nil, api.Reject("mailboxConsumerRejected")
		}
		metadata, err := metadataActor.MessageMetadata(params.MessageID)
		if err != nil {
			return nil, err
		}
		if metadata.WorkspaceKey != b.workspaceKey || metadata.TargetRole != recipient.Role || metadata.TargetSessionID != recipient.SessionID {
			return nil, api.Reject("mailboxConsumerRejected")
		}
	}
	query := workspace.ReadQuery{AfterSequence: params.AfterSequence, Limit: params.Limit, States: params.States}
	if params.MessageID != "" {
		query.Limit = 200
	}
	messages, err := actor.MailboxRead(recipient, query)
	if err != nil {
		return nil, err
	}
	if params.MessageID != "" {
		filtered := make([]workspace.Message, 0, 1)
		for _, message := range messages {
			if message.MessageID == params.MessageID {
				filtered = append(filtered, message)
			}
		}
		messages = filtered
	}
	return api.JSON(map[string]any{"messages": messages})
}

func rosterClaim(roster workspace.Roster, role, sessionID string) (workspace.Claim, bool) {
	for _, claim := range roster.Claims {
		if claim.Role == role && claim.SessionID == sessionID && (claim.State == "starting" || claim.State == "owned") {
			return claim, true
		}
	}
	return workspace.Claim{}, false
}
