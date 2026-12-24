package runtime

import (
	"context"
	"fmt"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestHistoryCursorDoesNotSaturateAtMessagePageCap(t *testing.T) {
	fixture := newRuntimeFixture(t)
	host := fixture.hosts["a"]
	const sessionID = "sess_coop"
	for index := 0; index < 250; index++ {
		host.events[sessionID] = append(host.events[sessionID], nativeprotocol.ProtocolEvent{EventID: fmt.Sprintf("evt_%03d", index), SessionID: sessionID, Seq: uint64(index + 1)})
	}
	before, err := nativeHistoryMarker(fixture.ctx, host, sessionID)
	if err != nil || before != 250 {
		t.Fatalf("initial native cursor = %d, %v", before, err)
	}
	if _, err := host.Send(fixture.ctx, nativeprotocol.SendRequest{SessionID: sessionID, Content: "private", ModelSelection: fixture.model}); err != nil {
		t.Fatal(err)
	}
	after, err := nativeHistoryMarker(fixture.ctx, host, sessionID)
	if err != nil || after != 251 {
		t.Fatalf("advanced native cursor = %d, %v", after, err)
	}
}

func TestObserveSessionDoesNotReadHistoryBeforeReady(t *testing.T) {
	fixture := newRuntimeFixture(t)
	backend := fixture.backends["a"]
	actor, err := backend.workspace()
	if err != nil {
		t.Fatal(err)
	}
	host := fixture.hosts["a"]
	host.setState("sess_coop", "busy", 1, 2)
	_, _, _, before := host.counts()
	observation, err := backend.observeSession(fixture.ctx, actor, workspace.Claim{Role: "COOP", SessionID: "sess_coop", ConnectionGeneration: actor.Binding().ConnectionGeneration}, false)
	if err != nil || observation.ready {
		t.Fatalf("unexpected busy observation: %#v, %v", observation, err)
	}
	_, _, _, after := host.counts()
	if after != before {
		t.Fatalf("history reads before readiness: %d -> %d", before, after)
	}
}

func TestModelUnavailableKeepsOriginalMessageInPendingRetry(t *testing.T) {
	fixture := newRuntimeFixture(t)
	host := fixture.hosts["a"]
	host.model.ModelID = "withdrawn-model"
	result, err := fixture.clients["a:tars"].call(fixture.ctx, "route", map[string]any{"targetRole": "COOP", "kind": "handoff", "text": "private", "idempotencyKey": "retry-original-identity"})
	if api.ErrorCode(err) != nativeprotocol.CodeModelUnavailable {
		t.Fatalf("route error = %v", err)
	}
	messages := readMessages(t, fixture.clients["a:coop"])
	if len(messages) != 1 || messages[0].State != workspace.PendingRetry || messages[0].NextAttemptAt == nil || messages[0].LastErrorCode == nil || *messages[0].LastErrorCode != nativeprotocol.CodeModelUnavailable {
		t.Fatalf("retry state = %#v", messages)
	}
	if len(result) != 0 {
		t.Fatal("failed native resolution returned a receipt")
	}
}

func TestDeliveryProofRequiresExactNativeOperationHistory(t *testing.T) {
	fixture := newRuntimeFixture(t)
	backend := fixture.backends["a"]
	actor, err := backend.workspace()
	if err != nil {
		t.Fatal(err)
	}
	claim := workspace.Claim{Role: "COOP", SessionID: "sess_coop", ConnectionGeneration: actor.Binding().ConnectionGeneration}
	before := hostObservation{ready: true, state: nativeprotocol.LifecycleState{SessionID: claim.SessionID, State: "ready", Generation: 1, Revision: 1}}
	receipt := nativeprotocol.SendReceipt{Accepted: true, SessionID: claim.SessionID, NativeOperationID: "op_not_in_history", StateRevision: 1}
	if err := backend.confirmNativeDelivery(context.Background(), actor, before, claim, receipt); api.ErrorCode(err) != nativeprotocol.CodeReconcileRequired {
		t.Fatalf("unverified native history error = %v", err)
	}
}
