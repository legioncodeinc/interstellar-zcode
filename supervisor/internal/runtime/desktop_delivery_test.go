package runtime

import (
	"context"
	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
	"testing"
)

func TestDesktopDeliveryRequiresUniqueInputAndLiveGeneration(t *testing.T) {
	fixture := newRuntimeFixture(t)
	b := fixture.backends["a"]
	actor, err := b.workspace()
	if err != nil {
		t.Fatal(err)
	}
	c := workspace.Claim{Role: "COOP", SessionID: "sess_coop", ConnectionGeneration: actor.Binding().ConnectionGeneration}
	before := hostObservation{ready: true, state: nativeprotocol.LifecycleState{SessionID: c.SessionID, State: "ready", Generation: 1, Revision: 1}}
	input, err := nativeprotocol.NewInputID()
	if err != nil {
		t.Fatal(err)
	}
	receipt := nativeprotocol.SendReceipt{Accepted: true, SessionID: c.SessionID, StateRevision: 9, InputID: input}
	host := fixture.hosts["a"]
	msg := nativeprotocol.VisibleMessage{MessageID: "msg_user", Role: "user", Metadata: nativeprotocol.MessageMetadata{InputID: input}}
	host.history[c.SessionID] = []nativeprotocol.VisibleMessage{msg}
	check := func() error { return b.confirmNativeDelivery(context.Background(), actor, before, c, receipt) }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	host.history[c.SessionID] = append(host.history[c.SessionID], msg)
	if api.ErrorCode(check()) != nativeprotocol.CodeReconcileRequired {
		t.Fatal("duplicate input accepted")
	}
	host.history[c.SessionID] = []nativeprotocol.VisibleMessage{msg}
	before.state.Generation++
	if api.ErrorCode(check()) != nativeprotocol.CodeReconcileRequired {
		t.Fatal("stale generation accepted")
	}
	if host.sendCalls != 0 {
		t.Fatal("delivery check resent a message")
	}
}

func TestDisconnectedDesktopCannotSendThroughAnotherHost(t *testing.T) {
	f := newRuntimeFixture(t)
	f.backends["a"].desktop = &ipc.Desktop{}
	reads := f.hosts["a"].messageCalls
	_, err := f.clients["a:tars"].call(f.ctx, "route", map[string]any{"targetRole": "COOP", "kind": "handoff", "text": "Desktop only", "idempotencyKey": "desktop-only-request"})
	if err == nil {
		t.Fatal("reported delivery without Desktop")
	}
	if f.hosts["a"].messageCalls != reads {
		t.Fatal("Desktop admission consumed the health reader cursor")
	}
	if len(f.hosts["a"].sentText()) != 0 {
		t.Fatal("unexpected second transport")
	}
	mail := readMessages(t, f.clients["a:coop"])
	if len(mail) != 1 || mail[0].State != workspace.PendingRetry || mail[0].Receipt != nil {
		t.Fatal("disconnected Desktop did not preserve unsent work")
	}
}
