package workspace

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

func TestRemovalAndRebindAcrossRestart(t *testing.T) {
	f := newFixture(t, DefaultLimits())
	before, other := f.a.Binding(), f.b.Binding()
	roster := f.a.Roster()
	receipt := routeFixture(t, f.a, "COOP", "preserve-mail", "retained")
	transitionToDelivered(t, f.a, receipt.Message)
	dir := "projects/" + f.keyA + "/"
	if err := f.state.WriteJSON(dir+"receipts/seed.json", map[string]int{"ok": 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.a.Unmanage(before, roster.Generation+1); !errors.Is(err, ErrStaleGeneration) {
		t.Fatalf("stale confirmation: %v", err)
	}
	if err := f.a.Unmanage(before, roster.Generation); err != nil {
		t.Fatal(err)
	}
	if f.b.Binding() != other {
		t.Fatal("another workspace changed")
	}
	if _, err := f.a.Route(RouteInput{WorkspaceKey: f.keyA}); !errors.Is(err, ErrWorkspaceDisabled) {
		t.Fatalf("routing allowed: %v", err)
	}
	if _, err := f.a.Enable(ActivationEvidence{TrustPassed: true, LifecyclePassed: true, BidirectionalHistoryPassed: true, InteractiveCompatible: true, ConnectionGeneration: 1}); err == nil {
		t.Fatal("ordinary setup bypassed removal")
	}
	archives, err := f.state.List(dir + "management")
	if err != nil || len(archives) != 1 {
		t.Fatal("missing archive", err)
	}
	var archive map[string]json.RawMessage
	if err := f.state.ReadJSON(dir+"management/"+archives[0].Name, &archive); err != nil || string(archive["receipts"]) != "{\"seed.json\":{\"ok\":1}}" {
		t.Fatalf("receipt archive: %v", err)
	}
	state, err := store.Open(filepath.Join(f.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(state, nil, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	a, err := manager.Workspace(f.keyA)
	if err != nil {
		t.Fatal(err)
	}
	off := a.Binding()
	if off.Enabled || off.UnmanagedAt == "" {
		t.Fatal("restart lost explicit removal")
	}
	if err := a.Rebind(before, roster.Generation); err == nil {
		t.Fatal("accepted stale binding")
	}
	if err := a.Rebind(off, roster.Generation); err != nil {
		t.Fatal(err)
	}
	if a.Binding().UnmanagedAt != "" || !a.Binding().Enabled || !reflect.DeepEqual(a.Roster(), roster) || a.MailboxStatus().Delivered != 1 {
		t.Fatal("lost original roster or receipt")
	}
	replay := routeFixture(t, a, "COOP", "preserve-mail", "retained")
	if !replay.Duplicate || replay.Message.MessageID != receipt.Message.MessageID {
		t.Fatal("lost duplicate protection")
	}
}

func TestRemovalRejectsUnresolvedMail(t *testing.T) {
	f := newFixture(t, DefaultLimits())
	b := f.a.Binding()
	r := routeFixture(t, f.a, "COOP", "pending-mail", "pending")
	for _, state := range []MessageState{Pending, ReadyToSend, Sending, ReconcileRequired, PendingRetry, DeadLetter} {
		m := f.a.messages[r.Message.MessageID]
		m.State = state
		f.a.messages[r.Message.MessageID] = m
		if err := f.a.Unmanage(b, f.a.Roster().Generation); !errors.Is(err, ErrMessageConflict) || f.a.Binding() != b {
			t.Fatalf("allowed removal with %s: %v", state, err)
		}
	}
}

func TestUnmanagedProjectFreesCapacity(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxWorkspaces = 2
	f := newFixture(t, limits)
	input := BindInput{Identity: IdentityInput{WorkspaceIdentity: "third"}, WorkspacePath: f.root, HostWorkspaceKey: "third", DisplayName: "third"}
	if _, err := f.manager.Bind(input); !errors.Is(err, ErrWorkspaceLimitExceeded) {
		t.Fatal(err)
	}
	if err := f.a.Unmanage(f.a.Binding(), f.a.Roster().Generation); err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.Bind(input); err != nil {
		t.Fatal(err)
	}
}
