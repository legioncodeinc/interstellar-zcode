package runtime

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func delegationRPCID(req api.Request, parsed auth.RPCID) (auth.RPCID, error) {
	if req.Method != bootstrap.DelegationMethod {
		return parsed, nil
	}
	if parsed.Type != auth.RPCIDString {
		return auth.RPCID{}, api.Reject("delegationRejected")
	}
	var envelope struct {
		DelegationID string `json:"delegationId"`
	}
	if err := json.Unmarshal(req.Params, &envelope); err != nil || envelope.DelegationID == "" || envelope.DelegationID != parsed.Text {
		return auth.RPCID{}, api.Reject("delegationRejected")
	}
	return auth.OperationRPCID(parsed.Text), nil
}

func validateDelegationParams(params json.RawMessage) error {
	_, _, err := bootstrap.ParseDelegationRequest(params)
	return err
}

func (b *Backend) delegate(ctx context.Context, authenticated auth.AuthenticatedContext, request bootstrap.DelegationRequest) (json.RawMessage, error) {
	if authenticated.Role != auth.RoleTARS && authenticated.Role != auth.RoleBRAND || authenticated.WorkspaceKey != b.workspaceKey || request.WorkspaceKey != b.workspaceKey ||
		authenticated.SessionID != request.Parent.SessionID || authenticated.Role != request.Parent.Role || request.Child.Role == auth.RoleTARS {
		return nil, api.Reject("delegationRejected")
	}
	parentPrincipalID, err := auth.PrincipalID(authenticated.Identity())
	if err != nil || parentPrincipalID != request.Parent.PrincipalID {
		return nil, api.Reject("delegationRejected")
	}
	parent, found := b.auth.Principal(parentPrincipalID)
	if !found {
		return nil, api.RejectDetail("delegationRejected", "parent principal is unknown")
	}
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	binding := actor.Binding()
	roster := actor.Roster()
	if request.Parent.Role == auth.RoleBRAND {
		authority, ok := b.manager.(interface{ StateStore() *store.Store })
		if !ok {
			return nil, api.RejectDetail("delegationRejected", "incident authority is unavailable")
		}
		if err := bootstrap.VerifyIncidentDelegation(authority.StateStore(), request, parent, roster); err != nil {
			return nil, api.RejectDetail("delegationRejected", "incident binding is not current")
		}
	}
	parentObserved := false
	for _, claim := range roster.Claims {
		if claim.Role == string(request.Parent.Role) && claim.SessionID == request.Parent.SessionID && claim.State == "owned" && claim.ClaimGeneration == request.Parent.ClaimGeneration {
			parentObserved = true
		}
		if claim.SessionID == request.Child.SessionID || claim.Role == string(request.Child.Role) {
			return nil, api.Reject("delegationRejected")
		}
	}
	if !parentObserved {
		return nil, api.RejectDetail("delegationRejected", "parent roster observation is missing")
	}
	parentClaim := workspace.Claim{Role: string(request.Parent.Role), SessionID: request.Parent.SessionID, ClaimGeneration: request.Parent.ClaimGeneration, ConnectionGeneration: binding.ConnectionGeneration}
	parentObservation, err := b.observeSession(ctx, actor, parentClaim, false)
	// Admission requires a fresh ready parent. Recover only an unloaded
	// owner, never a busy session, and do not submit a model turn.
	if err == nil && !parentObservation.ready && parentObservation.state.State == "unloaded" {
		parentObservation, err = b.observeSession(ctx, actor, parentClaim, true)
	}
	if err != nil {
		return nil, api.RejectDetail("delegationRejected", err.Error())
	}
	if !parentObservation.ready {
		return nil, api.RejectDetail("delegationRejected", "parent native observation is not ready")
	}
	switch parent.State {
	case auth.PrincipalStarting:
		if _, err := b.auth.TransitionPrincipal(parentPrincipalID, parent.PrincipalGeneration, auth.PrincipalOwned); err != nil {
			return nil, api.RejectDetail("delegationRejected", err.Error())
		}
	case auth.PrincipalOwned, auth.PrincipalReady:
	default:
		return nil, api.RejectDetail("delegationRejected", "parent authentication state is not owned")
	}
	if _, err := b.observeSession(ctx, actor, workspace.Claim{
		Role: string(request.Child.Role), SessionID: request.Child.SessionID,
		ClaimGeneration: roster.Generation + 1, ConnectionGeneration: binding.ConnectionGeneration,
	}, false); err != nil {
		return nil, api.RejectDetail("delegationRejected", err.Error())
	}
	// Exact host registration is sufficient for a pending child. Its own authenticated
	// claim performs recovery before ownership is granted.
	identity, publicKey, err := request.ChildIdentity()
	if err != nil {
		return nil, err
	}
	principalID, err := auth.PrincipalID(identity)
	if err != nil {
		return nil, api.Reject("delegationRejected")
	}
	if existing, found := b.auth.Principal(principalID); found {
		if !bytes.Equal(existing.PublicKey, publicKey) || existing.Identity() != identity || existing.State == auth.PrincipalRevoked {
			return nil, api.Reject("delegationRejected")
		}
		if existing.State == auth.PrincipalPendingVerification {
			if _, err := b.auth.ConfirmPrincipal(existing.ID, existing.PrincipalGeneration); err != nil {
				return nil, api.Reject("delegationRejected")
			}
		}
	} else {
		registered, err := b.auth.RegisterPrincipal(auth.Principal{
			WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: identity.Role,
			PrincipalGeneration: identity.PrincipalGeneration, KeyID: identity.KeyID, PublicKey: publicKey,
		})
		if err != nil {
			return nil, api.Reject("delegationRejected")
		}
		if _, err := b.auth.ConfirmPrincipal(registered.ID, registered.PrincipalGeneration); err != nil {
			return nil, api.Reject("delegationRejected")
		}
	}
	return api.JSON(bootstrap.PendingDelegationResult(request))
}
