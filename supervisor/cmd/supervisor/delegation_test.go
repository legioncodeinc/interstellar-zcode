package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	supervisorRuntime "github.com/legioncodeinc/interstellar-supervisor/internal/runtime"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type commandTestHost struct {
	binding  nativeprotocol.WorkspaceBinding
	sessions map[string]nativeprotocol.LifecycleState
	events   map[string][]nativeprotocol.ProtocolEvent
}

func (h *commandTestHost) ListSessions(_ context.Context, binding nativeprotocol.WorkspaceBinding, _ int) ([]nativeprotocol.SessionSummary, error) {
	if binding != h.binding {
		return nil, &nativeprotocol.Error{Code: nativeprotocol.CodeWorkspaceRejected}
	}
	rows := make([]nativeprotocol.SessionSummary, 0, len(h.sessions))
	for sessionID, state := range h.sessions {
		rows = append(rows, nativeprotocol.SessionSummary{SessionID: sessionID, Status: state.State, Workspace: h.binding})
	}
	return rows, nil
}

func (h *commandTestHost) LifecycleState(_ context.Context, sessionID string) (nativeprotocol.LifecycleState, error) {
	state, found := h.sessions[sessionID]
	if !found {
		return nativeprotocol.LifecycleState{}, &nativeprotocol.Error{Code: nativeprotocol.CodeInvalidInput}
	}
	return state, nil
}

func (h *commandTestHost) EnsureReady(_ context.Context, sessionID string) error {
	state, found := h.sessions[sessionID]
	if !found {
		return &nativeprotocol.Error{Code: nativeprotocol.CodeInvalidInput}
	}
	state.State = "ready"
	state.Generation = 1
	state.Revision++
	h.sessions[sessionID] = state
	return nil
}

func (h *commandTestHost) Messages(context.Context, string, int) ([]nativeprotocol.VisibleMessage, error) {
	return nil, nil
}

func (h *commandTestHost) Events(_ context.Context, query nativeprotocol.EventQuery) ([]nativeprotocol.ProtocolEvent, error) {
	var after uint64
	if query.AfterSeq != nil {
		after = *query.AfterSeq
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 200
	}
	result := []nativeprotocol.ProtocolEvent{}
	for _, event := range h.events[query.SessionID] {
		if event.Seq > after {
			result = append(result, event)
			if len(result) == limit {
				break
			}
		}
	}
	return result, nil
}

func (h *commandTestHost) EventCursor(sessionID string) (nativeprotocol.EventCursor, bool) {
	events := h.events[sessionID]
	if len(events) == 0 {
		return nativeprotocol.EventCursor{}, false
	}
	last := events[len(events)-1]
	return nativeprotocol.EventCursor{Seq: last.Seq, EventID: last.EventID}, true
}

func (h *commandTestHost) Send(context.Context, nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error) {
	return nativeprotocol.SendReceipt{}, &nativeprotocol.Error{Code: nativeprotocol.CodeInvalidInput}
}

func (h *commandTestHost) Close(context.Context) error { return nil }

type commandTestCore struct {
	engine   *auth.Engine
	backends map[string]*supervisorRuntime.Backend
}

func (c *commandTestCore) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	switch req.Method {
	case "connection_start":
		var input struct {
			KeyID string `json:"keyId"`
		}
		if err := json.Unmarshal(req.Params, &input); err != nil {
			return nil, api.Reject("principalProofRejected")
		}
		challenge, err := c.engine.StartConnection(ctx, input.KeyID)
		if err != nil {
			return nil, err
		}
		return api.JSON(challenge)
	case "connection_proof":
		result, err := c.engine.VerifyConnectionProofJSON(ctx, req.Params)
		if err != nil {
			return nil, err
		}
		return api.JSON(result)
	default:
		backend := c.backends[req.WorkspaceKey]
		if backend == nil {
			return nil, api.Reject("workspaceUnknown")
		}
		return backend.Dispatch(ctx, req)
	}
}

type commandDelegationFixture struct {
	state          *store.Store
	manager        *workspace.Manager
	engine         *auth.Engine
	core           *commandTestCore
	backends       map[string]*supervisorRuntime.Backend
	hosts          map[string]*commandTestHost
	bindings       map[string]workspace.Binding
	parents        map[string]clientauth.IdentityFile
	parentKeys     map[string]ed25519.PrivateKey
	identitiesRoot string
}

func newCommandDelegationFixture(t *testing.T) *commandDelegationFixture {
	t.Helper()
	state, err := store.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := workspace.NewManager(state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	engine, err := auth.NewEngine(auth.Config{})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &commandDelegationFixture{
		state: state, manager: manager, engine: engine, backends: make(map[string]*supervisorRuntime.Backend),
		hosts: make(map[string]*commandTestHost), bindings: make(map[string]workspace.Binding),
		parents: make(map[string]clientauth.IdentityFile), parentKeys: make(map[string]ed25519.PrivateKey),
		identitiesRoot: filepath.Join(t.TempDir(), "identities"),
	}
	for _, name := range []string{"a", "b"} {
		workspacePath := t.TempDir()
		binding, err := manager.Bind(workspace.BindInput{Identity: workspace.IdentityInput{WorkspaceIdentity: "command-" + name}, WorkspacePath: workspacePath, HostWorkspaceKey: "host-" + name})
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
		binding = actor.Binding()
		fixture.bindings[name] = binding
		host := &commandTestHost{binding: nativeprotocol.WorkspaceBinding{WorkspacePath: binding.Workspace.WorkspacePath, WorkspaceKey: binding.Workspace.WorkspaceKey}, sessions: make(map[string]nativeprotocol.LifecycleState), events: make(map[string][]nativeprotocol.ProtocolEvent)}
		host.sessions["sess_parent_"+name] = nativeprotocol.LifecycleState{SessionID: "sess_parent_" + name, State: "ready", Generation: 1, Revision: 1}
		fixture.hosts[name] = host
		backend, err := supervisorRuntime.New(supervisorRuntime.Config{
			WorkspaceKey: binding.WorkspaceKey, Auth: engine, Manager: manager, Actor: actor,
			HostFactory:      func(context.Context, workspace.Binding) (supervisorRuntime.Host, error) { return host, nil },
			VerifyActivation: bootstrap.Verify(state, binding.WorkspaceKey), Now: time.Now,
		})
		if err != nil {
			t.Fatal(err)
		}
		fixture.backends[binding.WorkspaceKey] = backend
		fixture.backends[name] = backend
	}
	fixture.core = &commandTestCore{engine: engine, backends: fixture.backends}
	for _, name := range []string{"a", "b"} {
		fixture.activateParent(t, name)
	}
	t.Cleanup(func() {
		for _, backend := range fixture.backends {
			_ = backend.Close(context.Background())
		}
	})
	return fixture
}

func (f *commandDelegationFixture) activateParent(t *testing.T, name string) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := auth.PublicKeyID(publicKey)
	identity := auth.Identity{WorkspaceKey: f.bindings[name].WorkspaceKey, SessionID: "sess_parent_" + name, Role: auth.RoleTARS, PrincipalGeneration: 1, KeyID: keyID}
	principal, err := f.engine.RegisterPrincipal(auth.Principal{WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: 1, KeyID: keyID, PublicKey: publicKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.engine.ConfirmPrincipal(principal.ID, 1); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := bootstrap.Record(f.state, identity.WorkspaceKey)(context.Background(), bootstrap.HostRecord{SchemaVersion: 1, WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: "TARS", ClaimGeneration: 1, CWD: f.bindings[name].Workspace.WorkspacePath, WorkspacePathHash: f.bindings[name].WorkspacePathHash, ObservedAt: now}); err != nil {
		t.Fatal(err)
	}
	signer := clientauth.NewSigner(f.core, identity, privateKey)
	params, _ := json.Marshal(map[string]any{"sessionId": identity.SessionID, "role": identity.Role, "claimGeneration": 1})
	if _, err := signer.Dispatch(context.Background(), api.Request{ProtocolVersion: api.ProtocolVersion, WorkspaceKey: identity.WorkspaceKey, Method: "role_claim", RPCID: json.RawMessage("1"), Params: params}); err != nil {
		t.Fatal(err)
	}
	owned, _ := f.engine.Principal(principal.ID)
	if owned.State != auth.PrincipalOwned {
		t.Fatalf("parent principal state = %s", owned.State)
	}
	file := clientauth.IdentityFile{SchemaVersion: 1, Identity: identity, PrivateKey: base64.RawURLEncoding.EncodeToString(privateKey.Seed())}
	file.PrivateKey = ""
	f.parents[name] = file
	f.parentKeys[name] = privateKey
}

func writeCommandIdentity(t *testing.T, root string, identity auth.Identity, privateKey ed25519.PrivateKey) string {
	t.Helper()
	principalID, err := auth.PrincipalID(identity)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, principalID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(clientauth.IdentityFile{SchemaVersion: 1, Identity: identity, PrivateKey: base64.RawURLEncoding.EncodeToString(privateKey.Seed())})
	path := filepath.Join(directory, "identity.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *commandDelegationFixture) activateBRAND(t *testing.T, name string) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := auth.PublicKeyID(publicKey)
	identity := auth.Identity{WorkspaceKey: f.bindings[name].WorkspaceKey, SessionID: "sess_brand_" + name, Role: auth.RoleBRAND, PrincipalGeneration: 1, KeyID: keyID}
	f.hosts[name].sessions[identity.SessionID] = nativeprotocol.LifecycleState{SessionID: identity.SessionID, State: "ready", Generation: 1, Revision: 1}
	parent := f.parents[name].Identity
	parentID, _ := auth.PrincipalID(parent)
	ticket := bootstrap.DelegationRequest{SchemaVersion: 1, Operation: "delegate-principal", DelegationID: "deleg_brand_fixture_" + name, WorkspaceKey: identity.WorkspaceKey,
		Parent: bootstrap.DelegationParent{PrincipalID: parentID, Role: auth.RoleTARS, SessionID: parent.SessionID, ClaimGeneration: 1},
		Child:  bootstrap.DelegationChild{SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: 1, PublicKey: base64.RawURLEncoding.EncodeToString(publicKey), ProofAlgorithm: auth.Algorithm, Scope: "test incident lead"}}
	canonical, err := auth.CanonicalJSON(ticket)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatchDelegation(context.Background(), f.core, parent, f.parentKeys[name], canonical); err != nil {
		t.Fatal(err)
	}
	if err := bootstrap.RecordDelegationRuntimeAcceptance(f.state, ticket); err != nil {
		t.Fatal(err)
	}
	record, _, err := bootstrap.SaveDelegation(f.state, ticket)
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := f.engine.Principal(record.ChildPrincipalID)
	if !ok || principal.Identity() != identity {
		t.Fatal("missing delegated BRAND identity")
	}
	now := time.Now().UTC()
	registration := bootstrap.Registration{
		SchemaVersion: 1, PrincipalID: principal.ID, WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID,
		Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration, KeyID: keyID,
		PublicKey: base64.RawURLEncoding.EncodeToString(publicKey), State: auth.PrincipalOwned,
		RegisteredAt: now, VerifiedAt: &now, EvidenceCode: "principalProofVerified",
	}
	if err := f.state.WriteJSON(bootstrap.RegistrationPath(identity.WorkspaceKey, principal.ID), registration); err != nil {
		t.Fatal(err)
	}
	if err := bootstrap.Record(f.state, identity.WorkspaceKey)(context.Background(), bootstrap.HostRecord{SchemaVersion: 1, WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: string(auth.RoleBRAND), ClaimGeneration: 2, CWD: f.bindings[name].Workspace.WorkspacePath, WorkspacePathHash: f.bindings[name].WorkspacePathHash, ObservedAt: now}); err != nil {
		t.Fatal(err)
	}
	signer := clientauth.NewSigner(f.core, identity, privateKey)
	params, _ := json.Marshal(map[string]any{"sessionId": identity.SessionID, "role": identity.Role, "claimGeneration": 2})
	if _, err := signer.Dispatch(context.Background(), api.Request{ProtocolVersion: api.ProtocolVersion, WorkspaceKey: identity.WorkspaceKey, Method: "role_claim", RPCID: json.RawMessage("1"), Params: params}); err != nil {
		t.Fatal(err)
	}
	f.parents[name+":brand"] = clientauth.IdentityFile{SchemaVersion: 1, Identity: identity}
	f.parentKeys[name+":brand"] = privateKey
}

func (f *commandDelegationFixture) parentIdentityPath(t *testing.T, name string) string {
	t.Helper()
	identity := f.parents[name].Identity
	return writeCommandIdentity(t, f.identitiesRoot, identity, f.parentKeys[name])
}

func (f *commandDelegationFixture) request(t *testing.T, name, delegationID string) (bootstrap.DelegationRequest, string, auth.Identity, ed25519.PrivateKey) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := auth.PublicKeyID(publicKey)
	identity := auth.Identity{WorkspaceKey: f.bindings[name].WorkspaceKey, SessionID: "sess_child_" + name, Role: auth.RoleCOOP, PrincipalGeneration: 7, KeyID: keyID}
	parentID, _ := auth.PrincipalID(f.parents[name].Identity)
	request := bootstrap.DelegationRequest{
		SchemaVersion: 1, Operation: "delegate-principal", DelegationID: delegationID, WorkspaceKey: identity.WorkspaceKey,
		Parent: bootstrap.DelegationParent{PrincipalID: parentID, Role: auth.RoleTARS, SessionID: f.parents[name].SessionID, ClaimGeneration: 1},
		Child:  bootstrap.DelegationChild{SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration, PublicKey: base64.RawURLEncoding.EncodeToString(publicKey), ProofAlgorithm: auth.Algorithm, Scope: "chip-command-" + name},
	}
	f.hosts[name].sessions[identity.SessionID] = nativeprotocol.LifecycleState{SessionID: identity.SessionID, State: "ready", Generation: 1, Revision: 1}
	encoded, _ := json.Marshal(request)
	path := filepath.Join(t.TempDir(), "delegation.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	return request, path, identity, privateKey
}

func (f *commandDelegationFixture) useDispatcher(t *testing.T) {
	t.Helper()
	previous := newDelegateDispatcher
	newDelegateDispatcher = func(root string) (clientauth.Dispatcher, error) {
		if root != f.state.Root() {
			return nil, api.Reject("workspaceUnknown")
		}
		return f.core, nil
	}
	t.Cleanup(func() { newDelegateDispatcher = previous })
}

func (f *commandDelegationFixture) runDelegate(t *testing.T, name, requestPath, parentProof string) error {
	t.Helper()
	binding := f.bindings[name]
	return RunDelegate([]string{"--request", requestPath, "--parent-proof", parentProof, "--zcode-command", "/fake/zcode", "--workspace", binding.Workspace.WorkspacePath, "--host-workspace-key", binding.Workspace.WorkspaceKey, "--state-root", f.state.Root()})
}

func (f *commandDelegationFixture) runHook(t *testing.T, name, identityPath string) error {
	t.Helper()
	t.Setenv("INTERSTELLAR_WORKSPACE_KEY", f.bindings[name].WorkspaceKey)
	input, _ := json.Marshal(map[string]string{"session_id": "sess_child_" + name, "cwd": f.bindings[name].Workspace.WorkspacePath})
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(input); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	previous := os.Stdin
	os.Stdin = reader
	defer func() {
		os.Stdin = previous
		_ = reader.Close()
	}()
	return RunHook([]string{"SessionStart", "--state-root", f.state.Root(), "--identity", identityPath})
}

func TestRunDelegatePersistsSignedRequestAndRejectsConflicts(t *testing.T) {
	fixture := newCommandDelegationFixture(t)
	fixture.useDispatcher(t)
	request, requestPath, identity, _ := fixture.request(t, "a", "deleg_command_success_0001")
	parentProof := fixture.parentIdentityPath(t, "a")
	if err := fixture.runDelegate(t, "a", requestPath, parentProof); err != nil {
		t.Fatal(err)
	}
	var record bootstrap.DelegationRecord
	if err := fixture.state.ReadJSON(bootstrap.DelegationPath(request.WorkspaceKey, request.DelegationID), &record); err != nil {
		t.Fatal(err)
	}
	canonical, _ := auth.CanonicalJSON(request)
	if record.RequestHash != bootstrap.RequestHash(canonical) || record.State != bootstrap.DelegationPendingChildObservation {
		t.Fatalf("unexpected delegation record: %+v", record)
	}
	principalID, _ := auth.PrincipalID(identity)
	principal, found := fixture.engine.Principal(principalID)
	if !found || principal.State != auth.PrincipalPendingProof {
		t.Fatalf("child principal = %+v, found=%t", principal, found)
	}
	if err := fixture.runDelegate(t, "a", requestPath, parentProof); err != nil {
		t.Fatalf("idempotent delegation replay: %v", err)
	}
	conflict := request
	conflict.Child.Scope = "different-chip"
	encoded, _ := json.Marshal(conflict)
	if err := os.WriteFile(requestPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fixture.runDelegate(t, "a", requestPath, parentProof); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("conflicting delegation error = %v", err)
	}
	if err := fixture.runDelegate(t, "a", requestPath, requestPath); err == nil {
		t.Fatal("public delegation JSON was accepted as the private parent proof")
	}
}

func TestRunDelegateAcceptsBRANDOnlyForExactIncidentFixChip(t *testing.T) {
	fixture := newCommandDelegationFixture(t)
	fixture.activateBRAND(t, "a")
	fixture.useDispatcher(t)
	request, requestPath, _, _ := fixture.request(t, "a", "deleg_brand_command_0001")
	parent := fixture.parents["a:brand"].Identity
	parentID, err := auth.PrincipalID(parent)
	if err != nil {
		t.Fatal(err)
	}
	request.Parent = bootstrap.DelegationParent{PrincipalID: parentID, Role: auth.RoleBRAND, SessionID: parent.SessionID, ClaimGeneration: 2}
	request.IncidentID = "incident_command_0001"
	request.IncidentState = "open"
	request.FixChipBinding = &bootstrap.DelegationFixChipBinding{IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, ChipID: request.Child.Scope}
	childIdentity, _, err := request.ChildIdentity()
	if err != nil {
		t.Fatal(err)
	}
	actor, err := fixture.manager.Workspace(request.WorkspaceKey)
	if err != nil {
		t.Fatal(err)
	}
	incident := bootstrap.IncidentRecord{
		SchemaVersion: 1, IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, State: "open",
		LeaderPrincipalID: parentID, LeaderSessionID: parent.SessionID, LeaderGeneration: parent.PrincipalGeneration,
		RosterGeneration: actor.Roster().Generation,
		FixChips: []bootstrap.IncidentFixChip{{
			ChipID: request.Child.Scope, ChildSessionID: request.Child.SessionID, ChildRole: auth.RoleCOOP,
			PrincipalGeneration: request.Child.PrincipalGeneration, ChildKeyID: childIdentity.KeyID,
		}},
	}
	if err := fixture.state.WriteJSON(bootstrap.IncidentPath(request.WorkspaceKey, request.IncidentID), incident); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(request)
	if err := os.WriteFile(requestPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fixture.runDelegate(t, "a", requestPath, fixture.parentIdentityPath(t, "a:brand")); err != nil {
		t.Fatal(err)
	}
	request.FixChipBinding.ChipID = "all-crew"
	encoded, _ = json.Marshal(request)
	if err := os.WriteFile(requestPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fixture.runDelegate(t, "a", requestPath, fixture.parentIdentityPath(t, "a:brand")); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("overbroad BRAND fix chip error = %v", err)
	}
}

func TestRunDelegateAcceptsBRANDOnlyForIncidentFixChip(t *testing.T) {
	fixture := newCommandDelegationFixture(t)
	fixture.useDispatcher(t)
	for _, name := range []string{"a", "b"} {
		request, requestPath, identity, privateKey := fixture.request(t, name, "deleg_shared_id_0001")
		if err := fixture.runDelegate(t, name, requestPath, fixture.parentIdentityPath(t, name)); err != nil {
			t.Fatal(err)
		}
		childProof := writeCommandIdentity(t, fixture.identitiesRoot, identity, privateKey)
		if err := fixture.runHook(t, name, childProof); err != nil {
			t.Fatal(err)
		}
		actor, err := fixture.manager.Workspace(request.WorkspaceKey)
		if err != nil {
			t.Fatal(err)
		}
		roster := actor.Roster()
		if roster.Generation != 2 {
			t.Fatalf("workspace %s roster generation = %d", name, roster.Generation)
		}
		foundClaim := false
		for _, claim := range roster.Claims {
			if claim.Role == "COOP" {
				foundClaim = claim.State == "owned" && claim.SessionID == identity.SessionID && claim.ClaimGeneration == 2
			}
		}
		if !foundClaim {
			t.Fatalf("workspace %s COOP claim = %+v", name, roster.Claims)
		}
		principalID, _ := auth.PrincipalID(identity)
		principal, found := fixture.engine.Principal(principalID)
		if !found || principal.State != auth.PrincipalOwned {
			t.Fatalf("workspace %s child state = %+v", name, principal)
		}
		if foreignWorkspace := fixture.bindings[map[string]string{"a": "b", "b": "a"}[name]].WorkspaceKey; identity.WorkspaceKey == foreignWorkspace {
			t.Fatalf("workspace %s crossed child identity", name)
		}
	}
}

func TestRunHookRejectsCOOPKeyWithoutDelegationAndStaleParent(t *testing.T) {
	t.Run("key alone", func(t *testing.T) {
		fixture := newCommandDelegationFixture(t)
		fixture.useDispatcher(t)
		_, _, identity, privateKey := fixture.request(t, "a", "deleg_not_saved_0001")
		childProof := writeCommandIdentity(t, fixture.identitiesRoot, identity, privateKey)
		if err := fixture.runHook(t, "a", childProof); api.ErrorCode(err) != "delegationRejected" {
			t.Fatalf("self-enrolled COOP error = %v", err)
		}
	})
	t.Run("stale parent claim", func(t *testing.T) {
		fixture := newCommandDelegationFixture(t)
		fixture.useDispatcher(t)
		request, requestPath, identity, privateKey := fixture.request(t, "a", "deleg_stale_parent_0001")
		if err := fixture.runDelegate(t, "a", requestPath, fixture.parentIdentityPath(t, "a")); err != nil {
			t.Fatal(err)
		}
		var roster workspace.Roster
		if err := fixture.state.ReadJSON("projects/"+request.WorkspaceKey+"/roster.json", &roster); err != nil {
			t.Fatal(err)
		}
		for index := range roster.Claims {
			if roster.Claims[index].Role == "TARS" {
				roster.Claims[index].ClaimGeneration++
			}
		}
		roster.Generation++
		if err := fixture.state.WriteJSON("projects/"+request.WorkspaceKey+"/roster.json", roster); err != nil {
			t.Fatal(err)
		}
		childProof := writeCommandIdentity(t, fixture.identitiesRoot, identity, privateKey)
		if err := fixture.runHook(t, "a", childProof); api.ErrorCode(err) != "delegationRejected" {
			t.Fatalf("stale parent delegation error = %v", err)
		}
	})
}
