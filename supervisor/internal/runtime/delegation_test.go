package runtime

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
)

func runtimeDelegationRequest(t *testing.T, fixture *runtimeFixture, workspace, delegationID string) bootstrap.DelegationRequest {
	t.Helper()
	parent := fixture.clients[workspace+":tars"]
	parentID, err := auth.PrincipalID(parent.identity)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, err := generateDelegationKey()
	if err != nil {
		t.Fatal(err)
	}
	return bootstrap.DelegationRequest{
		SchemaVersion: 1, Operation: "delegate-principal", DelegationID: delegationID, WorkspaceKey: parent.identity.WorkspaceKey,
		Parent: bootstrap.DelegationParent{PrincipalID: parentID, Role: auth.RoleTARS, SessionID: parent.identity.SessionID, ClaimGeneration: 1},
		Child:  bootstrap.DelegationChild{SessionID: "sess_delegated", Role: auth.RoleCOOP, PrincipalGeneration: 9, PublicKey: publicKey, ProofAlgorithm: auth.Algorithm, Scope: "chip-alpha"},
	}
}

func generateDelegationKey() (string, ed25519.PrivateKey, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	return base64.RawURLEncoding.EncodeToString(publicKey), privateKey, nil
}

func callRuntimeDelegation(fixture *runtimeFixture, client *testClient, backend *Backend, request bootstrap.DelegationRequest, nonce []byte) (json.RawMessage, api.Request, error) {
	challenge, err := fixture.engine.StartConnection(fixture.ctx, client.identity.KeyID)
	if err != nil {
		return nil, api.Request{}, err
	}
	if len(nonce) == 0 {
		nonce = make([]byte, 32)
		if _, err := rand.Read(nonce); err != nil {
			return nil, api.Request{}, err
		}
	}
	clientNonce := base64.RawURLEncoding.EncodeToString(nonce)
	connectionProof := auth.ConnectionProof{
		ConnectionID: challenge.ConnectionID, ClientNonce: clientNonce,
		WorkspaceKey: client.identity.WorkspaceKey, SessionID: client.identity.SessionID,
		Role: client.identity.Role, PrincipalGeneration: client.identity.PrincipalGeneration,
		KeyID: client.identity.KeyID, ProofAlgorithm: auth.Algorithm,
	}
	serverNonce, err := base64.URLEncoding.DecodeString(challenge.ServerNonce)
	if err == nil && len(serverNonce) != 32 {
		err = api.Reject("connectionNonceRejected")
	}
	if err != nil {
		serverNonce, err = base64.RawURLEncoding.DecodeString(challenge.ServerNonce)
	}
	if err != nil || len(serverNonce) != 32 {
		return nil, api.Request{}, api.Reject("connectionNonceRejected")
	}
	connectionProof.Signature, err = auth.SignConnectionProof(client.privateKey, connectionProof, serverNonce)
	if err != nil {
		return nil, api.Request{}, err
	}
	accepted, err := fixture.engine.VerifyConnectionProof(fixture.ctx, connectionProof)
	if err != nil {
		return nil, api.Request{}, err
	}
	canonical, err := auth.CanonicalJSON(request)
	if err != nil {
		return nil, api.Request{}, err
	}
	message := auth.RequestProofMessage{
		SchemaVersion: auth.SchemaVersion, Method: bootstrap.DelegationMethod,
		RequestID: auth.OperationRPCID(request.DelegationID), ConnectionID: challenge.ConnectionID,
		RequestSequence: 1, ProofGeneration: accepted.ProofGeneration, ClientNonce: clientNonce,
		TimestampMS: time.Now().UnixMilli(), Identity: client.identity, Params: canonical,
	}
	proof, err := auth.SignToolProof(client.privateKey, message)
	if err != nil {
		return nil, api.Request{}, err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &envelope); err != nil {
		return nil, api.Request{}, nil
	}
	envelope["proof"], _ = json.Marshal(proof)
	params, _ := json.Marshal(envelope)
	rpcID, _ := json.Marshal(request.DelegationID)
	req := api.Request{ProtocolVersion: api.ProtocolVersion, WorkspaceKey: client.identity.WorkspaceKey, Method: bootstrap.DelegationMethod, RPCID: rpcID, Params: params}
	result, err := backend.Dispatch(fixture.ctx, req)
	return result, req, err
}

func releaseFixtureCOOP(t *testing.T, fixture *runtimeFixture) {
	t.Helper()
	if _, err := fixture.clients["a:coop"].call(fixture.ctx, "role_release", map[string]any{"sessionId": "sess_coop", "role": "COOP", "claimGeneration": 2}); err != nil {
		t.Fatal(err)
	}
	fixture.hosts["a"].states["sess_delegated"] = newFakeHost(fixture.backends["a"].actor.Binding(), []string{"sess_delegated"}, fixture.model).states["sess_delegated"]
}

func TestRuntimeTARSSignsDelegationAndRequestReplayFails(t *testing.T) {
	fixture := newRuntimeFixture(t)
	releaseFixtureCOOP(t, fixture)
	request := runtimeDelegationRequest(t, fixture, "a", "deleg_runtime_success_0001")
	result, signedRequest, err := callRuntimeDelegation(fixture, fixture.clients["a:tars"], fixture.backends["a"], request, nil)
	if err != nil {
		t.Fatal(err)
	}
	var accepted bootstrap.DelegationResult
	if err := json.Unmarshal(result, &accepted); err != nil || accepted != bootstrap.PendingDelegationResult(request) {
		t.Fatalf("delegation result = %s, %v", result, err)
	}
	identity, _, err := request.ChildIdentity()
	if err != nil {
		t.Fatal(err)
	}
	principalID, _ := auth.PrincipalID(identity)
	principal, found := fixture.engine.Principal(principalID)
	if !found || principal.State != auth.PrincipalPendingProof || principal.Identity() != identity {
		t.Fatalf("delegated principal = %+v, found=%t", principal, found)
	}
	if _, err := fixture.backends["a"].Dispatch(fixture.ctx, signedRequest); api.ErrorCode(err) != "requestReplayRejected" {
		t.Fatalf("replayed signed delegation error = %v", err)
	}
}

func TestRuntimeBRANDSignsOnlyIncidentBoundCOOPDelegation(t *testing.T) {
	fixture := newRuntimeFixture(t)
	releaseFixtureCOOP(t, fixture)
	brand := fixture.registerClient(t, fixture.backends["a"], fixture.keys["a"], auth.RoleBRAND, "sess_brand")
	fixture.hosts["a"].states["sess_brand"] = nativeprotocol.LifecycleState{SessionID: "sess_brand", State: "ready", Generation: 1, Revision: 1}
	if _, err := brand.call(fixture.ctx, "role_claim", map[string]any{"sessionId": "sess_brand", "role": auth.RoleBRAND, "claimGeneration": 3}); err != nil {
		t.Fatal(err)
	}
	request := runtimeDelegationRequest(t, fixture, "a", "deleg_brand_runtime_0001")
	parentID, err := auth.PrincipalID(brand.identity)
	if err != nil {
		t.Fatal(err)
	}
	request.Parent = bootstrap.DelegationParent{PrincipalID: parentID, Role: auth.RoleBRAND, SessionID: brand.identity.SessionID, ClaimGeneration: 3}
	request.IncidentID = "incident_runtime_0001"
	request.IncidentState = "open"
	request.FixChipBinding = &bootstrap.DelegationFixChipBinding{IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, ChipID: request.Child.Scope}
	roster := fixture.backends["a"].actor.Roster()
	childIdentity, _, err := request.ChildIdentity()
	if err != nil {
		t.Fatal(err)
	}
	incident := bootstrap.IncidentRecord{SchemaVersion: 1, IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, State: "open", LeaderPrincipalID: parentID, LeaderSessionID: brand.identity.SessionID, LeaderGeneration: brand.identity.PrincipalGeneration, RosterGeneration: roster.Generation}
	incident.FixChips = []bootstrap.IncidentFixChip{{ChipID: request.Child.Scope, ChildSessionID: request.Child.SessionID, ChildRole: auth.RoleCOOP, PrincipalGeneration: request.Child.PrincipalGeneration, ChildKeyID: childIdentity.KeyID}}
	if err := fixture.state.WriteJSON(bootstrap.IncidentPath(request.WorkspaceKey, request.IncidentID), incident); err != nil {
		t.Fatal(err)
	}
	result, _, err := callRuntimeDelegation(fixture, brand, fixture.backends["a"], request, nil)
	if err != nil {
		t.Fatal(err)
	}
	var accepted bootstrap.DelegationResult
	if err := json.Unmarshal(result, &accepted); err != nil || accepted != bootstrap.PendingDelegationResult(request) {
		t.Fatalf("BRAND delegation result = %s, %v", result, err)
	}
	for _, test := range []struct {
		mutate    func(*bootstrap.DelegationRequest)
		wantError string
	}{
		{mutate: func(r *bootstrap.DelegationRequest) { r.Child.Role = auth.RoleMURPH }, wantError: "principalProofRejected"},
		{mutate: func(r *bootstrap.DelegationRequest) { r.IncidentState = "closed" }, wantError: "principalProofRejected"},
		{mutate: func(r *bootstrap.DelegationRequest) { r.FixChipBinding.ChipID = "all-crew" }, wantError: "principalProofRejected"},
	} {
		invalid := request
		binding := *invalid.FixChipBinding
		invalid.FixChipBinding = &binding
		test.mutate(&invalid)
		if _, _, err := callRuntimeDelegation(fixture, brand, fixture.backends["a"], invalid, nil); api.ErrorCode(err) != test.wantError {
			t.Fatalf("unbounded BRAND delegation error = %v, want %s", err, test.wantError)
		}
	}
}

func TestRuntimeDelegationRejectsWrongScopeParentRoleAndObservation(t *testing.T) {
	tests := []struct {
		name      string
		prepare   func(*testing.T, *runtimeFixture)
		mutate    func(*runtimeFixture, *bootstrap.DelegationRequest)
		parent    string
		wantError string
	}{
		{name: "wrong parent principal", prepare: releaseFixtureCOOP, parent: "a:tars", wantError: "delegationRejected", mutate: func(f *runtimeFixture, r *bootstrap.DelegationRequest) {
			id, _ := auth.PrincipalID(f.clients["b:tars"].identity)
			r.Parent.PrincipalID = id
		}},
		{name: "wrong parent session", prepare: releaseFixtureCOOP, parent: "a:tars", wantError: "delegationRejected", mutate: func(_ *runtimeFixture, r *bootstrap.DelegationRequest) { r.Parent.SessionID = "sess_other" }},
		{name: "wrong workspace", prepare: releaseFixtureCOOP, parent: "a:tars", wantError: "workspaceScopeRejected", mutate: func(f *runtimeFixture, r *bootstrap.DelegationRequest) { r.WorkspaceKey = f.keys["b"] }},
		{name: "stale parent generation", prepare: releaseFixtureCOOP, parent: "a:tars", wantError: "delegationRejected", mutate: func(_ *runtimeFixture, r *bootstrap.DelegationRequest) { r.Parent.ClaimGeneration = 2 }},
		{name: "child role TARS", prepare: releaseFixtureCOOP, parent: "a:tars", wantError: "principalProofRejected", mutate: func(_ *runtimeFixture, r *bootstrap.DelegationRequest) { r.Child.Role = auth.RoleTARS }},
		{name: "BRAND shortcut", prepare: func(_ *testing.T, _ *runtimeFixture) {}, parent: "a:tars", wantError: "principalProofRejected", mutate: func(_ *runtimeFixture, r *bootstrap.DelegationRequest) { r.Parent.Role = auth.RoleBRAND }},
		{name: "missing child observation", prepare: releaseFixtureCOOP, parent: "a:tars", wantError: "delegationRejected", mutate: func(_ *runtimeFixture, r *bootstrap.DelegationRequest) { r.Child.SessionID = "sess_missing" }},
		{name: "non TARS parent", prepare: func(_ *testing.T, _ *runtimeFixture) {}, parent: "a:coop", wantError: "delegationRejected", mutate: func(f *runtimeFixture, r *bootstrap.DelegationRequest) {
			id, _ := auth.PrincipalID(f.clients["a:coop"].identity)
			r.Parent.PrincipalID = id
			r.Parent.SessionID = f.clients["a:coop"].identity.SessionID
			r.Parent.ClaimGeneration = 2
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRuntimeFixture(t)
			test.prepare(t, fixture)
			request := runtimeDelegationRequest(t, fixture, "a", "deleg_negative_"+test.name)
			for index, char := range request.DelegationID {
				if char == ' ' {
					request.DelegationID = request.DelegationID[:index] + "_" + request.DelegationID[index+1:]
				}
			}
			test.mutate(fixture, &request)
			beforeA, _, _, _ := fixture.hosts["a"].counts()
			beforeB, _, _, _ := fixture.hosts["b"].counts()
			_, _, err := callRuntimeDelegation(fixture, fixture.clients[test.parent], fixture.backends["a"], request, nil)
			if api.ErrorCode(err) != test.wantError {
				t.Fatalf("error = %v, want %s", err, test.wantError)
			}
			afterB, _, _, _ := fixture.hosts["b"].counts()
			if afterB != beforeB {
				t.Fatalf("wrong workspace touched host B: %d -> %d", beforeB, afterB)
			}
			afterA, _, _, _ := fixture.hosts["a"].counts()
			if afterA < beforeA {
				t.Fatalf("invalid host counts: %d -> %d", beforeA, afterA)
			}
		})
	}
}

func TestDelegationConnectionNonceCannotBeReused(t *testing.T) {
	fixture := newRuntimeFixture(t)
	releaseFixtureCOOP(t, fixture)
	request := runtimeDelegationRequest(t, fixture, "a", "deleg_nonce_reuse_0001")
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	if _, _, err := callRuntimeDelegation(fixture, fixture.clients["a:tars"], fixture.backends["a"], request, nonce); err != nil {
		t.Fatal(err)
	}
	request.DelegationID = "deleg_nonce_reuse_0002"
	if _, _, err := callRuntimeDelegation(fixture, fixture.clients["a:tars"], fixture.backends["a"], request, nonce); auth.CodeOf(err) != auth.CodeConnectionNonceRejected {
		t.Fatalf("nonce replay error = %v", err)
	}
}

func TestDelegationRequiresAuthenticatedRequestProof(t *testing.T) {
	fixture := newRuntimeFixture(t)
	releaseFixtureCOOP(t, fixture)
	request := runtimeDelegationRequest(t, fixture, "a", "deleg_missing_proof_0001")
	params, _ := json.Marshal(request)
	rpcID, _ := json.Marshal(request.DelegationID)
	_, err := fixture.backends["a"].Dispatch(fixture.ctx, api.Request{ProtocolVersion: api.ProtocolVersion, WorkspaceKey: fixture.keys["a"], Method: bootstrap.DelegationMethod, RPCID: rpcID, Params: params})
	if api.ErrorCode(err) != "principalProofRequired" {
		t.Fatalf("unsigned delegation error = %v", err)
	}
}

func TestDelegationWakesOnlyAnUnloadedParent(t *testing.T) {
	for _, state := range []string{"unloaded", "busy"} {
		t.Run(state, func(t *testing.T) {
			f := newRuntimeFixture(t)
			releaseFixtureCOOP(t, f)
			host := f.hosts["a"]
			parent := host.states["sess_tars"]
			parent.State = state
			host.states["sess_tars"] = parent
			starts, sends := host.ensureCalls, host.sendCalls
			req := runtimeDelegationRequest(t, f, "a", "deleg_wake_parent_01")
			req.Child.Role = auth.RoleKIPP
			_, _, err := callRuntimeDelegation(f, f.clients["a:tars"], f.backends["a"], req, nil)
			if state == "unloaded" && (err != nil || host.ensureCalls != starts+1) {
				t.Fatalf("wake before delegation: %v", err)
			}
			if state == "busy" && (err == nil || host.ensureCalls != starts) {
				t.Fatal("busy parent interrupted or accepted")
			}
			if host.sendCalls != sends {
				t.Fatal("delegation issued model work")
			}
		})
	}
}
