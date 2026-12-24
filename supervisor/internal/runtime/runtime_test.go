package runtime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type fakeHost struct {
	mu sync.Mutex

	binding nativeprotocol.WorkspaceBinding
	states  map[string]nativeprotocol.LifecycleState
	history map[string][]nativeprotocol.VisibleMessage
	events  map[string][]nativeprotocol.ProtocolEvent
	model   nativeprotocol.ModelSelection

	getStateCalls int
	ensureCalls   int
	sendCalls     int
	messageCalls  int
	closeCalls    int
	sends         []nativeprotocol.SendRequest
}

func newFakeHost(binding workspace.Binding, sessionIDs []string, model nativeprotocol.ModelSelection) *fakeHost {
	host := &fakeHost{
		binding: nativeBinding(binding), states: make(map[string]nativeprotocol.LifecycleState), history: make(map[string][]nativeprotocol.VisibleMessage), events: make(map[string][]nativeprotocol.ProtocolEvent), model: model,
	}
	for _, sessionID := range sessionIDs {
		host.states[sessionID] = nativeprotocol.LifecycleState{SessionID: sessionID, Revision: 1, Generation: 1, State: "ready"}
		host.history[sessionID] = []nativeprotocol.VisibleMessage{{MessageID: "msg_native_history", Role: "user", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: "sensitive-native-history"}}}}
	}
	return host
}

func (h *fakeHost) ListSessions(_ context.Context, binding nativeprotocol.WorkspaceBinding, _ int) ([]nativeprotocol.SessionSummary, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if binding != h.binding {
		return nil, &nativeprotocol.Error{Code: nativeprotocol.CodeWorkspaceRejected}
	}
	result := make([]nativeprotocol.SessionSummary, 0, len(h.states))
	for sessionID, state := range h.states {
		result = append(result, nativeprotocol.SessionSummary{SessionID: sessionID, Status: state.State, Workspace: h.binding})
	}
	return result, nil
}

func (h *fakeHost) LifecycleState(_ context.Context, sessionID string) (nativeprotocol.LifecycleState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.getStateCalls++
	state, found := h.states[sessionID]
	if !found {
		return nativeprotocol.LifecycleState{}, &nativeprotocol.Error{Code: nativeprotocol.CodeInvalidInput}
	}
	return state, nil
}

func (h *fakeHost) EnsureReady(_ context.Context, sessionID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ensureCalls++
	state, found := h.states[sessionID]
	if !found {
		return &nativeprotocol.Error{Code: nativeprotocol.CodeInvalidInput}
	}
	state.State = "ready"
	state.LastError = nil
	if state.Generation == 0 {
		state.Generation = 1
	}
	state.Revision++
	h.states[sessionID] = state
	return nil
}

func (h *fakeHost) Send(_ context.Context, request nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sendCalls++
	h.sends = append(h.sends, request)
	if request.ModelSelection != h.model {
		return nativeprotocol.SendReceipt{}, &nativeprotocol.Error{Code: nativeprotocol.CodeModelUnavailable}
	}
	state, found := h.states[request.SessionID]
	if !found || request.Content == "" {
		return nativeprotocol.SendReceipt{}, &nativeprotocol.Error{Code: nativeprotocol.CodeInvalidInput}
	}
	state.Revision++
	h.states[request.SessionID] = state
	operationID := "op_native_test_send"
	h.history[request.SessionID] = append(h.history[request.SessionID], nativeprotocol.VisibleMessage{MessageID: "msg_new_history", Role: "user", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: "private-body"}}, Metadata: nativeprotocol.MessageMetadata{OperationID: operationID}})
	h.events[request.SessionID] = append(h.events[request.SessionID], nativeprotocol.ProtocolEvent{EventID: "evt_model_request", Type: "modelRequest", SessionID: request.SessionID, Seq: uint64(len(h.events[request.SessionID]) + 1)})
	return nativeprotocol.SendReceipt{Accepted: true, SessionID: request.SessionID, StateRevision: state.Revision, NativeOperationID: operationID}, nil
}

// Messages is intentionally outside Host. It detects any accidental history extension in tests.
func (h *fakeHost) Messages(_ context.Context, sessionID string, _ int) ([]nativeprotocol.VisibleMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messageCalls++
	return append([]nativeprotocol.VisibleMessage(nil), h.history[sessionID]...), nil
}

func (h *fakeHost) Events(_ context.Context, query nativeprotocol.EventQuery) ([]nativeprotocol.ProtocolEvent, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messageCalls++
	var after uint64
	if query.AfterSeq != nil {
		after = *query.AfterSeq
	}
	result := []nativeprotocol.ProtocolEvent{}
	for _, event := range h.events[query.SessionID] {
		if event.Seq > after {
			result = append(result, event)
		}
	}
	return result, nil
}

func (h *fakeHost) EventCursor(sessionID string) (nativeprotocol.EventCursor, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	events := h.events[sessionID]
	if len(events) == 0 {
		return nativeprotocol.EventCursor{}, false
	}
	last := events[len(events)-1]
	return nativeprotocol.EventCursor{Seq: last.Seq, EventID: last.EventID}, true
}

func (h *fakeHost) Close(context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeCalls++
	return nil
}

func (h *fakeHost) setState(sessionID, state string, generation, revision uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states[sessionID] = nativeprotocol.LifecycleState{SessionID: sessionID, State: state, Generation: generation, Revision: revision}
}

func (h *fakeHost) counts() (getState, ensure, send, messages int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.getStateCalls, h.ensureCalls, h.sendCalls, h.messageCalls
}

func (h *fakeHost) sentText() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := make([]string, 0, len(h.sends))
	for _, send := range h.sends {
		result = append(result, send.Content)
	}
	return result
}

type handshakeDispatcher struct{ engine *auth.Engine }

func (d handshakeDispatcher) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	switch req.Method {
	case "connection_start":
		var params struct {
			KeyID string `json:"keyId"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return nil, api.Reject("principalProofRejected")
		}
		challenge, err := d.engine.StartConnection(ctx, params.KeyID)
		if err != nil {
			return nil, err
		}
		return api.JSON(challenge)
	case "connection_proof":
		proof, err := d.engine.VerifyConnectionProofJSON(ctx, req.Params)
		if err != nil {
			return nil, err
		}
		return api.JSON(proof)
	default:
		return nil, api.Reject("principalProofRequired")
	}
}

type testClient struct {
	identity     auth.Identity
	privateKey   ed25519.PrivateKey
	signer       *clientauth.Signer
	workspaceKey string
	nextID       int64
	lastRequest  api.Request
}

func (c *testClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	c.nextID++
	return c.signer.Dispatch(ctx, api.Request{WorkspaceKey: c.workspaceKey, Method: method, RPCID: json.RawMessage(fmt.Sprintf("%d", c.nextID)), Params: encoded})
}

type runtimeFixture struct {
	ctx      context.Context
	engine   *auth.Engine
	state    *store.Store
	backends map[string]*Backend
	hosts    map[string]*fakeHost
	clients  map[string]*testClient
	keys     map[string]string
	model    nativeprotocol.ModelSelection
	now      time.Time
}

func newRuntimeFixture(t *testing.T) *runtimeFixture {
	t.Helper()
	ctx := context.Background()
	engine, err := auth.NewEngine(auth.Config{})
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := workspace.NewManager(state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	fixture := &runtimeFixture{
		ctx: ctx, engine: engine, state: state, backends: make(map[string]*Backend), hosts: make(map[string]*fakeHost),
		clients: make(map[string]*testClient), keys: make(map[string]string),
		model: nativeprotocol.ModelSelection{ProviderID: "original-provider", ModelID: "original-model", Options: nativeprotocol.ModelOptions{ReasoningLevel: "high"}},
		now:   time.Now().UTC(),
	}
	manager.SetClock(func() time.Time { return fixture.now })
	for _, name := range []string{"a", "b"} {
		root := t.TempDir()
		workspacePath := filepath.Join(root, "workspace")
		if err := os.Mkdir(workspacePath, 0o700); err != nil {
			t.Fatal(err)
		}
		binding, err := manager.Bind(workspace.BindInput{
			Identity:      workspace.IdentityInput{WorkspaceIdentity: "workspace-" + name},
			WorkspacePath: workspacePath, HostWorkspaceKey: "host-" + name, DisplayName: "Workspace " + strings.ToUpper(name),
		})
		if err != nil {
			t.Fatal(err)
		}
		actor, err := manager.Workspace(binding.WorkspaceKey)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := actor.Enable(workspace.ActivationEvidence{TrustPassed: true, LifecyclePassed: true, BidirectionalHistoryPassed: true, InteractiveCompatible: true, ConnectionGeneration: 1}); err != nil {
			t.Fatal(err)
		}
		host := newFakeHost(binding, []string{"sess_tars", "sess_coop"}, fixture.model)
		backend, err := New(Config{
			WorkspaceKey: binding.WorkspaceKey, Auth: engine, Actor: actor, Manager: manager,
			HostFactory:   func(context.Context, workspace.Binding) (Host, error) { return host, nil },
			OriginalModel: fixture.model,
			Inventory: HostInventoryFunc(func(context.Context) ([]nativeprotocol.ModelSelection, error) {
				return []nativeprotocol.ModelSelection{fixture.model}, nil
			}),
			Now: func() time.Time { return fixture.now },
			VerifyActivation: func(_ context.Context, evidence workspace.ClaimEvidence) error {
				if evidence.WorkspaceKey != binding.WorkspaceKey || evidence.SessionID == "" {
					return api.Reject("principalPendingVerification")
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		fixture.keys[name] = binding.WorkspaceKey
		fixture.backends[name] = backend
		fixture.hosts[name] = host
		for index, role := range []auth.Role{auth.RoleTARS, auth.RoleCOOP} {
			client := fixture.registerClient(t, backend, binding.WorkspaceKey, role, "sess_"+strings.ToLower(string(role)))
			if actor.Binding().WorkspaceKey != backend.workspaceKey || client.identity.WorkspaceKey != backend.workspaceKey || nativeBinding(actor.Binding()) != host.binding {
				t.Fatalf("fixture scope mismatch: actor=%+v backend=%s client=%+v host=%+v", actor.Binding(), backend.workspaceKey, client.identity, host.binding)
			}
			if _, err := backend.observeSession(ctx, actor, workspace.Claim{Role: string(role), SessionID: client.identity.SessionID, ConnectionGeneration: actor.Binding().ConnectionGeneration}, false); err != nil {
				t.Fatalf("direct host observation %s %s: %v", name, role, err)
			}
			if _, err := client.call(ctx, "role_claim", map[string]any{"sessionId": client.identity.SessionID, "role": client.identity.Role, "claimGeneration": index + 1}); err != nil {
				var envelope struct {
					Proof auth.ToolProof `json:"proof"`
				}
				_ = json.Unmarshal(client.lastRequest.Params, &envelope)
				active, found := engine.ActiveConnection(envelope.Proof.ConnectionID)
				t.Fatalf("claim %s %s: %v; active=%+v found=%v backend=%s params=%s", name, role, err, active, found, backend.workspaceKey, client.lastRequest.Params)
			}
			fixture.clients[name+":"+strings.ToLower(string(role))] = client
		}
	}
	t.Cleanup(func() {
		for _, backend := range fixture.backends {
			_ = backend.Close(context.Background())
		}
	})
	return fixture
}

func (f *runtimeFixture) registerClient(t *testing.T, backend *Backend, workspaceKey string, role auth.Role, sessionID string) *testClient {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := auth.PublicKeyID(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	identity := auth.Identity{WorkspaceKey: workspaceKey, SessionID: sessionID, Role: role, PrincipalGeneration: 1, KeyID: keyID}
	principal, err := f.engine.RegisterPrincipal(auth.Principal{
		WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: identity.Role,
		PrincipalGeneration: identity.PrincipalGeneration, KeyID: identity.KeyID, PublicKey: publicKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.engine.ConfirmPrincipal(principal.ID, 1); err != nil {
		t.Fatal(err)
	}
	client := &testClient{identity: identity, privateKey: privateKey, workspaceKey: workspaceKey}
	dispatcher := authenticatedDispatcher{engine: f.engine, backend: backend}
	client.signer = clientauth.NewSigner(coreDispatcherFunc(func(ctx context.Context, req api.Request) (json.RawMessage, error) {
		client.lastRequest = req
		return dispatcher.Dispatch(ctx, req)
	}), identity, privateKey)
	return client
}

func (f *runtimeFixture) crossSigner(backend coreDispatcher, client *testClient) *clientauth.Signer {
	return clientauth.NewSigner(authenticatedDispatcher{engine: f.engine, backend: backend}, client.identity, client.privateKey)
}

type coreDispatcher interface {
	Dispatch(context.Context, api.Request) (json.RawMessage, error)
}

type authenticatedDispatcher struct {
	engine  *auth.Engine
	backend coreDispatcher
}

func (d authenticatedDispatcher) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	if req.Method == "connection_start" || req.Method == "connection_proof" {
		return (handshakeDispatcher{engine: d.engine}).Dispatch(ctx, req)
	}
	return d.backend.Dispatch(ctx, req)
}

type coreDispatcherFunc func(context.Context, api.Request) (json.RawMessage, error)

func (f coreDispatcherFunc) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	return f(ctx, req)
}

func TestTwoWorkspaceRouteMailboxAndSnapshotIsolation(t *testing.T) {
	fixture := newRuntimeFixture(t)
	tars := fixture.clients["a:tars"]
	coopA := fixture.clients["a:coop"]
	coopB := fixture.clients["b:coop"]

	result, err := tars.call(fixture.ctx, "route", map[string]any{"targetRole": "COOP", "kind": "handoff", "text": "secret-A", "idempotencyKey": "route-a-0001"})
	if err != nil {
		t.Fatal(err)
	}
	var receipt workspace.RouteReceipt
	if err := json.Unmarshal(result, &receipt); err != nil || receipt.Message.State != workspace.Delivered {
		t.Fatalf("route receipt = %s, %v", result, err)
	}
	if got := fixture.hosts["a"].sentText(); len(got) != 1 || got[0] != "secret-A" {
		t.Fatalf("workspace A sends = %v", got)
	}
	if got := fixture.hosts["b"].sentText(); len(got) != 0 {
		t.Fatalf("workspace B sends = %v", got)
	}

	mailA := readMessages(t, coopA)
	if len(mailA) != 1 || mailA[0].Text != "secret-A" || mailA[0].TargetSessionID != "sess_coop" {
		t.Fatalf("workspace A mailbox = %+v", mailA)
	}
	if mailB := readMessages(t, coopB); len(mailB) != 0 {
		t.Fatalf("workspace B mailbox = %+v", mailB)
	}

	if _, err := tars.call(fixture.ctx, "mailbox_read", map[string]any{"messageId": receipt.Message.MessageID}); api.ErrorCode(err) != "mailboxConsumerRejected" {
		t.Fatalf("nonrecipient message-ID read error = %v", err)
	}

	cross := &testClient{
		identity: coopB.identity, privateKey: coopB.privateKey, workspaceKey: fixture.keys["a"], nextID: 1000,
		signer: fixture.crossSigner(fixture.backends["a"], coopB),
	}
	if _, err := cross.call(fixture.ctx, "mailbox_read", map[string]any{}); api.ErrorCode(err) != "workspaceScopeRejected" {
		t.Fatalf("cross-workspace read error = %v", err)
	}
	if got := fixture.hosts["a"].sentText(); len(got) != 1 {
		t.Fatalf("cross-workspace request caused sends: %v", got)
	}

	snapshot, err := fixture.backends["a"].Snapshot(fixture.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(snapshot, []byte("secret-A")) || bytes.Contains(snapshot, []byte("sess_")) || bytes.Contains(snapshot, []byte("original-provider")) || bytes.Contains(snapshot, []byte("original-model")) {
		t.Fatalf("unsafe snapshot = %s", snapshot)
	}
	assertSafeSnapshotFields(t, snapshot)
	var decoded struct {
		Roles   map[string]int `json:"roles"`
		Mailbox map[string]int `json:"mailbox"`
	}
	if err := json.Unmarshal(snapshot, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Roles["total"] != 2 || decoded.Mailbox["delivered"] != 1 || decoded.Mailbox["pending"] != 0 {
		t.Fatalf("snapshot counts = %s", snapshot)
	}
}

func readMessages(t *testing.T, client *testClient) []workspace.Message {
	t.Helper()
	result, err := client.call(context.Background(), "mailbox_read", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Messages []workspace.Message `json:"messages"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		t.Fatal(err)
	}
	return response.Messages
}

func assertSafeSnapshotFields(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	var walk func(any)
	walk = func(current any) {
		switch typed := current.(type) {
		case map[string]any:
			for key, child := range typed {
				lower := strings.ToLower(key)
				if lower == "text" || strings.Contains(lower, "provider") || strings.Contains(lower, "model") || strings.Contains(lower, "session") || strings.Contains(lower, "path") {
					t.Fatalf("unsafe snapshot field %q in %s", key, raw)
				}
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	walk(value)
}

func TestRoleListExposesAmbiguousObservationWithoutSelectingClaim(t *testing.T) {
	fixture := newRuntimeFixture(t)
	backend := fixture.backends["a"]
	binding := backend.actor.Binding()
	roster := backend.actor.Roster()
	var duplicate workspace.Claim
	for _, claim := range roster.Claims {
		if claim.Role == "COOP" {
			duplicate = claim
		}
	}
	duplicate.SessionID = "sess_impostor"
	duplicate.ClaimGeneration = roster.Generation + 1
	roster.Generation = duplicate.ClaimGeneration
	roster.Claims = append(roster.Claims, duplicate)
	if err := fixture.state.WriteJSON("projects/"+binding.WorkspaceKey+"/roster.json", roster); err != nil {
		t.Fatal(err)
	}
	manager, err := workspace.NewManager(fixture.state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	actor, err := manager.Workspace(binding.WorkspaceKey)
	if err != nil {
		t.Fatal(err)
	}
	host := fixture.hosts["a"]
	backend, err = New(Config{WorkspaceKey: binding.WorkspaceKey, Auth: fixture.engine, Actor: actor, HostFactory: func(context.Context, workspace.Binding) (Host, error) { return host, nil }, OriginalModel: fixture.model, Now: func() time.Time { return fixture.now }})
	if err != nil {
		t.Fatal(err)
	}
	fixture.backends["a"] = backend
	client := fixture.clients["a:tars"]
	client.signer = clientauth.NewSigner(coreDispatcherFunc(func(ctx context.Context, req api.Request) (json.RawMessage, error) {
		client.lastRequest = req
		return (authenticatedDispatcher{engine: fixture.engine, backend: backend}).Dispatch(ctx, req)
	}), client.identity, client.privateKey)
	result, err := client.call(fixture.ctx, "role_list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var observed workspace.Roster
	if err := json.Unmarshal(result, &observed); err != nil {
		t.Fatal(err)
	}
	ambiguous := 0
	for _, claim := range observed.Claims {
		if claim.Role == "COOP" {
			ambiguous++
			if claim.State != "ambiguous" || claim.EvidenceCode != "roleClaimAmbiguous" {
				t.Fatalf("COOP claim selected authority: %+v", claim)
			}
		}
	}
	if ambiguous != 2 {
		t.Fatalf("ambiguous role_list rows = %s", result)
	}
	beforeGet, beforeEnsure, beforeSend, beforeMessages := host.counts()
	if _, err := client.call(fixture.ctx, "keepalive", map[string]any{"allCrew": true}); err != nil {
		t.Fatal(err)
	}
	afterGet, afterEnsure, afterSend, afterMessages := host.counts()
	if afterGet-beforeGet != 1 || afterEnsure != beforeEnsure || afterSend != beforeSend || afterMessages-beforeMessages != 2 {
		t.Fatalf("ambiguous claims were probed: getState %d -> %d ensure %d -> %d send %d -> %d messages %d -> %d", beforeGet, afterGet, beforeEnsure, afterEnsure, beforeSend, afterSend, beforeMessages, afterMessages)
	}
}

func TestNativeHistoryMarkerTracksExplicitModelUse(t *testing.T) {
	fixture := newRuntimeFixture(t)
	host := fixture.hosts["a"]
	const sessionID = "sess_coop"
	before, err := nativeHistoryMarker(fixture.ctx, host, sessionID)
	if err != nil || before != 0 {
		t.Fatalf("before marker = %d, %v", before, err)
	}
	if _, err := host.Send(fixture.ctx, nativeprotocol.SendRequest{SessionID: sessionID, Content: "explicit-model-turn", ModelSelection: fixture.model}); err != nil {
		t.Fatal(err)
	}
	after, err := nativeHistoryMarker(fixture.ctx, host, sessionID)
	if err != nil || after != 1 {
		t.Fatalf("after marker = %d, %v", after, err)
	}
	_, ensureCalls, sendCalls, _ := host.counts()
	if ensureCalls != 0 || sendCalls != 1 {
		t.Fatalf("native metric test lifecycle/send counts = %d/%d", ensureCalls, sendCalls)
	}
}

func TestLifecycleProbeHasNoSendsAndConfirmsReadyWithModelUseEvidence(t *testing.T) {
	fixture := newRuntimeFixture(t)
	hostA := fixture.hosts["a"]
	hostB := fixture.hosts["b"]
	hostA.setState("sess_coop", "unloaded", 1, 1)
	beforeGetA, beforeEnsureA, beforeSendA, beforeMessagesA := hostA.counts()
	fixture.backends["a"].Probe(fixture.ctx)
	afterGetA, afterEnsureA, afterSendA, afterMessagesA := hostA.counts()
	if afterGetA-beforeGetA != 3 || afterEnsureA-beforeEnsureA != 1 {
		t.Fatalf("workspace A lifecycle calls: getState %d -> %d, ensureReady %d -> %d", beforeGetA, afterGetA, beforeEnsureA, afterEnsureA)
	}
	if afterSendA != beforeSendA || afterSendA != 0 {
		t.Fatalf("workspace A probe generated sends: send %d -> %d", beforeSendA, afterSendA)
	}
	if afterMessagesA-beforeMessagesA != 4 {
		t.Fatalf("workspace A probe history markers: messages %d -> %d", beforeMessagesA, afterMessagesA)
	}

	_, _, beforeSendB, beforeMessagesB := hostB.counts()
	fixture.backends["b"].Probe(fixture.ctx)
	_, ensureB, afterSendB, afterMessagesB := hostB.counts()
	if ensureB != 0 || afterSendB != beforeSendB || afterMessagesB-beforeMessagesB != 4 {
		t.Fatalf("ready workspace B lifecycle evidence: ensure=%d send=%d messages %d -> %d", ensureB, afterSendB, beforeMessagesB, afterMessagesB)
	}

	coop := fixture.clients["a:coop"]
	_, beforeEnsure, _, beforeMessages := hostA.counts()
	if _, err := coop.call(fixture.ctx, "keepalive", map[string]any{"allCrew": true}); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("non-TARS allCrew error = %v", err)
	}
	if _, err := coop.call(fixture.ctx, "keepalive", map[string]any{"targetRole": "TARS"}); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("cross-session keepalive error = %v", err)
	}
	if _, err := fixture.clients["a:tars"].call(fixture.ctx, "keepalive", map[string]any{"allCrew": true}); err != nil {
		t.Fatal(err)
	}
	_, afterEnsure, afterSend, afterMessages := hostA.counts()
	if afterEnsure != beforeEnsure || afterSend != 0 || afterMessages-beforeMessages != 4 {
		t.Fatalf("fresh ready keepalive caused unexpected work: ensure %d -> %d send=%d messages=%d", beforeEnsure, afterEnsure, afterSend, afterMessages)
	}

	events, err := fixture.backends["a"].actor.Events(workspace.EventQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	beforeEvents, afterEvents := 0, 0
	for _, event := range events {
		switch event.Code {
		case "lifecycleModelUseBefore":
			beforeEvents++
		case "lifecycleModelUseAfter":
			afterEvents++
		default:
			continue
		}
		if event.Details.MessageSequence != 0 {
			t.Fatalf("unexpected redacted history marker: %+v", event)
		}
	}
	if beforeEvents == 0 || beforeEvents != afterEvents {
		t.Fatalf("before/after model-use events = %d/%d", beforeEvents, afterEvents)
	}
	encodedEvents, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encodedEvents, []byte("sensitive-native-history")) || bytes.Contains(encodedEvents, []byte("msg_native_history")) {
		t.Fatalf("native history content leaked into events: %s", encodedEvents)
	}

	snapshot, err := fixture.backends["a"].Snapshot(fixture.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Health map[string]int `json:"health"`
	}
	if err := json.Unmarshal(snapshot, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Health["total"] != 2 || decoded.Health["ready"] != 2 {
		t.Fatalf("health counts = %s", snapshot)
	}
}

func TestRouteTargetRequiresEverySuppliedSelector(t *testing.T) {
	fixture := newRuntimeFixture(t)
	backend := fixture.backends["a"]
	roster := backend.actor.Roster()
	binding := backend.actor.Binding()
	for name, params := range map[string]routeParams{
		"session belongs to another role": {TargetRole: "COOP", TargetSessionID: "sess_tars"},
		"role belongs to another session": {TargetRole: "TARS", TargetSessionID: "sess_coop"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := backend.verifiedRouteTarget(roster, binding, params); api.ErrorCode(err) != "targetUnknown" {
				t.Fatalf("mismatched selector error = %v", err)
			}
		})
	}
	claim, err := backend.verifiedRouteTarget(roster, binding, routeParams{TargetRole: "COOP", TargetSessionID: "sess_coop"})
	if err != nil || claim.Role != "COOP" || claim.SessionID != "sess_coop" {
		t.Fatalf("matching selector claim = %+v, %v", claim, err)
	}
}

func TestProofRequiredAndModelResolverNeverSubstitutes(t *testing.T) {
	fixture := newRuntimeFixture(t)
	backend := fixture.backends["a"]
	if _, err := backend.Dispatch(fixture.ctx, api.Request{WorkspaceKey: fixture.keys["a"], Method: "mailbox_read", RPCID: json.RawMessage("1"), Params: json.RawMessage(`{}`)}); api.ErrorCode(err) != "principalProofRequired" {
		t.Fatalf("missing proof error = %v", err)
	}

	available := []nativeprotocol.ModelSelection{fixture.model}
	resolver := NewModelResolver(fixture.model, HostInventoryFunc(func(context.Context) ([]nativeprotocol.ModelSelection, error) {
		return append([]nativeprotocol.ModelSelection(nil), available...), nil
	}))
	if err := resolver.ResolveModel(fixture.ctx, fixture.model); err != nil {
		t.Fatal(err)
	}
	substitute := fixture.model
	substitute.ModelID = "different-model"
	available = append(available, substitute)
	if err := resolver.ResolveModel(fixture.ctx, substitute); api.ErrorCode(err) != "modelUnavailable" {
		t.Fatalf("substitute resolution error = %v", err)
	}
	available = []nativeprotocol.ModelSelection{substitute}
	if err := resolver.ResolveModel(fixture.ctx, fixture.model); api.ErrorCode(err) != "modelUnavailable" {
		t.Fatalf("missing original model error = %v", err)
	}
}

func TestSignedRosterDistinguishesAttachedDesktopFromSavedOwnership(t *testing.T) {
	f := newRuntimeFixture(t)
	backend := f.backends["a"]
	host := f.hosts["a"]
	beforeGet, beforeEnsure, beforeSend, beforeMessages := host.counts()
	for _, desktop := range []*ipc.Desktop{nil, {}} {
		backend.desktop = desktop
		data, err := f.clients["a:tars"].call(f.ctx, "role_list", map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var response struct {
			workspace.Roster
			DesktopConnected     *bool
			ConnectionGeneration uint64
			Interactive          bool
		}
		if err = json.Unmarshal(data, &response); err != nil {
			t.Fatal(err)
		}
		if response.DesktopConnected == nil || *response.DesktopConnected || !response.Interactive || response.ConnectionGeneration != 1 || len(response.Claims) == 0 {
			t.Fatalf("wrong roster state: %+v", response)
		}
		if _, err := backend.Dispatch(f.ctx, api.Request{Method: "role_list", WorkspaceKey: backend.workspaceKey, RPCID: json.RawMessage("1"), Params: json.RawMessage("{}")}); err == nil {
			t.Fatal("unsigned roster probe succeeded")
		}
	}
	if get, ensure, send, messages := host.counts(); get != beforeGet || ensure != beforeEnsure || send != beforeSend || messages != beforeMessages {
		t.Fatal("roster probe contacted host")
	}
}
