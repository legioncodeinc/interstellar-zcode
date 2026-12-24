package bootstrap

import (
	"context"
	"regexp"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

const activationFreshness = 5 * time.Minute

var activationSessionPattern = regexp.MustCompile(`^sess_[A-Za-z0-9_-]{1,160}$`)

type HostRecord struct {
	SchemaVersion     int       `json:"schemaVersion"`
	WorkspaceKey      string    `json:"workspaceKey"`
	SessionID         string    `json:"sessionId"`
	Role              string    `json:"role"`
	ClaimGeneration   uint64    `json:"claimGeneration"`
	CWD               string    `json:"cwd"`
	WorkspacePathHash string    `json:"workspacePathHash"`
	ObservedAt        time.Time `json:"observedAt"`
	RecordedAt        time.Time `json:"recordedAt"`
}

func activationPath(workspaceKey, sessionID string) string {
	return "projects/" + workspaceKey + "/activations/" + sessionID + ".json"
}

func Record(state *store.Store, workspaceKey string) func(context.Context, HostRecord) error {
	return func(ctx context.Context, record HostRecord) error {
		if state == nil || ctx.Err() != nil || setup.ValidateWorkspaceKey(workspaceKey) != nil || record.SchemaVersion != 1 || record.WorkspaceKey != workspaceKey || !activationSessionPattern.MatchString(record.SessionID) || !workspace.ValidRole(record.Role) || record.ClaimGeneration == 0 || record.CWD == "" || record.ObservedAt.IsZero() {
			return api.Reject("principalProofRejected")
		}
		var binding workspace.Binding
		if err := state.ReadJSON("projects/"+workspaceKey+"/binding.json", &binding); err != nil || binding.WorkspaceKey != workspaceKey {
			return api.Reject("principalProofRejected")
		}
		if record.CWD != binding.Workspace.WorkspacePath || record.WorkspacePathHash != binding.WorkspacePathHash || record.WorkspacePathHash != workspace.HashString(record.CWD) {
			return api.Reject("principalProofRejected")
		}
		roster, err := readDelegationRoster(state, workspaceKey)
		expectedGeneration := roster.Generation + 1
		for _, claim := range roster.Claims {
			if claim.SessionID == record.SessionID && claim.Role == record.Role && (claim.State == "owned" || claim.State == "starting") {
				expectedGeneration = claim.ClaimGeneration
				break
			}
		}
		if err != nil || record.ClaimGeneration != expectedGeneration {
			return api.Reject("staleClaim")
		}
		if record.Role == "COOP" {
			evidence := workspace.ClaimEvidence{WorkspaceKey: workspaceKey, SessionID: record.SessionID, Role: record.Role, ClaimGeneration: record.ClaimGeneration, ConnectionGeneration: binding.ConnectionGeneration, ObservedAt: record.ObservedAt}
			if err := verifyDelegatedClaim(state, roster, evidence); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		observed := record.ObservedAt.UTC()
		if observed.After(now.Add(activationFreshness)) || now.Sub(observed) > activationFreshness {
			return api.Reject("staleObservation")
		}
		record.ObservedAt = observed
		record.RecordedAt = now
		if err := state.WriteJSON(activationPath(workspaceKey, record.SessionID), record); err != nil {
			return api.Reject("storageRejected")
		}
		return nil
	}
}

func Verify(state *store.Store, workspaceKey string) func(context.Context, workspace.ClaimEvidence) error {
	return func(ctx context.Context, evidence workspace.ClaimEvidence) error {
		if state == nil || ctx.Err() != nil || setup.ValidateWorkspaceKey(workspaceKey) != nil || evidence.WorkspaceKey != workspaceKey || !activationSessionPattern.MatchString(evidence.SessionID) || !workspace.ValidRole(evidence.Role) || evidence.ClaimGeneration == 0 || evidence.ObservedAt.IsZero() {
			return api.Reject("principalProofRejected")
		}
		var binding workspace.Binding
		if err := state.ReadJSON("projects/"+workspaceKey+"/binding.json", &binding); err != nil || binding.WorkspaceKey != workspaceKey || !binding.Enabled || evidence.ConnectionGeneration != binding.ConnectionGeneration {
			return api.Reject("staleObservation")
		}
		roster, err := readDelegationRoster(state, workspaceKey)
		expectedGeneration := roster.Generation + 1
		for _, claim := range roster.Claims {
			if claim.SessionID == evidence.SessionID && claim.Role == evidence.Role && (claim.State == "owned" || claim.State == "starting") {
				expectedGeneration = claim.ClaimGeneration
				break
			}
		}
		if err != nil || evidence.ClaimGeneration != expectedGeneration {
			return api.Reject("staleClaim")
		}
		if evidence.Role == "COOP" {
			if err := verifyDelegatedClaim(state, roster, evidence); err != nil {
				return err
			}
		}
		var record HostRecord
		if err := state.ReadJSON(activationPath(workspaceKey, evidence.SessionID), &record); err != nil {
			return api.Reject("principalProofRequired")
		}
		observed := evidence.ObservedAt.UTC()
		if record.SchemaVersion != 1 || record.WorkspaceKey != workspaceKey || record.SessionID != evidence.SessionID || record.Role != evidence.Role || record.ClaimGeneration != evidence.ClaimGeneration || record.CWD != binding.Workspace.WorkspacePath || record.WorkspacePathHash != binding.WorkspacePathHash || record.WorkspacePathHash != workspace.HashString(record.CWD) || record.ObservedAt.IsZero() || record.RecordedAt.IsZero() || observed.Before(record.ObservedAt) || observed.Sub(record.ObservedAt) > activationFreshness || observed.Before(record.RecordedAt) || observed.Sub(record.RecordedAt) > activationFreshness {
			return api.Reject("staleObservation")
		}
		return nil
	}
}
