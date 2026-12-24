package bootstrap

import (
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestBRANDDelegationRequiresSupervisorOwnedCurrentIncidentBinding(t *testing.T) {
	fixture := newDelegationFixture(t, "incident_authority")
	request := boundedBRANDRequest(t, fixture)
	parent := auth.Principal{ID: request.Parent.PrincipalID, WorkspaceKey: fixture.parent.WorkspaceKey, SessionID: fixture.parent.SessionID, Role: auth.RoleBRAND, PrincipalGeneration: fixture.parent.PrincipalGeneration, KeyID: fixture.parent.KeyID, State: auth.PrincipalOwned}
	var roster workspace.Roster
	if err := fixture.state.ReadJSON("projects/"+request.WorkspaceKey+"/roster.json", &roster); err != nil {
		t.Fatal(err)
	}
	incident := IncidentRecord{SchemaVersion: 1, IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, State: "open", LeaderPrincipalID: parent.ID, LeaderSessionID: parent.SessionID, LeaderGeneration: parent.PrincipalGeneration, RosterGeneration: roster.Generation, FixChips: []IncidentFixChip{{ChipID: request.Child.Scope, ChildSessionID: request.Child.SessionID, ChildRole: auth.RoleCOOP, PrincipalGeneration: request.Child.PrincipalGeneration, ChildKeyID: fixture.child.KeyID}}}
	if err := fixture.state.WriteJSON(IncidentPath(request.WorkspaceKey, request.IncidentID), incident); err != nil {
		t.Fatal(err)
	}
	if err := VerifyIncidentDelegation(fixture.state, request, parent, roster); err != nil {
		t.Fatalf("valid binding rejected: %v", err)
	}
	for _, mutate := range []func(*IncidentRecord){func(i *IncidentRecord) { i.State = "closed" }, func(i *IncidentRecord) { i.RosterGeneration-- }, func(i *IncidentRecord) { i.FixChips[0].ChildSessionID = "sess_forged" }} {
		invalid := incident
		invalid.FixChips = append([]IncidentFixChip(nil), incident.FixChips...)
		mutate(&invalid)
		if err := fixture.state.WriteJSON(IncidentPath(request.WorkspaceKey, request.IncidentID), invalid); err != nil {
			t.Fatal(err)
		}
		if err := VerifyIncidentDelegation(fixture.state, request, parent, roster); api.ErrorCode(err) != "delegationRejected" {
			t.Fatalf("invalid durable authority accepted: %v", err)
		}
	}
}
