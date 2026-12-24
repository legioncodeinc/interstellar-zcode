package bootstrap

import (
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func installBrandAuthority(t *testing.T, fixture delegationFixture, request DelegationRequest) {
	t.Helper()
	parent := Registration{SchemaVersion: 1, PrincipalID: request.Parent.PrincipalID, WorkspaceKey: request.WorkspaceKey, SessionID: request.Parent.SessionID, Role: auth.RoleBRAND, PrincipalGeneration: fixture.parent.PrincipalGeneration, KeyID: fixture.parent.KeyID, PublicKey: "fixture-parent-public-key", State: auth.PrincipalOwned}
	if err := fixture.state.WriteJSON(RegistrationPath(request.WorkspaceKey, parent.PrincipalID), parent); err != nil {
		t.Fatal(err)
	}
	var roster workspace.Roster
	if err := fixture.state.ReadJSON("projects/"+request.WorkspaceKey+"/roster.json", &roster); err != nil {
		t.Fatal(err)
	}
	incident := IncidentRecord{SchemaVersion: 1, IncidentID: request.IncidentID, WorkspaceKey: request.WorkspaceKey, State: "open", LeaderPrincipalID: parent.PrincipalID, LeaderSessionID: parent.SessionID, LeaderGeneration: parent.PrincipalGeneration, RosterGeneration: roster.Generation, FixChips: []IncidentFixChip{{ChipID: request.Child.Scope, ChildSessionID: request.Child.SessionID, ChildRole: request.Child.Role, PrincipalGeneration: request.Child.PrincipalGeneration, ChildKeyID: fixture.child.KeyID}}}
	if err := fixture.state.WriteJSON(IncidentPath(request.WorkspaceKey, request.IncidentID), incident); err != nil {
		t.Fatal(err)
	}
}
