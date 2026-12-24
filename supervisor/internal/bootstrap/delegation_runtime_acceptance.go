package bootstrap

import (
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

type delegationRuntimeAcceptance struct {
	SchemaVersion int       `json:"schemaVersion"`
	DelegationID  string    `json:"delegationId"`
	WorkspaceKey  string    `json:"workspaceKey"`
	RequestHash   string    `json:"requestHash"`
	State         string    `json:"state"`
	CreatedAt     time.Time `json:"createdAt"`
}

func delegationRuntimeAcceptancePath(workspaceKey, delegationID string) string {
	return "projects/" + workspaceKey + "/delegations/" + delegationID + ".accepted.json"
}

func RecordDelegationRuntimeAcceptance(state *store.Store, request DelegationRequest) error {
	if state == nil || request.Validate() != nil {
		return api.Reject("delegationRejected")
	}
	canonical, _ := auth.CanonicalJSON(request)
	receipt := delegationRuntimeAcceptance{
		SchemaVersion: 1,
		DelegationID:  request.DelegationID,
		WorkspaceKey:  request.WorkspaceKey,
		RequestHash:   RequestHash(canonical),
		State:         "runtimeAccepted",
		CreatedAt:     time.Now().UTC(),
	}
	var existing delegationRuntimeAcceptance
	if err := state.ReadJSON(delegationRuntimeAcceptancePath(request.WorkspaceKey, request.DelegationID), &existing); err == nil {
		if existing == receipt {
			return nil
		}
		if existing.DelegationID != receipt.DelegationID || existing.WorkspaceKey != receipt.WorkspaceKey || existing.RequestHash != receipt.RequestHash || existing.State != receipt.State || existing.SchemaVersion != receipt.SchemaVersion {
			return api.Reject("delegationRejected")
		}
		return nil
	} else if !store.IsNotFound(err) {
		return api.Reject("storageRejected")
	}
	return state.WriteJSON(delegationRuntimeAcceptancePath(request.WorkspaceKey, request.DelegationID), receipt)
}

func hasDelegationRuntimeAcceptance(state *store.Store, request DelegationRequest) bool {
	canonical, _ := auth.CanonicalJSON(request)
	receipt := delegationRuntimeAcceptance{
		SchemaVersion: 1,
		DelegationID:  request.DelegationID,
		WorkspaceKey:  request.WorkspaceKey,
		RequestHash:   RequestHash(canonical),
		State:         "runtimeAccepted",
	}
	var existing delegationRuntimeAcceptance
	if err := state.ReadJSON(delegationRuntimeAcceptancePath(request.WorkspaceKey, request.DelegationID), &existing); err == nil {
		return existing.DelegationID == receipt.DelegationID && existing.WorkspaceKey == receipt.WorkspaceKey && existing.RequestHash == receipt.RequestHash && existing.State == receipt.State && existing.SchemaVersion == receipt.SchemaVersion
	}
	return false
}
