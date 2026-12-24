package runtime

import (
	"context"
	"errors"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

var workspaceCodes = []struct {
	err  error
	code string
}{
	{workspace.ErrWorkspaceUnknown, "workspaceUnknown"},
	{workspace.ErrWorkspaceScopeRejected, "workspaceScopeRejected"},
	{workspace.ErrWorkspaceDisabled, "workspaceDisabled"},
	{workspace.ErrWorkspaceCollision, "workspaceIdentityCollision"},
	{workspace.ErrWorkspaceLimitExceeded, "workspaceLimitExceeded"},
	{workspace.ErrWorkspaceVerification, "workspaceVerificationRequired"},
	{workspace.ErrTargetUnknown, "targetUnknown"},
	{workspace.ErrRoleNotClaimed, "roleNotClaimed"},
	{workspace.ErrRoleClaimConflict, "roleClaimConflict"},
	{workspace.ErrStaleClaim, "staleClaim"},
	{workspace.ErrStaleObservation, "staleObservation"},
	{workspace.ErrStaleGeneration, "staleGeneration"},
	{workspace.ErrMessageConflict, "messageConflict"},
	{workspace.ErrMailboxFull, "mailboxFull"},
	{workspace.ErrPriorityCapacityExhausted, "priorityCapacityExhausted"},
	{workspace.ErrStoreFull, "storeFull"},
	{workspace.ErrRetentionFull, "retentionFull"},
	{workspace.ErrMailboxConsumerRejected, "mailboxConsumerRejected"},
	{workspace.ErrInvalidTransition, "invalidMessageTransition"},
	{workspace.ErrOperatorResolutionRequired, "operatorResolutionRequired"},
	{workspace.ErrEventPersistenceFailed, "healthWriteFailed"},
	{workspace.ErrInvalidInput, "invalidToolInput"},
}

var authCodes = map[auth.Code]string{
	auth.CodePrincipalUnknown:             "principalUnknown",
	auth.CodePrincipalPendingVerification: "principalPendingVerification",
	auth.CodePrincipalProofRequired:       "principalProofRequired",
	auth.CodePrincipalProofRejected:       "principalProofRejected",
	auth.CodePrincipalRevoked:             "principalRevoked",
	auth.CodePrincipalGenerationStale:     "principalGenerationStale",
	auth.CodeConnectionNonceRejected:      "connectionNonceRejected",
	auth.CodeRequestReplayRejected:        "requestReplayRejected",
	auth.CodeWorkspaceScopeRejected:       "workspaceScopeRejected",
	auth.CodeMailboxConsumerRejected:      "mailboxConsumerRejected",
	auth.CodeDelegationRejected:           "delegationRejected",
}

var nativeCodes = map[string]string{
	nativeprotocol.CodeInvalidProtocol:       nativeprotocol.CodeInvalidProtocol,
	nativeprotocol.CodeUnsupportedCap:        nativeprotocol.CodeUnsupportedCap,
	nativeprotocol.CodeRuntimeNotReady:       nativeprotocol.CodeRuntimeNotReady,
	nativeprotocol.CodeStaleBinding:          nativeprotocol.CodeStaleBinding,
	nativeprotocol.CodeRebindUnconfirmed:     nativeprotocol.CodeRebindUnconfirmed,
	nativeprotocol.CodeModelUnavailable:      nativeprotocol.CodeModelUnavailable,
	nativeprotocol.CodeReconcileRequired:     nativeprotocol.CodeReconcileRequired,
	nativeprotocol.CodeEventScopeRejected:    nativeprotocol.CodeEventScopeRejected,
	nativeprotocol.CodeInvalidEvent:          nativeprotocol.CodeInvalidEvent,
	nativeprotocol.CodeInvalidResponse:       nativeprotocol.CodeInvalidResponse,
	nativeprotocol.CodeTimeout:               nativeprotocol.CodeTimeout,
	nativeprotocol.CodeConnectionClosed:      nativeprotocol.CodeConnectionClosed,
	nativeprotocol.CodeWorkspaceRejected:     nativeprotocol.CodeWorkspaceRejected,
	nativeprotocol.CodeInvalidInput:          "invalidToolInput",
	nativeprotocol.CodeCredentialUnavailable: nativeprotocol.CodeCredentialUnavailable,
	"sessionBusy":                            "sessionBusy",
	"busy":                                   "busy",
}

var localCodes = map[string]struct{}{
	"desktopDisconnected": {}, "desktopOutcomeUnknown": {}, "desktopRejected": {}, "desktop-busy": {}, "desktop-rejected": {}, "desktop-forbidden": {}, "desktop-missing": {}, "desktop-unavailable": {}, "desktop-not-granted": {}, "desktop-mismatch": {}, "desktop-unknown": {},
	"invalidToolInput": {}, "methodUnknown": {}, "internalError": {},
	"delegationRejected": {}, "principalProofRejected": {},
	"timeout": {}, "canceled": {}, "responseTooLarge": {},
}

func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return api.Reject("timeout")
	}
	if errors.Is(err, context.Canceled) {
		return api.Reject("canceled")
	}
	var public *api.Error
	if errors.As(err, &public) {
		if _, ok := localCodes[public.Code]; ok {
			return api.RejectDetail(public.Code, public.Detail)
		}
		if mapped, ok := nativeCodes[public.Code]; ok {
			return api.Reject(mapped)
		}
		for _, candidate := range workspaceCodes {
			if candidate.code == public.Code {
				return api.RejectDetail(public.Code, public.Detail)
			}
		}
		return api.Reject("internalError")
	}
	if code := auth.CodeOf(err); code != "" {
		var authenticationError *auth.Error
		detail := ""
		if errors.As(err, &authenticationError) {
			detail = authenticationError.Reason
		}
		if mapped, ok := authCodes[code]; ok {
			return api.RejectDetail(mapped, detail)
		}
		return api.RejectDetail("principalProofRejected", detail)
	}
	var native *nativeprotocol.Error
	if errors.As(err, &native) {
		if mapped, ok := nativeCodes[native.Code]; ok {
			return rejectNative(mapped, native)
		}
		return api.Reject("runtimeNotReady")
	}
	for _, candidate := range workspaceCodes {
		if errors.Is(err, candidate.err) {
			return api.Reject(candidate.code)
		}
	}
	if errors.Is(err, store.ErrStoreFull) {
		return api.Reject("storeFull")
	}
	if errors.Is(err, store.ErrStorageRejected) || errors.Is(err, store.ErrNotFound) {
		return api.Reject("storageRejected")
	}
	return api.Reject("internalError")
}

func rejectNative(code string, err *nativeprotocol.Error) error {
	if err.Error() == err.Code {
		return api.Reject(code)
	}
	return api.RejectDetail(code, err.Error())
}

func errorCode(err error) string {
	if err == nil {
		return "internalError"
	}
	return safeError(err).(*api.Error).Code
}
