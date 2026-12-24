package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type delegationFixture struct {
	state       *store.Store
	binding     workspace.Binding
	request     DelegationRequest
	parent      auth.Identity
	child       auth.Identity
	privateKey  ed25519.PrivateKey
	workspaceID string
}

func newDelegationFixture(t *testing.T, name string) delegationFixture {
	t.Helper()
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspacePath := t.TempDir()
	binding, err := workspace.NewBindingForIdentity(workspace.CanonicalIdentity{Kind: "workspace-path", WorkspacePath: workspacePath, SourceServerID: "test"}, workspacePath, "host-"+name, name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	binding.Enabled = true
	binding.InteractiveCompatible = true
	binding.ConnectionGeneration = 1
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/binding.json", binding); err != nil {
		t.Fatal(err)
	}
	parentIdentity := auth.Identity{WorkspaceKey: binding.WorkspaceKey, SessionID: "sess_parent_" + name, Role: auth.RoleTARS, PrincipalGeneration: 4, KeyID: "ed25519_parent_" + name}
	parentID, err := auth.PrincipalID(parentIdentity)
	if err != nil {
		t.Fatal(err)
	}
	roster := workspace.Roster{SchemaVersion: 1, WorkspaceKey: binding.WorkspaceKey, Generation: 4, Claims: []workspace.Claim{{
		Role: "TARS", SessionID: parentIdentity.SessionID, State: "owned", ClaimGeneration: 3,
		ClaimedAt: time.Now().UTC().Format(time.RFC3339Nano), LastObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
		ConnectionGeneration: 1, EvidenceCode: "roleClaimObserved", Lifecycle: workspace.Lifecycle{State: "ready"},
	}}, ReleaseTombstones: []workspace.ClaimTombstone{}}
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/roster.json", roster); err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := auth.PublicKeyID(publicKey)
	child := auth.Identity{WorkspaceKey: binding.WorkspaceKey, SessionID: "sess_child_" + name, Role: auth.RoleCOOP, PrincipalGeneration: 7, KeyID: keyID}
	request := DelegationRequest{
		SchemaVersion: 1, Operation: "delegate-principal", DelegationID: "deleg_fixture_" + name + "_0001", WorkspaceKey: binding.WorkspaceKey,
		Parent: DelegationParent{PrincipalID: parentID, Role: auth.RoleTARS, SessionID: parentIdentity.SessionID, ClaimGeneration: 3},
		Child:  DelegationChild{SessionID: child.SessionID, Role: child.Role, PrincipalGeneration: child.PrincipalGeneration, PublicKey: base64.RawURLEncoding.EncodeToString(publicKey), ProofAlgorithm: auth.Algorithm, Scope: "chip-" + name},
	}
	return delegationFixture{state: state, binding: binding, request: request, parent: parentIdentity, child: child, privateKey: privateKey, workspaceID: name}
}

func boundedBRANDRequest(t *testing.T, fixture delegationFixture) DelegationRequest {
	t.Helper()
	parent := fixture.parent
	parent.Role = auth.RoleBRAND
	parentID, err := auth.PrincipalID(parent)
	if err != nil {
		t.Fatal(err)
	}
	request := fixture.request
	request.Parent = DelegationParent{PrincipalID: parentID, Role: auth.RoleBRAND, SessionID: parent.SessionID, ClaimGeneration: fixture.request.Parent.ClaimGeneration}
	request.IncidentID = "incident_alpha_0001"
	request.IncidentState = "open"
	request.FixChipBinding = &DelegationFixChipBinding{IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, ChipID: request.Child.Scope}
	var roster workspace.Roster
	if err := fixture.state.ReadJSON("projects/"+fixture.request.WorkspaceKey+"/roster.json", &roster); err != nil {
		t.Fatal(err)
	}
	roster.Claims[0].Role = string(auth.RoleBRAND)
	if err := fixture.state.WriteJSON("projects/"+fixture.request.WorkspaceKey+"/roster.json", roster); err != nil {
		t.Fatal(err)
	}
	return request
}

func TestDelegationPersistenceIdentityAndConflicts(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	if _, _, err := SaveDelegation(fixture.state, fixture.request); err != nil {
		t.Fatal(err)
	}
	registration, err := NewDelegationRegistration(fixture.request)
	if err != nil {
		t.Fatal(err)
	}
	var stored Registration
	if err := fixture.state.ReadJSON(RegistrationPath(fixture.child.WorkspaceKey, registration.PrincipalID), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.State != auth.PrincipalPendingProof || stored.KeyID != fixture.child.KeyID {
		t.Fatalf("unexpected delegated registration: %+v", stored)
	}
	if _, err := DelegationForIdentity(fixture.state, fixture.child); err != nil {
		t.Fatal(err)
	}
	for name, identity := range map[string]auth.Identity{
		"session":    {WorkspaceKey: fixture.child.WorkspaceKey, SessionID: "sess_other", Role: fixture.child.Role, PrincipalGeneration: fixture.child.PrincipalGeneration, KeyID: fixture.child.KeyID},
		"generation": {WorkspaceKey: fixture.child.WorkspaceKey, SessionID: fixture.child.SessionID, Role: fixture.child.Role, PrincipalGeneration: 8, KeyID: fixture.child.KeyID},
		"key":        {WorkspaceKey: fixture.child.WorkspaceKey, SessionID: fixture.child.SessionID, Role: fixture.child.Role, PrincipalGeneration: fixture.child.PrincipalGeneration, KeyID: "ed25519_other"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DelegationForIdentity(fixture.state, identity); api.ErrorCode(err) != "delegationRejected" {
				t.Fatalf("mismatched identity error = %v", err)
			}
		})
	}
	if _, duplicate, err := SaveDelegation(fixture.state, fixture.request); err != nil || !duplicate {
		t.Fatalf("idempotent replay duplicate=%t err=%v", duplicate, err)
	}
	conflict := fixture.request
	conflict.Child.Scope = "different-chip"
	if _, _, err := SaveDelegation(fixture.state, conflict); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("idempotency conflict error = %v", err)
	}
	if _, err := DelegationForIdentity(fixture.state, fixture.child); err != nil {
		t.Fatalf("conflict damaged original delegation: %v", err)
	}
}

func TestTwoWorkspaceDelegationIsolation(t *testing.T) {
	alpha := newDelegationFixture(t, "alpha")
	beta := newDelegationFixture(t, "beta")
	beta.request.DelegationID = alpha.request.DelegationID
	for _, fixture := range []delegationFixture{alpha, beta} {
		if _, _, err := SaveDelegation(fixture.state, fixture.request); err != nil {
			t.Fatal(err)
		}
	}
	foreign := alpha.child
	foreign.WorkspaceKey = beta.child.WorkspaceKey
	if _, err := DelegationForIdentity(beta.state, foreign); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("cross-workspace identity error = %v", err)
	}
	if _, err := DelegationForIdentity(beta.state, beta.child); err != nil {
		t.Fatal(err)
	}
	var alphaRecord DelegationRecord
	if err := alpha.state.ReadJSON(DelegationPath(alpha.request.WorkspaceKey, alpha.request.DelegationID), &alphaRecord); err != nil {
		t.Fatal(err)
	}
	if alphaRecord.Request.WorkspaceKey != alpha.request.WorkspaceKey || alphaRecord.Request.Child.SessionID == beta.request.Child.SessionID {
		t.Fatalf("workspace records crossed: %+v", alphaRecord)
	}
}

func TestDelegationAcceptsBoundedBRANDFixChip(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	request := boundedBRANDRequest(t, fixture)
	installBrandAuthority(t, fixture, request)
	if _, _, err := SaveDelegation(fixture.state, request); err != nil {
		t.Fatal(err)
	}
	if _, err := DelegationForIdentity(fixture.state, fixture.child); err != nil {
		t.Fatal(err)
	}
}

func TestDelegationRevalidatesCurrentIncidentAuthority(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	request := boundedBRANDRequest(t, fixture)
	installBrandAuthority(t, fixture, request)
	if _, _, err := SaveDelegation(fixture.state, request); err != nil {
		t.Fatal(err)
	}
	roster, err := readDelegationRoster(fixture.state, fixture.child.WorkspaceKey)
	if err != nil {
		t.Fatal(err)
	}
	evidence := workspace.ClaimEvidence{WorkspaceKey: fixture.child.WorkspaceKey, SessionID: fixture.child.SessionID, Role: "COOP", ClaimGeneration: roster.Generation + 1, ConnectionGeneration: 1}
	if err := verifyDelegatedClaim(fixture.state, roster, evidence); err != nil {
		t.Fatal(err)
	}
	var incident IncidentRecord
	if err := fixture.state.ReadJSON(IncidentPath(request.WorkspaceKey, request.IncidentID), &incident); err != nil {
		t.Fatal(err)
	}
	incident.State = "closed"
	if err := fixture.state.WriteJSON(IncidentPath(request.WorkspaceKey, request.IncidentID), incident); err != nil {
		t.Fatal(err)
	}
	if _, err := DelegationForIdentity(fixture.state, fixture.child); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("closed incident identity activation: %v", err)
	}
	if err := verifyDelegatedClaim(fixture.state, roster, evidence); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("closed incident delegated activation: %v", err)
	}
}

func TestDelegationRejectsUnboundedBRANDEvidence(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*DelegationRequest)
	}{
		{name: "missing incident", mutate: func(r *DelegationRequest) { r.IncidentID = "" }},
		{name: "closed incident", mutate: func(r *DelegationRequest) { r.IncidentState = "closed" }},
		{name: "missing fix chip", mutate: func(r *DelegationRequest) { r.FixChipBinding = nil }},
		{name: "foreign incident binding", mutate: func(r *DelegationRequest) { r.FixChipBinding.IncidentID = "incident_other_0002" }},
		{name: "foreign workspace binding", mutate: func(r *DelegationRequest) { r.FixChipBinding.WorkspaceKey = "ws1_00000000000000000000" }},
		{name: "overbroad chip", mutate: func(r *DelegationRequest) { r.FixChipBinding.ChipID = "all-incidents" }},
		{name: "non COOP child", mutate: func(r *DelegationRequest) { r.Child.Role = auth.RoleMURPH }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDelegationFixture(t, "alpha")
			request := boundedBRANDRequest(t, fixture)
			test.mutate(&request)
			if err := request.Validate(); api.ErrorCode(err) != "delegationRejected" {
				t.Fatalf("validation error = %v", err)
			}
			if _, _, err := SaveDelegation(fixture.state, request); api.ErrorCode(err) != "delegationRejected" {
				t.Fatalf("save error = %v", err)
			}
			if _, err := DelegationForIdentity(fixture.state, fixture.child); api.ErrorCode(err) != "delegationRejected" {
				t.Fatalf("invalid request had side effects: %v", err)
			}
		})
	}
}

func TestDelegationRejectsWrongChildTARSIncidentEvidenceAndStaleParent(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	wrongChild := fixture.request
	wrongChild.Child.Role = auth.RoleTARS
	if err := wrongChild.Validate(); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("TARS child delegation error = %v", err)
	}
	tarsIncident := fixture.request
	tarsIncident.IncidentID = "incident_alpha_0001"
	tarsIncident.IncidentState = "open"
	tarsIncident.FixChipBinding = &DelegationFixChipBinding{IncidentID: tarsIncident.IncidentID, WorkspaceKey: tarsIncident.WorkspaceKey, ChipID: tarsIncident.Child.Scope}
	if err := tarsIncident.Validate(); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("TARS incident-scoped delegation error = %v", err)
	}
	var roster workspace.Roster
	if err := fixture.state.ReadJSON("projects/"+fixture.request.WorkspaceKey+"/roster.json", &roster); err != nil {
		t.Fatal(err)
	}
	roster.Claims[0].ClaimGeneration++
	if err := fixture.state.WriteJSON("projects/"+fixture.request.WorkspaceKey+"/roster.json", roster); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SaveDelegation(fixture.state, fixture.request); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("stale parent claim error = %v", err)
	}
}

func TestDelegatedClaimAndActivationUseNextRosterGeneration(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	if _, _, err := SaveDelegation(fixture.state, fixture.request); err != nil {
		t.Fatal(err)
	}
	roster, _ := readDelegationRoster(fixture.state, fixture.child.WorkspaceKey)
	evidence := workspace.ClaimEvidence{WorkspaceKey: fixture.child.WorkspaceKey, SessionID: fixture.child.SessionID, Role: "COOP", ClaimGeneration: roster.Generation + 1, ConnectionGeneration: 1, ObservedAt: time.Now().UTC()}
	if err := verifyDelegatedClaim(fixture.state, roster, evidence); err != nil {
		t.Fatal(err)
	}
	evidence.ClaimGeneration = 1
	if evidence.ClaimGeneration == roster.Generation+1 {
		t.Fatal("invalid test fixture")
	}
	record := HostRecord{SchemaVersion: 1, WorkspaceKey: fixture.binding.WorkspaceKey, SessionID: fixture.child.SessionID, Role: "COOP", ClaimGeneration: evidence.ClaimGeneration, CWD: fixture.binding.Workspace.WorkspacePath, WorkspacePathHash: fixture.binding.WorkspacePathHash, ObservedAt: time.Now().UTC()}
	if err := Record(fixture.state, fixture.binding.WorkspaceKey)(context.Background(), record); api.ErrorCode(err) != "staleClaim" {
		t.Fatalf("hardcoded generation accepted: %v", err)
	}
	tarsRecord := record
	tarsRecord.SessionID = "sess_new_tars"
	tarsRecord.Role = "TARS"
	tarsRecord.ClaimGeneration = roster.Generation + 1
	if err := Record(fixture.state, fixture.binding.WorkspaceKey)(context.Background(), tarsRecord); err != nil {
		t.Fatal(err)
	}
	verify := workspace.ClaimEvidence{WorkspaceKey: tarsRecord.WorkspaceKey, SessionID: tarsRecord.SessionID, Role: tarsRecord.Role, ClaimGeneration: tarsRecord.ClaimGeneration, ConnectionGeneration: 1, ObservedAt: time.Now().UTC()}
	if err := Verify(fixture.state, fixture.binding.WorkspaceKey)(context.Background(), verify); err != nil {
		t.Fatal(err)
	}
}

func TestDelegationRejectsKeyAlone(t *testing.T) {
	fixture := newDelegationFixture(t, "alpha")
	if _, err := DelegationForIdentity(fixture.state, fixture.child); api.ErrorCode(err) != "delegationRejected" {
		t.Fatalf("self-created key enrolled COOP: %v", err)
	}
}
