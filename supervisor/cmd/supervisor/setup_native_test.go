package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
)

type fakeNativeSetupConnection struct {
	calls          []string
	messageLimits  []int
	generation     uint64
	workspace      nativeprotocol.WorkspaceBinding
	packageVersion string
	capabilities   nativeprotocol.Capabilities
	capabilityErr  error
	states         []nativeprotocol.LifecycleState
	ensureErr      error
	sessions       []nativeprotocol.SessionSummary
	messages       []nativeprotocol.VisibleMessage
	messageErr     error
	events         []nativeprotocol.ProtocolEvent
	eventErr       error
	closeCount     int
	sent           []nativeprotocol.SendRequest
	sendResult     func(nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error)
	history        *[]nativeprotocol.VisibleMessage
	transform      func([]nativeprotocol.VisibleMessage) []nativeprotocol.VisibleMessage
}

func (h *fakeNativeSetupConnection) Generation() uint64 { return h.generation }
func (h *fakeNativeSetupConnection) Workspace() nativeprotocol.WorkspaceBinding {
	return h.workspace
}
func (h *fakeNativeSetupConnection) PackageVersion() string { return h.packageVersion }
func (h *fakeNativeSetupConnection) Capabilities(context.Context) (nativeprotocol.Capabilities, error) {
	h.calls = append(h.calls, "capabilities")
	return h.capabilities, h.capabilityErr
}
func (h *fakeNativeSetupConnection) LifecycleState(_ context.Context, sessionID string) (nativeprotocol.LifecycleState, error) {
	h.calls = append(h.calls, "state:"+sessionID)
	if len(h.states) == 0 {
		return nativeprotocol.LifecycleState{}, errors.New("missing lifecycle fixture")
	}
	state := h.states[0]
	h.states = h.states[1:]
	return state, nil
}
func (h *fakeNativeSetupConnection) EnsureReady(_ context.Context, sessionID string) error {
	h.calls = append(h.calls, "ensure:"+sessionID)
	return h.ensureErr
}
func (f *fakeNativeSetupConnection) ListSessions(_ context.Context, binding nativeprotocol.WorkspaceBinding, _ int) ([]nativeprotocol.SessionSummary, error) {
	f.calls = append(f.calls, "list:"+binding.WorkspacePath+":"+binding.WorkspaceKey)
	return f.sessions, nil
}
func (h *fakeNativeSetupConnection) Messages(_ context.Context, sessionID string, limit int) ([]nativeprotocol.VisibleMessage, error) {
	h.calls = append(h.calls, "messages:"+sessionID)
	h.messageLimits = append(h.messageLimits, limit)
	messages := h.messages
	if h.history != nil {
		messages = *h.history
	}
	if h.transform != nil {
		messages = h.transform(messages)
	}
	return messages, h.messageErr
}
func (h *fakeNativeSetupConnection) Send(_ context.Context, request nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error) {
	h.calls = append(h.calls, "send:"+request.SessionID)
	h.sent = append(h.sent, request)
	if h.sendResult != nil {
		return h.sendResult(request)
	}
	return nativeprotocol.SendReceipt{Accepted: true, SessionID: request.SessionID}, nil
}
func (h *fakeNativeSetupConnection) Events(_ context.Context, query nativeprotocol.EventQuery) ([]nativeprotocol.ProtocolEvent, error) {
	h.calls = append(h.calls, "events:"+query.SessionID)
	return h.events, h.eventErr
}
func (h *fakeNativeSetupConnection) Close(context.Context) error {
	h.closeCount++
	return nil
}

func validFakeNativeSetupConnection() *fakeNativeSetupConnection {
	binding := nativeprotocol.WorkspaceBinding{WorkspacePath: "/workspace/target", WorkspaceKey: "host-target"}
	return &fakeNativeSetupConnection{
		generation: 1, workspace: binding, packageVersion: "package-7",
		capabilities: nativeprotocol.Capabilities{Values: map[string]bool{"sessionLifecycleWorkspace": true, "sessionWorkspaceRouting": true}},
		states: []nativeprotocol.LifecycleState{
			{SessionID: "sess_designated", State: "unloaded", Generation: 0, Revision: 1},
			{SessionID: "sess_designated", State: "ready", Generation: 7, Revision: 2},
		},
		sessions: []nativeprotocol.SessionSummary{{SessionID: "sess_designated", Workspace: binding}},
		messages: []nativeprotocol.VisibleMessage{{Role: "user"}, {Role: "assistant"}},
		events:   []nativeprotocol.ProtocolEvent{{SessionID: "sess_designated"}},
	}
}

func nativeSetupOptions() setupOptions {
	return setupOptions{workspace: "/workspace/target", hostWorkspaceKey: "host-target", sessionID: "sess_designated", zcodeCommand: "/approved/zcode", intentionalTurns: 0, zcodeVersion: "operator-claim"}
}

func verifyNativeSetupFake(fake *fakeNativeSetupConnection) setup.Verification {
	adapter := newFakeNativeSetupHost(fake)
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil {
		panic(err)
	}
	return verified
}

func newFakeNativeSetupHost(fake *fakeNativeSetupConnection) *nativeSetupVerificationHost {
	return newNativeSetupVerificationHost(nativeSetupOptions(), func(context.Context, setupOptions) (nativeSetupConnection, error) { return fake, nil })
}

func TestNativeSetupObservesOrderedScopesAndCloses(t *testing.T) {
	fake := validFakeNativeSetupConnection()
	verified := verifyNativeSetupFake(fake)
	expected := []string{"capabilities", "state:sess_designated", "ensure:sess_designated", "state:sess_designated", "list:/workspace/target:host-target", "messages:sess_designated", "events:sess_designated"}
	if !reflect.DeepEqual(fake.calls, expected) {
		t.Fatalf("native calls = %v, want %v", fake.calls, expected)
	}
	if !reflect.DeepEqual(fake.messageLimits, []int{maxNativeSetupHistoryMessages}) {
		t.Fatalf("message limits = %v, want host-supported limit %d", fake.messageLimits, maxNativeSetupHistoryMessages)
	}
	if verified.FailureCode != "" || verified.InteractiveCompatible || verified.Protocol != 1 || verified.ZCodeVersion != "package-7" || verified.Checks[3].State != "pass" || verified.Checks[4].State != "NOT_RUN" || verified.Checks[4].Code != "intentionalTurnsNotRequested" || verified.Checks[5].State != "pass" {
		t.Fatalf("ordered verification = %#v", verified)
	}
	if fake.closeCount != 1 {
		t.Fatalf("close count = %d", fake.closeCount)
	}
	if len(fake.sent) != 0 {
		t.Fatalf("zero-turn setup sent %d prompts", len(fake.sent))
	}
}

func TestNativeSetupFailuresCloseConnectedChild(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*fakeNativeSetupConnection)
		calls   []string
		failure string
	}{
		{name: "package version absent", mutate: func(h *fakeNativeSetupConnection) { h.packageVersion = "" }, failure: "protocolVersionUnsupported"},
		{name: "capability unavailable", mutate: func(h *fakeNativeSetupConnection) { h.capabilities.Values["sessionWorkspaceRouting"] = false }, calls: []string{"capabilities"}, failure: "capabilityUnavailable"},
		{name: "still not ready", mutate: func(h *fakeNativeSetupConnection) { h.states[1].State = "error" }, calls: []string{"state:sess_designated", "ensure:sess_designated", "state:sess_designated"}, failure: "nativeRecoveryRequired"},
		{name: "generation rolled back", mutate: func(h *fakeNativeSetupConnection) { h.states[1].Generation = 0 }, calls: []string{"state:sess_designated", "ensure:sess_designated", "state:sess_designated"}, failure: "nativeRecoveryRequired"},
		{name: "cross workspace session", mutate: func(h *fakeNativeSetupConnection) { h.sessions[0].Workspace.WorkspaceKey = "other-workspace" }, calls: []string{"state:sess_designated", "ensure:sess_designated", "state:sess_designated", "list:/workspace/target:host-target"}, failure: "desktopAttachmentRequired"},
		{name: "wrong designated session", mutate: func(h *fakeNativeSetupConnection) { h.sessions[0].SessionID = "sess_other" }, calls: []string{"state:sess_designated", "ensure:sess_designated", "state:sess_designated", "list:/workspace/target:host-target"}, failure: "desktopAttachmentRequired"},
		{name: "cross session event", mutate: func(h *fakeNativeSetupConnection) { h.events[0].SessionID = "sess_other" }, calls: []string{"state:sess_designated", "ensure:sess_designated", "state:sess_designated", "list:/workspace/target:host-target", "messages:sess_designated", "events:sess_designated"}, failure: "workspaceVerificationRequired"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := validFakeNativeSetupConnection()
			test.mutate(fake)
			verified := verifyNativeSetupFake(fake)
			if verified.FailureCode != test.failure {
				t.Fatalf("failure = %q, want %q", verified.FailureCode, test.failure)
			}
			expectedCalls := test.calls
			if test.calls != nil && test.failure != "protocolVersionUnsupported" && test.failure != "capabilityUnavailable" {
				expectedCalls = append([]string{"capabilities"}, test.calls...)
			}
			if test.calls != nil && !reflect.DeepEqual(fake.calls, expectedCalls) {
				t.Fatalf("calls = %v, want %v", fake.calls, expectedCalls)
			}
			if fake.closeCount != 1 {
				t.Fatalf("close count = %d", fake.closeCount)
			}
		})
	}
}

func TestNativeSetupConnectorFailureClosesReturnedChild(t *testing.T) {
	fake := validFakeNativeSetupConnection()
	adapter := newNativeSetupVerificationHost(nativeSetupOptions(), func(context.Context, setupOptions) (nativeSetupConnection, error) {
		return fake, errors.New("connect failed")
	})
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil || verified.FailureCode != "protocolVersionUnsupported" {
		t.Fatalf("connector failure = %#v, %v", verified, err)
	}
	if fake.closeCount != 1 {
		t.Fatalf("close count = %d", fake.closeCount)
	}
}

func TestNativeSetupHistoryDoesNotPromoteIntentionalTurnClaim(t *testing.T) {
	fake := validFakeNativeSetupConnection()
	options := nativeSetupOptions()
	options.intentionalTurns = 99
	adapter := newNativeSetupVerificationHost(options, func(context.Context, setupOptions) (nativeSetupConnection, error) { return fake, nil })
	interactive, err := adapter.VerifyBidirectionalHistory(context.Background())
	if interactive || !errors.Is(err, errNativeSetupHistory) {
		t.Fatalf("history evidence = %v, %v", interactive, err)
	}
	defer adapter.Close(context.Background())
	expected := []string{"messages:sess_designated", "events:sess_designated"}
	if !reflect.DeepEqual(fake.calls, expected) {
		t.Fatalf("history calls = %v, want %v", fake.calls, expected)
	}
}

func nativeSetupTurnPair() (*fakeNativeSetupConnection, *fakeNativeSetupConnection) {
	transcript := []nativeprotocol.VisibleMessage{}
	primary := validFakeNativeSetupConnection()
	primary.history = &transcript
	primary.states = append(primary.states,
		nativeprotocol.LifecycleState{SessionID: "sess_designated", State: "ready", Generation: 7, Revision: 2},
		nativeprotocol.LifecycleState{SessionID: "sess_designated", State: "ready", Generation: 7, Revision: 2},
	)
	primary.sendResult = func(request nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error) {
		transcript = append(transcript,
			nativeprotocol.VisibleMessage{MessageID: "user-turn-1", Role: "user", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: request.Content}}},
			nativeprotocol.VisibleMessage{MessageID: "assistant-turn-1", Role: "assistant", Completed: true, Metadata: nativeprotocol.MessageMetadata{OperationID: "op-setup"}, Parts: []nativeprotocol.MessagePart{{Text: "synthetic acknowledgement", Type: "text"}}},
		)
		return nativeprotocol.SendReceipt{Accepted: true, SessionID: request.SessionID, StateRevision: 3, NativeOperationID: "op-setup"}, nil
	}
	secondary := validFakeNativeSetupConnection()
	secondary.history = &transcript
	return primary, secondary
}

func TestNativeSetupIntentionalTurnVerifiesBothClients(t *testing.T) {
	primary, secondary := nativeSetupTurnPair()
	connections := 0
	options := nativeSetupOptions()
	options.intentionalTurns = 1
	options.modelProvider = "fixture-provider"
	options.modelID = "fixture-model"
	options.reasoningLevel = "medium"
	adapter := newNativeSetupVerificationHost(options, func(context.Context, setupOptions) (nativeSetupConnection, error) {
		connections++
		if connections == 1 {
			return primary, nil
		}
		return secondary, nil
	})
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil || verified.FailureCode != "" {
		t.Fatalf("intentional-turn verification = %#v, %v", verified, err)
	}
	if len(primary.sent) != 1 || primary.sent[0].ModelSelection.ProviderID != "fixture-provider" || primary.sent[0].ModelSelection.ModelID != "fixture-model" || primary.sent[0].ModelSelection.Options.ReasoningLevel != "medium" {
		t.Fatalf("explicit turn request = %#v", primary.sent)
	}
	if primary.sent[0].ProviderRefreshReason != "Interstellar setup bidirectional verification" || primary.closeCount != 1 || secondary.closeCount != 1 {
		t.Fatalf("turn scope or cleanup: sent=%#v primary closed=%d secondary closed=%d", primary.sent, primary.closeCount, secondary.closeCount)
	}
}

func TestNativeSetupSendFailureIsNotRetried(t *testing.T) {
	primary, _ := nativeSetupTurnPair()
	primary.sendResult = func(nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error) {
		return nativeprotocol.SendReceipt{}, context.DeadlineExceeded
	}
	connections := 0
	options := nativeSetupOptions()
	options.intentionalTurns = 1
	adapter := newNativeSetupVerificationHost(options, func(sessionContext context.Context, _ setupOptions) (nativeSetupConnection, error) {
		connections++
		return primary, nil
	})
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil || verified.FailureCode != "workspaceVerificationRequired" {
		t.Fatalf("send failure = %#v, %v", verified, err)
	}
	if len(primary.sent) != 1 || connections != 1 || primary.closeCount != 1 {
		t.Fatalf("send was retried or leaked: sends=%d connections=%d closes=%d", len(primary.sent), connections, primary.closeCount)
	}
}

func TestNativeSetupRejectsMirroredHistoryMismatch(t *testing.T) {
	primary, secondary := nativeSetupTurnPair()
	secondary.transform = func(messages []nativeprotocol.VisibleMessage) []nativeprotocol.VisibleMessage {
		result := append([]nativeprotocol.VisibleMessage(nil), messages...)
		for index := range result {
			if result[index].Role == "assistant" {
				result[index].MessageID = "different-assistant"
			}
		}
		return result
	}
	connections := 0
	options := nativeSetupOptions()
	options.intentionalTurns = 1
	adapter := newNativeSetupVerificationHost(options, func(context.Context, setupOptions) (nativeSetupConnection, error) {
		connections++
		if connections == 1 {
			return primary, nil
		}
		return secondary, nil
	})
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil || verified.FailureCode != "workspaceVerificationRequired" {
		t.Fatalf("mirrored history mismatch = %#v, err=%v", verified, err)
	}
	if len(primary.sent) != 1 || primary.closeCount != 1 || secondary.closeCount != 1 {
		t.Fatalf("mismatch retry or cleanup: sends=%d primary closed=%d secondary closed=%d", len(primary.sent), primary.closeCount, secondary.closeCount)
	}
}

func TestNativeSetupRejectsMirroredAssistantBodyMismatch(t *testing.T) {
	primary, secondary := nativeSetupTurnPair()
	secondary.transform = func(messages []nativeprotocol.VisibleMessage) []nativeprotocol.VisibleMessage {
		result := append([]nativeprotocol.VisibleMessage(nil), messages...)
		for index := range result {
			if result[index].Role == "assistant" {
				result[index].Parts = append([]nativeprotocol.MessagePart(nil), result[index].Parts...)
				result[index].Parts[0].Text = "different assistant text"
			}
		}
		return result
	}
	connections := 0
	options := nativeSetupOptions()
	options.intentionalTurns = 1
	adapter := newNativeSetupVerificationHost(options, func(context.Context, setupOptions) (nativeSetupConnection, error) {
		connections++
		if connections == 1 {
			return primary, nil
		}
		return secondary, nil
	})
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil || verified.FailureCode != "workspaceVerificationRequired" {
		t.Fatalf("assistant body mismatch = %#v, err=%v", verified, err)
	}
	if len(primary.sent) != 1 || primary.closeCount != 1 || secondary.closeCount != 1 {
		t.Fatalf("body mismatch retried or leaked: sends=%d primary closed=%d secondary closed=%d", len(primary.sent), primary.closeCount, secondary.closeCount)
	}
}

func TestNativeSetupTurnRejectsDuplicateEvidence(t *testing.T) {
	marker := "synthetic verification marker"
	user := nativeprotocol.VisibleMessage{MessageID: "user-1", Role: "user", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: marker}}}
	assistant := nativeprotocol.VisibleMessage{MessageID: "assistant-1", Role: "assistant", Completed: true, Metadata: nativeprotocol.MessageMetadata{OperationID: "op-setup"}, Parts: []nativeprotocol.MessagePart{{Type: "text", Text: "acknowledged"}}}
	for name, messages := range map[string][]nativeprotocol.VisibleMessage{
		"user":      {user, assistant, user},
		"assistant": {user, assistant, assistant},
	} {
		t.Run(name, func(t *testing.T) {
			if _, complete, err := observeNativeSetupTurn(messages, marker, "op-setup"); complete || !errors.Is(err, errNativeSetupHistory) {
				t.Fatalf("duplicate evidence: complete=%t err=%v", complete, err)
			}
		})
	}
}

func TestNativeSetupTurnRequiresCorrelatedAssistant(t *testing.T) {
	marker := "unique synthetic marker"
	user := nativeprotocol.VisibleMessage{MessageID: "user-setup", Role: "user", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: marker}}}
	correlated := nativeprotocol.VisibleMessage{MessageID: "assistant-setup", Role: "assistant", Completed: true, Metadata: nativeprotocol.MessageMetadata{OperationID: "op-setup"}, Parts: []nativeprotocol.MessagePart{{Type: "text", Text: "acknowledged"}}}
	uncorrelated := correlated
	uncorrelated.Metadata.OperationID = ""
	independent := correlated
	independent.Metadata.OperationID = "op-independent"
	for name, assistant := range map[string]nativeprotocol.VisibleMessage{"absent": uncorrelated, "independent": independent} {
		t.Run(name, func(t *testing.T) {
			if _, complete, err := observeNativeSetupTurn([]nativeprotocol.VisibleMessage{user, assistant}, marker, "op-setup"); complete || err != nil {
				t.Fatalf("unrelated assistant completed verification: complete=%t err=%v", complete, err)
			}
		})
	}
	turn, complete, err := observeNativeSetupTurn([]nativeprotocol.VisibleMessage{user, correlated}, marker, "op-setup")
	if err != nil || !complete || turn.user.MessageID != "user-setup" || turn.assistant.MessageID != "assistant-setup" {
		t.Fatalf("correlated assistant rejected: turn=%#v complete=%t err=%v", turn, complete, err)
	}
}

func TestNativeSetupAcceptsInputParentCorrelationWithoutOperationID(t *testing.T) {
	primary, secondary := nativeSetupTurnPair()
	primary.sendResult = func(request nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error) {
		transcript := *primary.history
		transcript = append(transcript,
			nativeprotocol.VisibleMessage{MessageID: "user-input-turn", Role: "user", Metadata: nativeprotocol.MessageMetadata{InputID: request.InputID}, Parts: []nativeprotocol.MessagePart{{Type: "text", Text: request.Content}}},
			nativeprotocol.VisibleMessage{MessageID: "assistant-input-turn", Role: "assistant", Completed: true, ParentMessageID: "user-input-turn", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: "synthetic acknowledgement"}}},
		)
		*primary.history = transcript
		return nativeprotocol.SendReceipt{Accepted: true, SessionID: request.SessionID, StateRevision: 3}, nil
	}
	connections := 0
	options := nativeSetupOptions()
	options.intentionalTurns = 1
	adapter := newNativeSetupVerificationHost(options, func(context.Context, setupOptions) (nativeSetupConnection, error) {
		connections++
		if connections == 1 {
			return primary, nil
		}
		return secondary, nil
	})
	verified, err := setup.Verify(context.Background(), adapter)
	if err != nil || verified.FailureCode != "" {
		t.Fatalf("input parent correlation = %#v, err=%v", verified, err)
	}
	if len(primary.sent) != 1 || connections != 2 || primary.closeCount != 1 || secondary.closeCount != 1 {
		t.Fatalf("input correlation replay or leak: sends=%d connections=%d primary closes=%d secondary closes=%d", len(primary.sent), connections, primary.closeCount, secondary.closeCount)
	}
}

func TestNativeSetupRejectsSecondaryOperationMismatch(t *testing.T) {
	primary, secondary := nativeSetupTurnPair()
	secondary.transform = func(messages []nativeprotocol.VisibleMessage) []nativeprotocol.VisibleMessage {
		result := append([]nativeprotocol.VisibleMessage(nil), messages...)
		for index := range result {
			if result[index].Role == "assistant" {
				result[index].Metadata.OperationID = "op-independent"
			}
		}
		return result
	}
	connections := 0
	options := nativeSetupOptions()
	options.intentionalTurns = 1
	adapter := newNativeSetupVerificationHost(options, func(context.Context, setupOptions) (nativeSetupConnection, error) {
		connections++
		if connections == 1 {
			return primary, nil
		}
		return secondary, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	verified, err := setup.Verify(ctx, adapter)
	if err != nil || verified.FailureCode != "workspaceVerificationRequired" {
		t.Fatalf("secondary operation mismatch = %#v, err=%v", verified, err)
	}
	if len(primary.sent) != 1 || primary.closeCount != 1 || secondary.closeCount != 1 {
		t.Fatalf("operation mismatch retried or leaked: sends=%d primary closed=%d secondary closed=%d", len(primary.sent), primary.closeCount, secondary.closeCount)
	}
}
