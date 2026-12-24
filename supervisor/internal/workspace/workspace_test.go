package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

type fixture struct {
	root    string
	state   *store.Store
	manager *Manager
	counter *MemoryCounter
	now     *time.Time
	a       *Actor
	b       *Actor
	keyA    string
	keyB    string
}

func newFixture(t *testing.T, limits Limits) *fixture {
	t.Helper()
	root := t.TempDir()
	state, err := store.Open(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	counter := NewMemoryCounter()
	manager, err := NewManager(state, counter, limits)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	manager.SetClock(func() time.Time { return now })
	result := &fixture{root: root, state: state, manager: manager, counter: counter, now: &now}
	for index, identity := range []string{"workspace-a", "workspace-b"} {
		workspacePath := filepath.Join(root, identity)
		if err := os.Mkdir(workspacePath, 0o700); err != nil {
			t.Fatal(err)
		}
		binding, bindErr := manager.Bind(BindInput{
			Identity:      IdentityInput{WorkspaceIdentity: identity},
			WorkspacePath: workspacePath, HostWorkspaceKey: "host-" + identity, DisplayName: "same-display-name",
		})
		if bindErr != nil {
			t.Fatal(bindErr)
		}
		actor, actorErr := manager.Workspace(binding.WorkspaceKey)
		if actorErr != nil {
			t.Fatal(actorErr)
		}
		if _, enableErr := actor.Enable(ActivationEvidence{TrustPassed: true, LifecyclePassed: true, BidirectionalHistoryPassed: true, InteractiveCompatible: true, ConnectionGeneration: 1}); enableErr != nil {
			t.Fatal(enableErr)
		}
		fixtureClaim(t, actor, "COOP", "sess_coop", 1)
		fixtureClaim(t, actor, "TARS", "sess_tars", 2)
		if index == 0 {
			result.a, result.keyA = actor, binding.WorkspaceKey
		} else {
			result.b, result.keyB = actor, binding.WorkspaceKey
		}
	}
	return result
}

func fixtureClaim(t *testing.T, actor *Actor, role, sessionID string, generation uint64) Recipient {
	t.Helper()
	claim, err := actor.Claim(ClaimEvidence{WorkspaceKey: actor.binding.WorkspaceKey, Role: role, SessionID: sessionID, ClaimGeneration: generation, ConnectionGeneration: 1, HookVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if claim.State != "starting" {
		t.Fatalf("claim state = %s", claim.State)
	}
	claim, err = actor.ConfirmClaim(ClaimEvidence{WorkspaceKey: actor.binding.WorkspaceKey, Role: role, SessionID: sessionID, ClaimGeneration: generation, ConnectionGeneration: 1, HookVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if claim.State != "owned" {
		t.Fatalf("confirmed state = %s", claim.State)
	}
	return Recipient{WorkspaceKey: actor.binding.WorkspaceKey, Role: role, SessionID: sessionID, ClaimGeneration: generation, ConnectionGeneration: 1}
}

func routeFixture(t *testing.T, actor *Actor, role, key, text string) RouteReceipt {
	t.Helper()
	receipt, err := actor.Route(RouteInput{WorkspaceKey: actor.binding.WorkspaceKey, TargetRole: role, Sender: "TARS", Kind: "handoff", Priority: "normal", Text: text, IdempotencyKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func recipientFor(actor *Actor, role string) Recipient {
	claim, _ := findClaim(actor.roster, role)
	return Recipient{WorkspaceKey: actor.binding.WorkspaceKey, Role: role, SessionID: claim.SessionID, ClaimGeneration: claim.ClaimGeneration, ConnectionGeneration: claim.ConnectionGeneration}
}

func TestIdentityPrecedenceAndPathSeparation(t *testing.T) {
	root := t.TempDir()
	host, err := NewCanonicalIdentity(IdentityInput{WorkspaceIdentity: "host", ProjectID: "project", WorkspacePath: filepath.Join(root, "one"), SourceServerID: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if host.Kind != "zcode-workspace" || host.WorkspaceID != "host" || host.ProjectID != "" {
		t.Fatalf("identity = %+v", host)
	}
	one, err := NewCanonicalIdentity(IdentityInput{WorkspacePath: filepath.Join(root, "one"), SourceServerID: "local"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := NewCanonicalIdentity(IdentityInput{WorkspacePath: filepath.Join(root, "two"), SourceServerID: "local"})
	if err != nil {
		t.Fatal(err)
	}
	keyOne, _ := DeriveWorkspaceKey(one)
	keyTwo, _ := DeriveWorkspaceKey(two)
	if keyOne == keyTwo || !workspaceKeyPattern.MatchString(keyOne) {
		t.Fatalf("keys = %s %s", keyOne, keyTwo)
	}
}

func TestTwoWorkspaceRouteReplayAndReadAuthorization(t *testing.T) {
	fixture := newFixture(t, Limits{})
	first := routeFixture(t, fixture.a, "COOP", "route-key-0001", "alpha-private-body")
	duplicate, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "handoff", Priority: "normal", Text: "alpha-private-body", IdempotencyKey: "route-key-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if !duplicate.Duplicate || duplicate.Message.MessageID != first.Message.MessageID || duplicate.Message.Sequence != first.Message.Sequence {
		t.Fatalf("duplicate = %+v", duplicate)
	}
	_, err = fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "handoff", Priority: "normal", Text: "changed", IdempotencyKey: "route-key-0001"})
	if !errors.Is(err, ErrMessageConflict) {
		t.Fatalf("payload conflict = %v", err)
	}
	_, err = fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "TARS", Sender: "TARS", Kind: "handoff", Priority: "normal", Text: "alpha-private-body", IdempotencyKey: "route-key-0001"})
	if !errors.Is(err, ErrMessageConflict) {
		t.Fatalf("target conflict = %v", err)
	}
	_, err = fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyB, TargetRole: "COOP", Sender: "TARS", Kind: "handoff", Text: "cross-project", IdempotencyKey: "route-key-9999"})
	if !errors.Is(err, ErrWorkspaceScopeRejected) {
		t.Fatalf("cross scope = %v", err)
	}

	correct := recipientFor(fixture.a, "COOP")
	messages, err := fixture.a.MailboxRead(correct, ReadQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Text != "alpha-private-body" {
		t.Fatalf("messages = %+v", messages)
	}
	wrongWorkspace := correct
	wrongWorkspace.WorkspaceKey = fixture.keyB
	if _, err := fixture.a.MailboxRead(wrongWorkspace, ReadQuery{}); !errors.Is(err, ErrMailboxConsumerRejected) {
		t.Fatalf("wrong workspace read = %v", err)
	}
	wrongSession := correct
	wrongSession.SessionID = "sess_tars"
	if _, err := fixture.a.MailboxRead(wrongSession, ReadQuery{}); !errors.Is(err, ErrMailboxConsumerRejected) {
		t.Fatalf("wrong recipient read = %v", err)
	}
	stale := correct
	stale.ClaimGeneration--
	if _, err := fixture.a.MailboxRead(stale, ReadQuery{}); !errors.Is(err, ErrMailboxConsumerRejected) {
		t.Fatalf("stale read = %v", err)
	}
	tars := recipientFor(fixture.a, "TARS")
	otherMail, err := fixture.a.MailboxRead(tars, ReadQuery{})
	if err != nil || len(otherMail) != 0 {
		t.Fatalf("TARS nonrecipient mail = %+v, %v", otherMail, err)
	}
	metadata, err := fixture.a.MailboxMetadata(correct, ReadQuery{})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(metadata)
	if strings.Contains(string(encoded), "alpha-private-body") || strings.Contains(string(encoded), "text") {
		t.Fatalf("metadata leaked body: %s", encoded)
	}
	if len(fixture.a.Roster().Claims) != 2 || len(fixture.b.Roster().Claims) != 2 {
		t.Fatal("workspace rosters crossed")
	}
}

func TestConcurrentWorkspaceIsolation(t *testing.T) {
	fixture := newFixture(t, Limits{})
	const count = 30
	var wait sync.WaitGroup
	errorsChannel := make(chan error, count*2)
	for worker, actor := range []*Actor{fixture.a, fixture.b} {
		wait.Add(1)
		go func(worker int, actor *Actor) {
			defer wait.Done()
			for index := 0; index < count; index++ {
				_, err := actor.Route(RouteInput{WorkspaceKey: actor.binding.WorkspaceKey, TargetSessionID: "sess_coop", Sender: "TARS", Kind: "notice", Text: fmt.Sprintf("workspace-%d-message-%d", worker, index), IdempotencyKey: fmt.Sprintf("concurrent-%d-%04d", worker, index)})
				errorsChannel <- err
			}
		}(worker, actor)
	}
	wait.Wait()
	close(errorsChannel)
	for err := range errorsChannel {
		if err != nil {
			t.Fatal(err)
		}
	}
	for worker, actor := range []*Actor{fixture.a, fixture.b} {
		messages, err := actor.MailboxRead(recipientFor(actor, "COOP"), ReadQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != count {
			t.Fatalf("workspace %d count = %d", worker, len(messages))
		}
		for _, message := range messages {
			if !strings.HasPrefix(message.Text, fmt.Sprintf("workspace-%d-message-", worker)) {
				t.Fatalf("cross workspace body = %s", message.Text)
			}
		}
	}
}

func TestRestartRetainsSequenceClaimsAndTombstones(t *testing.T) {
	fixture := newFixture(t, Limits{})
	first := routeFixture(t, fixture.a, "COOP", "restart-key-0001", "before restart")
	manager, err := NewManager(fixture.state, NewMemoryCounter(), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	manager.SetClock(func() time.Time { return *fixture.now })
	restarted, err := manager.Workspace(fixture.keyA)
	if err != nil {
		t.Fatal(err)
	}
	second := routeFixture(t, restarted, "COOP", "restart-key-0002", "after restart")
	if second.Message.Sequence != first.Message.Sequence+1 {
		t.Fatalf("restart sequences = %d, %d", first.Message.Sequence, second.Message.Sequence)
	}
	if len(restarted.Roster().Claims) != 2 {
		t.Fatal("claims lost on restart")
	}
	if _, err := restarted.Claim(ClaimEvidence{WorkspaceKey: fixture.keyA, Role: "MURPH", SessionID: "sess_murph", ClaimGeneration: 2, ConnectionGeneration: 1}); !errors.Is(err, ErrStaleClaim) {
		t.Fatalf("stale restart claim = %v", err)
	}
	release := ReleaseRequest{WorkspaceKey: fixture.keyA, Role: "COOP", SessionID: "sess_coop", ClaimGeneration: 1}
	if err := restarted.Release(release); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Release(release); err != nil {
		t.Fatalf("idempotent release = %v", err)
	}
	manager2, _ := NewManager(fixture.state, NewMemoryCounter(), Limits{})
	afterRelease, err := manager2.Workspace(fixture.keyA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := afterRelease.ConfirmClaim(ClaimEvidence{WorkspaceKey: fixture.keyA, Role: "COOP", SessionID: "sess_coop", ClaimGeneration: 1, ConnectionGeneration: 1, HookVerified: true}); !errors.Is(err, ErrStaleObservation) {
		t.Fatalf("tombstone resurrection = %v", err)
	}
	newClaim, err := afterRelease.Claim(ClaimEvidence{WorkspaceKey: fixture.keyA, Role: "COOP", SessionID: "sess_new_coop", ClaimGeneration: 3, ConnectionGeneration: 1, HookVerified: true})
	if err != nil || newClaim.State != "starting" {
		t.Fatalf("new handoff claim = %+v, %v", newClaim, err)
	}
}

func TestIndependentRoutineAndPriorityCounts(t *testing.T) {
	fixture := newFixture(t, Limits{MaxPendingPerWorkspace: 1, MaxPriorityPendingPerWorkspace: 1})
	routeFixture(t, fixture.a, "COOP", "normal-a-00001", "a1")
	if _, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "notice", Text: "a2", IdempotencyKey: "normal-a-00002"}); !errors.Is(err, ErrMailboxFull) {
		t.Fatalf("routine cap = %v", err)
	}
	routeFixture(t, fixture.b, "COOP", "normal-b-00001", "b1")
	urgent, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "correction", IdempotencyKey: "urgent-a-000001"})
	if err != nil || urgent.Message.Priority != "urgent" {
		t.Fatalf("urgent admission = %+v, %v", urgent, err)
	}
	if _, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "interruption", Text: "second priority", IdempotencyKey: "urgent-a-000002"}); !errors.Is(err, ErrPriorityCapacityExhausted) {
		t.Fatalf("priority cap = %v", err)
	}
	if _, err := fixture.b.Route(RouteInput{WorkspaceKey: fixture.keyB, TargetRole: "COOP", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "b correction", IdempotencyKey: "urgent-b-000001"}); err != nil {
		t.Fatalf("workspace B priority blocked: %v", err)
	}
}

func TestGlobalFullRoutineStillAdmitsPriority(t *testing.T) {
	fixture := newFixture(t, Limits{})
	routeFixture(t, fixture.a, "COOP", "global-normal-001", "routine")
	totalRoutine := fixture.a.MailboxStatus().RoutineBytes + fixture.b.MailboxStatus().RoutineBytes
	limits := GlobalLimits{MaxBytesAllWorkspaces: totalRoutine, ReservedPriorityBytesAllWorkspaces: 1 << 20}
	for _, actor := range []*Actor{fixture.a, fixture.b} {
		actor.mu.Lock()
		actor.limits.Global = limits
		actor.limits.MaxBytesPerWorkspace = 1 << 20
		actor.mu.Unlock()
	}
	if _, err := fixture.b.Route(RouteInput{WorkspaceKey: fixture.keyB, TargetRole: "COOP", Sender: "TARS", Kind: "notice", Text: "global full", IdempotencyKey: "global-normal-002"}); !errors.Is(err, ErrStoreFull) {
		t.Fatalf("global routine cap = %v", err)
	}
	if _, err := fixture.b.Route(RouteInput{WorkspaceKey: fixture.keyB, TargetRole: "COOP", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "priority survives", IdempotencyKey: "global-urgent-001"}); err != nil {
		t.Fatalf("priority rejected with full routine store: %v", err)
	}
	totalPriority := fixture.a.MailboxStatus().PriorityBytes + fixture.b.MailboxStatus().PriorityBytes
	limits.ReservedPriorityBytesAllWorkspaces = totalPriority
	for _, actor := range []*Actor{fixture.a, fixture.b} {
		actor.limits.Global = limits
	}
	if _, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", IdempotencyKey: "global-urgent-002", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "no reserve"}); !errors.Is(err, ErrPriorityCapacityExhausted) {
		t.Fatalf("global priority cap = %v", err)
	}
}

func TestDeliveredRetentionRequiresExactExportReceipt(t *testing.T) {
	fixture := newFixture(t, Limits{MaxDeliveredRetainedPerWorkspace: 1})
	first := routeFixture(t, fixture.a, "COOP", "delivered-key-001", "first")
	second := routeFixture(t, fixture.a, "COOP", "delivered-key-002", "second")
	deliveredFirst := transitionToDelivered(t, fixture.a, first.Message)
	for _, metadata := range []MessageMetadata{second.Message} {
		message := transition(t, fixture.a, metadata, Pending, ReadyToSend)
		message = transition(t, fixture.a, metadataFromMessage(message), ReadyToSend, Sending)
		recipient := recipientFor(fixture.a, "COOP")
		_, err := fixture.a.Transition(TransitionRequest{MessageID: message.MessageID, From: Sending, To: Delivered, ExpectedSequence: message.Sequence, Recipient: recipient, Receipt: &DeliveryReceipt{Confirmed: true, Reconciled: true, AcknowledgedAt: fixture.now.Format(time.RFC3339Nano)}})
		if !errors.Is(err, ErrRetentionFull) {
			t.Fatalf("delivered retention = %v", err)
		}
	}
	data, _ := json.Marshal(deliveredFirst)
	digest := sha256.Sum256(data)
	if err := fixture.a.ExportAndClear(ExportReceipt{MessageID: deliveredFirst.MessageID, ArchiveApproved: true, SourceSHA256: hex.EncodeToString(digest[:])[:63]}); !errors.Is(err, ErrMessageConflict) {
		t.Fatalf("bad source hash = %v", err)
	}
	if err := fixture.a.ExportAndClear(ExportReceipt{MessageID: deliveredFirst.MessageID, ArchiveApproved: true, SourceSHA256: hex.EncodeToString(digest[:])}); err != nil {
		t.Fatal(err)
	}
	retryReceipt := &DeliveryReceipt{Confirmed: true, Reconciled: true, AcknowledgedAt: fixture.now.Format(time.RFC3339Nano)}
	if _, err := fixture.a.Transition(TransitionRequest{MessageID: second.Message.MessageID, From: Sending, To: Delivered, ExpectedSequence: second.Message.Sequence, Recipient: recipientFor(fixture.a, "COOP"), Receipt: retryReceipt}); err != nil {
		t.Fatalf("delivery after export: %v", err)
	}
	if got := fixture.a.MailboxStatus().Delivered; got != 1 {
		t.Fatalf("delivered retained = %d", got)
	}
}

func TestNormallyDeliveredRetentionDoesNotRequireReconciliation(t *testing.T) {
	fixture := newFixture(t, Limits{})
	routed := routeFixture(t, fixture.a, "COOP", "delivered-unreconciled", "normally delivered")
	ready := transition(t, fixture.a, routed.Message, Pending, ReadyToSend)
	sending := transition(t, fixture.a, Metadata(ready), ReadyToSend, Sending)
	delivered, err := fixture.a.Transition(TransitionRequest{
		MessageID: sending.MessageID, From: Sending, To: Delivered, ExpectedSequence: sending.Sequence,
		Recipient: recipientFor(fixture.a, "COOP"),
		Receipt:   &DeliveryReceipt{Confirmed: true, AcknowledgedAt: fixture.now.Format(time.RFC3339Nano)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Receipt == nil || delivered.Receipt.Reconciled {
		t.Fatalf("normal delivery unexpectedly reconciled: %+v", delivered.Receipt)
	}
	data, _ := json.Marshal(delivered)
	digest := sha256.Sum256(data)
	if err := fixture.a.ExportAndClear(ExportReceipt{MessageID: delivered.MessageID, ArchiveApproved: true, SourceSHA256: hex.EncodeToString(digest[:])}); err != nil {
		t.Fatalf("normal delivered export and clear: %v", err)
	}
}

func transitionToDelivered(t *testing.T, actor *Actor, metadata MessageMetadata) Message {
	t.Helper()
	ready := transition(t, actor, metadata, Pending, ReadyToSend)
	transition(t, actor, metadataFromMessage(ready), ReadyToSend, Sending)
	recipient := recipientFor(actor, metadata.TargetRole)
	message, err := actor.Transition(TransitionRequest{MessageID: metadata.MessageID, From: Sending, To: Delivered, ExpectedSequence: metadata.Sequence, Recipient: recipient, Receipt: &DeliveryReceipt{Confirmed: true, Reconciled: true, AcknowledgedAt: actor.now().UTC().Format(time.RFC3339Nano)}})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func transition(t *testing.T, actor *Actor, metadata MessageMetadata, from, to MessageState) Message {
	t.Helper()
	message, err := actor.Transition(TransitionRequest{MessageID: metadata.MessageID, From: from, To: to, ExpectedSequence: metadata.Sequence, Recipient: recipientFor(actor, metadata.TargetRole)})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func metadataFromMessage(message Message) MessageMetadata { return Metadata(message) }

func TestDeadLetterRetentionAndReconcileRequired(t *testing.T) {
	fixture := newFixture(t, Limits{MaxDeadLetterRetainedPerWorkspace: 1})
	first := routeFixture(t, fixture.a, "COOP", "dead-letter-00001", "dead")
	second := routeFixture(t, fixture.a, "COOP", "dead-letter-00002", "reconcile")
	cause := "targetUnknown"
	dead, err := fixture.a.Transition(TransitionRequest{MessageID: first.Message.MessageID, From: Pending, To: DeadLetter, ExpectedSequence: first.Message.Sequence, Recipient: recipientFor(fixture.a, "COOP"), LastErrorCode: &cause})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.a.Transition(TransitionRequest{MessageID: second.Message.MessageID, From: Pending, To: DeadLetter, ExpectedSequence: second.Message.Sequence, Recipient: recipientFor(fixture.a, "COOP"), LastErrorCode: &cause}); !errors.Is(err, ErrRetentionFull) {
		t.Fatalf("dead retention = %v", err)
	}
	ready := transition(t, fixture.a, second.Message, Pending, ReadyToSend)
	sending := transition(t, fixture.a, Metadata(ready), ReadyToSend, Sending)
	reconcile, err := fixture.a.Transition(TransitionRequest{MessageID: sending.MessageID, From: Sending, To: ReconcileRequired, ExpectedSequence: sending.Sequence, Recipient: recipientFor(fixture.a, "COOP")})
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := NewManager(fixture.state, NewMemoryCounter(), Limits{MaxDeadLetterRetainedPerWorkspace: 1})
	manager.SetClock(func() time.Time { return *fixture.now })
	restarted, err := manager.Workspace(fixture.keyA)
	if err != nil {
		t.Fatal(err)
	}
	retryAt := fixture.now.Add(time.Minute)
	timeoutCode := "timeout"
	if _, err := restarted.Transition(TransitionRequest{MessageID: reconcile.MessageID, From: ReconcileRequired, To: PendingRetry, ExpectedSequence: reconcile.Sequence, Recipient: recipientFor(restarted, "COOP"), NextAttemptAt: &retryAt, LastErrorCode: &timeoutCode}); !errors.Is(err, ErrOperatorResolutionRequired) {
		t.Fatalf("automatic ambiguous retry = %v", err)
	}
	retried, err := restarted.Transition(TransitionRequest{MessageID: reconcile.MessageID, From: ReconcileRequired, To: PendingRetry, ExpectedSequence: reconcile.Sequence, Recipient: recipientFor(restarted, "COOP"), OperatorApproved: true, NextAttemptAt: &retryAt, LastErrorCode: &timeoutCode})
	if err != nil {
		t.Fatal(err)
	}
	if retried.MessageID != second.Message.MessageID || retried.Sequence != second.Message.Sequence {
		t.Fatalf("retry duplicated identity: %+v", retried)
	}
	data, _ := json.Marshal(dead)
	digest := sha256.Sum256(data)
	if err := restarted.ExportAndClear(ExportReceipt{MessageID: dead.MessageID, ArchiveApproved: true, Inspected: true, SourceSHA256: hex.EncodeToString(digest[:])}); err != nil {
		t.Fatal(err)
	}
}

func TestSymlinkHealthAndMailboxWritesStop(t *testing.T) {
	fixture := newFixture(t, Limits{})
	external := filepath.Join(fixture.root, "external-health.json")
	original := []byte("do-not-change")
	if err := os.WriteFile(external, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(fixture.state.Root(), healthPath(fixture.keyA))); err != nil {
		t.Fatal(err)
	}
	err := fixture.a.ObserveHealth(Health{State: "ready", ConnectionGeneration: 1, Sessions: []SessionHealth{}})
	if !errors.Is(err, store.ErrStorageRejected) {
		t.Fatalf("health symlink = %v", err)
	}
	after, _ := os.ReadFile(external)
	if string(after) != string(original) {
		t.Fatal("health symlink target changed")
	}
	if _, routeErr := fixture.b.Route(RouteInput{WorkspaceKey: fixture.keyB, TargetRole: "COOP", Sender: "TARS", Kind: "notice", Text: "healthy workspace", IdempotencyKey: "healthy-after-failure"}); routeErr != nil {
		t.Fatalf("workspace A failure blocked B: %v", routeErr)
	}

	receipt := routeFixture(t, fixture.a, "COOP", "symlink-mail-0001", "preserve pending")
	relative := fixture.a.messagePath[receipt.Message.MessageID]
	absolute := filepath.Join(fixture.state.Root(), relative)
	if err := os.Remove(absolute); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, absolute); err != nil {
		t.Fatal(err)
	}
	chargeBefore := fixture.counter.Snapshot()[fixture.keyA]
	_, err = fixture.a.Transition(TransitionRequest{MessageID: receipt.Message.MessageID, From: Pending, To: ReadyToSend, ExpectedSequence: receipt.Message.Sequence, Recipient: recipientFor(fixture.a, "COOP")})
	if !errors.Is(err, store.ErrStorageRejected) {
		t.Fatalf("mailbox symlink = %v", err)
	}
	if chargeAfter := fixture.counter.Snapshot()[fixture.keyA]; chargeAfter != chargeBefore {
		t.Fatalf("failed write changed global charge: before=%+v after=%+v", chargeBefore, chargeAfter)
	}
	after, _ = os.ReadFile(external)
	if string(after) != string(original) {
		t.Fatal("mailbox symlink target changed")
	}
}

func TestMalformedStateSurvivesRejectedRestart(t *testing.T) {
	fixture := newFixture(t, Limits{})
	path := filepath.Join(fixture.state.Root(), rosterPath(fixture.keyA))
	malformed := []byte(`{"schemaVersion":1,"workspaceKey":"` + fixture.keyA + `","generation":2,"claims":[],"releaseTombstones":[],"extra":true}`)
	if err := os.WriteFile(path, malformed, 0o600); err != nil {
		t.Fatal(err)
	}
	manager, _ := NewManager(fixture.state, NewMemoryCounter(), Limits{})
	if _, err := manager.Workspace(fixture.keyA); !errors.Is(err, store.ErrStorageRejected) {
		t.Fatalf("malformed roster = %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(malformed) {
		t.Fatal("corrupt roster replaced")
	}
}

func TestBoundedHealthAndEventsAcrossRestart(t *testing.T) {
	fixture := newFixture(t, Limits{})
	if err := fixture.a.ObserveHealth(Health{State: "ready", ConnectionGeneration: 1, Sessions: []SessionHealth{{SessionID: "sess_coop", State: "ready", EvidenceCode: "probeReady"}}}); err != nil {
		t.Fatal(err)
	}
	tooMany := make([]SessionHealth, fixture.a.limits.MaxSessionsPerHealthSnapshot+1)
	for index := range tooMany {
		tooMany[index] = SessionHealth{SessionID: fmt.Sprintf("sess_%03d", index), State: "ready", EvidenceCode: "probeReady"}
	}
	if err := fixture.a.ObserveHealth(Health{State: "ready", ConnectionGeneration: 1, Sessions: tooMany}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("health bound = %v", err)
	}
	if err := fixture.a.RecordEvent("customEvent", "sess_coop", 1, EventDetails{NativeGeneration: 2, NativeRevision: 3}); err != nil {
		t.Fatal(err)
	}
	fixture.a.mu.Lock()
	fixture.a.limits.MaxEventFileBytes = 384
	entries, _ := fixture.a.store.List(eventsRoot(fixture.keyA))
	var existingBytes int64
	for _, entry := range entries {
		existingBytes += entry.Size
	}
	fixture.a.limits.MaxEventBytesPerWorkspace = existingBytes + 768
	fixture.a.mu.Unlock()
	var fullErr error
	for index := 0; index < 8; index++ {
		if err := fixture.a.RecordEvent("boundedEvent", "sess_coop", 1, EventDetails{MessageSequence: uint64(index + 1)}); err != nil {
			fullErr = err
			break
		}
	}
	if !errors.Is(fullErr, store.ErrStoreFull) {
		t.Fatalf("event byte bound = %v", fullErr)
	}
	manager, _ := NewManager(fixture.state, NewMemoryCounter(), Limits{})
	manager.SetClock(func() time.Time { return *fixture.now })
	restarted, err := manager.Workspace(fixture.keyA)
	if err != nil {
		t.Fatal(err)
	}
	events, err := restarted.Events(EventQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 3 {
		t.Fatalf("events = %d", len(events))
	}
	for index := 1; index < len(events); index++ {
		if events[index].Sequence <= events[index-1].Sequence {
			t.Fatal("event sequence not increasing")
		}
	}
	if restarted.Health().State != "ready" {
		t.Fatalf("health after restart = %+v", restarted.Health())
	}
}
