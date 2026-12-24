package bootstrap

import (
	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

// IncidentRecord is supervisor-owned authority for the bounded BRAND exception.
// Callers supply only an identifier; every authorization field comes from here.
type IncidentRecord struct {
	SchemaVersion     int               `json:"schemaVersion"`
	IncidentID        string            `json:"incidentId"`
	WorkspaceKey      string            `json:"workspaceKey"`
	State             string            `json:"state"`
	LeaderPrincipalID string            `json:"leaderPrincipalId"`
	LeaderSessionID   string            `json:"leaderSessionId"`
	LeaderGeneration  uint64            `json:"leaderGeneration"`
	RosterGeneration  uint64            `json:"rosterGeneration"`
	FixChips          []IncidentFixChip `json:"fixChips"`
}

type IncidentFixChip struct {
	ChipID              string    `json:"chipId"`
	ChildSessionID      string    `json:"childSessionId"`
	ChildRole           auth.Role `json:"childRole"`
	PrincipalGeneration uint64    `json:"principalGeneration"`
	ChildKeyID          string    `json:"childKeyId"`
}

func IncidentPath(workspaceKey, incidentID string) string {
	return "projects/" + workspaceKey + "/incidents/" + incidentID + ".json"
}

func VerifyIncidentDelegation(state *store.Store, request DelegationRequest, parent auth.Principal, roster workspace.Roster) error {
	if state == nil || request.Validate() != nil || request.Parent.Role != auth.RoleBRAND || request.Child.Role != auth.RoleCOOP || parent.State != auth.PrincipalOwned && parent.State != auth.PrincipalReady {
		return api.Reject("delegationRejected")
	}
	parentID, err := auth.PrincipalID(parent.Identity())
	if err != nil || parentID != request.Parent.PrincipalID || parent.Identity() != (auth.Identity{WorkspaceKey: request.WorkspaceKey, SessionID: request.Parent.SessionID, Role: auth.RoleBRAND, PrincipalGeneration: parent.PrincipalGeneration, KeyID: parent.KeyID}) {
		return api.Reject("delegationRejected")
	}
	var incident IncidentRecord
	if err := state.ReadJSON(IncidentPath(request.WorkspaceKey, request.IncidentID), &incident); err != nil {
		return api.Reject("delegationRejected")
	}
	if incident.SchemaVersion != 1 || !validIncidentID(incident.IncidentID) || incident.IncidentID != request.IncidentID || incident.WorkspaceKey != request.WorkspaceKey || incident.State != "open" || incident.LeaderPrincipalID != parentID || incident.LeaderSessionID != request.Parent.SessionID || incident.LeaderGeneration != parent.PrincipalGeneration || incident.RosterGeneration != roster.Generation {
		return api.Reject("delegationRejected")
	}
	identity, _, err := request.ChildIdentity()
	if err != nil {
		return err
	}
	matches := 0
	for _, chip := range incident.FixChips {
		if chip.ChipID == request.Child.Scope && chip.ChildSessionID == request.Child.SessionID && chip.ChildRole == auth.RoleCOOP && chip.PrincipalGeneration == request.Child.PrincipalGeneration && chip.ChildKeyID == identity.KeyID {
			matches++
		}
	}
	if matches != 1 {
		return api.Reject("delegationRejected")
	}
	return nil
}
