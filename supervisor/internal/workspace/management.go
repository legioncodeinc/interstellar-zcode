package workspace

import (
	"encoding/json"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

// Unmanage preserves the verified binding and roster for a deliberate rebind.
// The binding is the commit point. No delivery, receipt or identity is deleted.
func (a *Actor) Unmanage(expected Binding, rosterGeneration uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.binding
	if b != expected || a.roster.Generation != rosterGeneration {
		return ErrStaleGeneration
	}
	if !b.Enabled || !b.InteractiveCompatible || b.UnmanagedAt != "" {
		return ErrWorkspaceDisabled
	}
	for _, m := range a.messages {
		if activeState(m.State) || m.State == DeadLetter {
			return ErrMessageConflict
		}
	}
	dir := "projects/" + b.WorkspaceKey + "/"
	rows, err := a.store.List(dir + "receipts")
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	receipts := make(map[string]json.RawMessage)
	for _, row := range rows {
		if row.Directory {
			continue
		}
		var raw json.RawMessage
		if err := a.store.ReadJSON(dir+"receipts/"+row.Name, &raw); err != nil {
			return err
		}
		receipts[row.Name] = raw
	}
	now := a.now().UTC()
	b.Enabled = false
	b.UnmanagedAt = now.Format(time.RFC3339Nano)
	b.UpdatedAt = b.UnmanagedAt
	archive := struct {
		WorkspaceKey string                     `json:"workspaceKey"`
		ArchivedAt   string                     `json:"archivedAt"`
		Generation   uint64                     `json:"rosterGeneration"`
		Receipts     map[string]json.RawMessage `json:"receipts"`
	}{b.WorkspaceKey, b.UnmanagedAt, rosterGeneration, receipts}
	if err := a.store.WriteJSON(dir+"management/"+now.Format("20060102T150405.000000000Z")+".json", archive); err != nil {
		return err
	}
	if err := a.store.WriteJSON(bindingPath(b.WorkspaceKey), b); err != nil {
		return err
	}
	a.binding = b
	a.recordEventLocked("workspaceUnmanaged", "", b.ConnectionGeneration, EventDetails{})
	return nil
}

// Rebind is only called after the operator selected the previously verified
// project and Desktop independently matched the saved workspace and sessions.
func (a *Actor) Rebind(expected Binding, rosterGeneration uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.binding
	if b != expected || a.roster.Generation != rosterGeneration {
		return ErrStaleGeneration
	}
	if b.UnmanagedAt == "" || b.Enabled || !b.InteractiveCompatible {
		return ErrWorkspaceVerification
	}
	b.UnmanagedAt = ""
	b.Enabled = true
	b.UpdatedAt = a.now().UTC().Format(time.RFC3339Nano)
	if err := a.store.WriteJSON(bindingPath(b.WorkspaceKey), b); err != nil {
		return err
	}
	a.binding = b
	a.recordEventLocked("workspaceRebound", "", b.ConnectionGeneration, EventDetails{})
	return nil
}
