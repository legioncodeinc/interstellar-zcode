package runtime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type historyMarkerHost interface {
	Messages(context.Context, string, int) ([]nativeprotocol.VisibleMessage, error)
}

type eventCursorHost interface {
	Events(context.Context, nativeprotocol.EventQuery) ([]nativeprotocol.ProtocolEvent, error)
	EventCursor(string) (nativeprotocol.EventCursor, bool)
}

type lifecycleEventRecorder interface {
	RecordEvent(string, string, uint64, workspace.EventDetails) error
}

type hostObservation struct {
	state         nativeprotocol.LifecycleState
	ready         bool
	wakeAttempted bool
	wakeSucceeded bool
}

func nativeHistoryMarker(ctx context.Context, host Host, sessionID string) (uint64, error) {
	history, ok := host.(eventCursorHost)
	if !ok {
		return 0, api.Reject("unsupportedCapability")
	}
	for batch := 0; batch < 64; batch++ {
		var after *uint64
		if cursor, found := history.EventCursor(sessionID); found {
			after = &cursor.Seq
		}
		events, err := history.Events(ctx, nativeprotocol.EventQuery{SessionID: sessionID, AfterSeq: after, Limit: 200})
		if err != nil {
			return 0, err
		}
		if len(events) == 0 {
			cursor, found := history.EventCursor(sessionID)
			if !found {
				return 0, nil
			}
			return cursor.Seq, nil
		}
	}
	return 0, api.Reject("invalidEvent")
}

func recordModelUseEvidence(actor WorkspaceActor, claim workspace.Claim, observation hostObservation, before, after uint64) error {
	recorder, ok := actor.(lifecycleEventRecorder)
	if !ok {
		return api.Reject("unsupportedCapability")
	}
	for _, evidence := range []struct {
		code   string
		marker uint64
	}{{"lifecycleModelUseBefore", before}, {"lifecycleModelUseAfter", after}} {
		if err := recorder.RecordEvent(evidence.code, claim.SessionID, claim.ConnectionGeneration, workspace.EventDetails{
			NativeGeneration: observation.state.Generation,
			NativeRevision:   observation.state.Revision,
			MessageSequence:  evidence.marker,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (b *Backend) observeSession(ctx context.Context, actor WorkspaceActor, claim workspace.Claim, recover bool) (observation hostObservation, err error) {
	binding := actor.Binding()
	if binding.WorkspaceKey != b.workspaceKey || claim.ConnectionGeneration != binding.ConnectionGeneration {
		return hostObservation{}, api.Reject("staleGeneration")
	}
	host, err := b.hostFor(ctx, binding)
	if err != nil {
		return hostObservation{}, err
	}
	sessions, err := host.ListSessions(ctx, nativeBinding(binding), 10)
	if err != nil {
		return hostObservation{}, err
	}
	found := false
	native := nativeBinding(binding)
	for _, session := range sessions {
		if session.SessionID == claim.SessionID && session.Workspace == native {
			found = true
			break
		}
	}
	if !found {
		return hostObservation{}, api.Reject("targetUnknown")
	}
	state, err := host.LifecycleState(ctx, claim.SessionID)
	if err != nil {
		return hostObservation{}, err
	}
	if state.SessionID != claim.SessionID {
		return hostObservation{}, api.Reject("invalidResponse")
	}
	observation = hostObservation{state: state}
	observation.ready = state.State == "ready" && state.LastError == nil && state.Generation > 0 && state.Revision > 0
	if recover && !observation.ready {
		observation.wakeAttempted = true
		if err := host.EnsureReady(ctx, claim.SessionID); err != nil {
			return observation, err
		}
		state, err = host.LifecycleState(ctx, claim.SessionID)
		if err != nil {
			return observation, err
		}
		observation.state = state
		if state.SessionID != claim.SessionID {
			return observation, api.Reject("invalidResponse")
		}
		if state.State != "ready" || state.LastError != nil || state.Generation == 0 || state.Revision == 0 {
			return observation, api.Reject("runtimeNotReady")
		}
		observation.ready = true
		observation.wakeSucceeded = true
	}
	if !observation.ready {
		return observation, nil
	}
	if _, ok := host.(eventCursorHost); !ok {
		return observation, nil
	}
	// An event read and its follow-up observation consume the same cursor.
	// Serialize these pairs across scheduler and signed keepalive requests.
	b.eventReadMu.Lock()
	defer b.eventReadMu.Unlock()
	before, err := nativeHistoryMarker(ctx, host, claim.SessionID)
	if err != nil {
		return observation, err
	}
	defer func() {
		after, markerErr := nativeHistoryMarker(ctx, host, claim.SessionID)
		if markerErr != nil && err == nil {
			err = markerErr
		}
		if evidenceErr := recordModelUseEvidence(actor, claim, observation, before, after); evidenceErr != nil && err == nil {
			err = evidenceErr
		}
	}()
	return observation, nil
}

func (b *Backend) keepalive(ctx context.Context, authenticated auth.AuthenticatedContext, params keepaliveParams) (resultJSON json.RawMessage, err error) {
	actor, err := b.workspace()
	if err != nil {
		return nil, err
	}
	roster := actor.Roster()
	claims := make([]workspace.Claim, 0, len(roster.Claims))
	if params.AllCrew != nil {
		if authenticated.Role != auth.RoleTARS {
			return nil, api.Reject("delegationRejected")
		}
		claims = append(claims, roster.Claims...)
	} else {
		role := params.TargetRole
		if role == "" {
			role = string(authenticated.Role)
		}
		sessionID := params.TargetSessionID
		if sessionID == "" {
			sessionID = authenticated.SessionID
		}
		if role != string(authenticated.Role) || sessionID != authenticated.SessionID {
			return nil, api.Reject("delegationRejected")
		}
		claim, found := rosterClaim(roster, role, sessionID)
		if !found {
			return nil, api.Reject("roleNotClaimed")
		}
		claims = append(claims, claim)
	}
	health, allReady, err := b.probeClaims(ctx, actor, claims)
	if err != nil {
		return nil, err
	}
	return api.JSON(map[string]any{"ok": allReady, "sessions": health.Sessions})
}

func (b *Backend) Probe(ctx context.Context) {
	if b.isClosed() || ctx.Err() != nil {
		return
	}
	actor, err := b.workspace()
	if err != nil || !actor.Binding().Enabled {
		return
	}
	_, _, _ = b.probeClaims(ctx, actor, actor.Roster().Claims)
}

func (b *Backend) probeClaims(ctx context.Context, actor WorkspaceActor, claims []workspace.Claim) (workspace.Health, bool, error) {
	unambiguous := make([]workspace.Claim, 0, len(claims))
	for _, claim := range claims {
		if claim.State != "ambiguous" {
			unambiguous = append(unambiguous, claim)
		}
	}
	claims = unambiguous
	binding := actor.Binding()
	health := workspace.Health{
		WorkspaceKey: b.workspaceKey, ConnectionGeneration: binding.ConnectionGeneration,
		ObservedAt: b.now().UTC().Format(time.RFC3339Nano), State: "healthy",
		Sessions: make([]workspace.SessionHealth, 0, len(claims)),
	}
	allReady := true
	for _, claim := range claims {
		observation, err := b.observeSession(ctx, actor, claim, true)
		entry := workspace.SessionHealth{
			SessionID: claim.SessionID, Generation: observation.state.Generation,
			Revision: observation.state.Revision, EvidenceCode: "stateObserved",
			WakeAttempted: observation.wakeAttempted, WakeSucceeded: observation.wakeSucceeded,
		}
		if observation.state.State != "" {
			entry.State = observation.state.State
		} else {
			entry.State = "error"
		}
		if err != nil || !observation.ready {
			allReady = false
			code := errorCode(err)
			if err == nil {
				code = nativeprotocol.CodeRuntimeNotReady
			}
			entry.LastErrorCode = &code
			entry.EvidenceCode = "probeRejected"
			if entry.State == "ready" {
				entry.State = "error"
			}
		} else if claim.State == "owned" {
			evidence := workspace.ClaimEvidence{
				WorkspaceKey: b.workspaceKey, Role: claim.Role, SessionID: claim.SessionID,
				ClaimGeneration: claim.ClaimGeneration, ConnectionGeneration: claim.ConnectionGeneration,
				ObservedAt: b.now(), HookVerified: true,
			}
			if _, claimErr := actor.ConfirmClaim(evidence); claimErr != nil {
				allReady = false
				code := errorCode(claimErr)
				entry.LastErrorCode = &code
			}
		} else {
			allReady = false
			code := "principalPendingVerification"
			entry.LastErrorCode = &code
		}
		health.Sessions = append(health.Sessions, entry)
	}
	if len(claims) == 0 {
		health.State = "starting"
	} else if !allReady {
		health.State = "degraded"
	}
	return health, allReady, actor.ObserveHealth(health)
}
