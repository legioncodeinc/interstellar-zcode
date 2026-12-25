package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func (d *desktopController) removeWorkspace(ctx context.Context, key string) (string, error) {
	actor, err := d.manager.Workspace(key)
	if err != nil {
		return "Cannot read the selected workspace.", err
	}
	b := actor.Binding()
	if !b.Enabled || b.UnmanagedAt != "" {
		return "The selected workspace is no longer managed.", nil
	}
	roster, mail := actor.Roster(), actor.MailboxStatus()
	pending := mail.Pending + mail.PriorityPending
	if pending > 0 || mail.DeadLetter > 0 {
		return fmt.Sprintf("%s remains managed.\n\n%d pending or in progress · %d failed\n\nCheck Mailbox Status and resolve these deliveries before removing the workspace.", b.DisplayName, pending, mail.DeadLetter), nil
	}
	details := fmt.Sprintf("%s\n%s\n\n%d enrolled roles · %d delivered · 0 pending\n\nStop recovery and revoke crew access for this workspace only. ZCode chats, files and message history stay intact. Receipts will be archived.\n\nUse Bind Workspace to restore management later.", b.DisplayName, b.Workspace.WorkspacePath, len(roster.Claims), mail.Delivered)
	if tray.Choose("Remove workspace from management?", details, "Remove from Management", nil) < 0 {
		return "", nil
	}
	return d.detachWorkspace(ctx, actor, b, roster.Generation)
}

func (d *desktopController) detachWorkspace(ctx context.Context, actor *workspace.Actor, b workspace.Binding, generation uint64) (string, error) {
	err := d.service.Detach(ctx, b.WorkspaceKey, func() error {
		if err := actor.Unmanage(b, generation); err != nil {
			return err
		}
		d.engine.DisableWorkspace(b.WorkspaceKey)
		return nil
	})
	if err != nil {
		if actor.Binding().UnmanagedAt != "" {
			return b.DisplayName + " was removed. The previous connection did not close cleanly. Check Logs.", nil
		}
		if errors.Is(err, workspace.ErrMessageConflict) || api.ErrorCode(err) == "workspaceBusy" {
			return "This workspace is still managed. A delivery or another operation is in progress. Check Mailbox Status before trying again.", nil
		}
		return "Removal stopped. Check the workspace and its mailbox.", err
	}
	return b.DisplayName + " is no longer managed. Its chats and files are unchanged. Choose Bind Workspace to restore it.", nil
}

// Rebinding is a separate, prompt-free operation. Never fall through to new
// workspace verification after a stale host, missing session or rejected role.
func (d *desktopController) rebindWorkspace(ctx context.Context, b workspace.Binding, verified nativeprotocol.WorkspaceBinding) (string, error) {
	key, err := desktopWorkspaceKey(verified)
	if err != nil || key != b.WorkspaceKey || b.Workspace.WorkspacePath != verified.WorkspacePath || b.Workspace.WorkspaceKey != verified.WorkspaceKey || b.UnmanagedAt == "" || b.Enabled || !b.InteractiveCompatible {
		return "The saved workspace does not match the verified ZCode project.", api.Reject("workspaceScopeRejected")
	}
	actor, err := d.manager.Workspace(key)
	if err != nil || actor.Binding() != b {
		return "The saved binding has changed.", api.Reject("staleGeneration")
	}
	roster := actor.Roster()
	details := fmt.Sprintf("%s\n%s\n\nRestore management and crew access for %d existing roles after checking the saved project and conversations. Your saved model and history will be kept. No new tasks or prompts.", b.DisplayName, verified.WorkspacePath, len(roster.Claims))
	if tray.Choose("Rebind workspace?", details, "Rebind Workspace", nil) < 0 {
		return "", nil
	}
	if !d.bridge.Connected() {
		return "Open ZCode and check the extension connection before rebinding.", api.Reject("desktopDisconnected")
	}
	members := make([]crewMember, 0, len(roster.Claims))
	for _, c := range roster.Claims {
		m, err := d.member(key, c.Role)
		_, owned := uniqueClaim(roster, c.Role)
		if err != nil || !owned || m.Session != c.SessionID || m.Generation != c.ClaimGeneration || c.ConnectionGeneration != b.ConnectionGeneration {
			return c.Role + " has a stale or missing registration. The workspace remains unmanaged.", api.Reject("staleClaim")
		}
		p, ok := d.engine.Principal(m.Principal)
		if !ok || p.State == auth.PrincipalRevoked || p.WorkspaceKey != key || p.SessionID != m.Session || string(p.Role) != m.Role {
			return c.Role + " cannot be verified. The workspace remains unmanaged.", api.Reject("principalProofRejected")
		}
		id, err := nativeprotocol.NewInputID()
		if err != nil {
			return "Cannot start a read-only session check.", err
		}
		probe, cancel := context.WithTimeout(ctx, 8*time.Second)
		result, err := d.bridge.Call(probe, ipc.DesktopRequest{Action: "inspect", Path: verified.WorkspacePath, SessionID: m.Session, RequestID: id})
		cancel()
		if err != nil || result.SessionID != m.Session || result.State != "idle" {
			return c.Role + " is busy or unavailable in ZCode. The workspace remains unmanaged. Check the original chat and try again when idle.", nil
		}
		members = append(members, m)
	}
	if err := d.restoreWorkspace(actor, b, roster.Generation); err != nil {
		return "Could not restore the saved workspace.", err
	}
	for _, m := range members {
		if _, err := d.crewCall(ctx, key, m, "role_list", map[string]any{}); err != nil {
			_, undo := d.detachWorkspace(ctx, actor, actor.Binding(), roster.Generation)
			if undo != nil || actor.Binding().Enabled {
				return "Rebound, but " + m.Role + " could not authenticate. Check Workspace Status before routing.", err
			}
			return m.Role + " could not authenticate. The workspace remains unmanaged.", err
		}
	}
	if d.service.LifecycleEnabled() {
		_, _ = d.service.Handle(ctx, api.Request{Method: "operator_check"})
	}
	return fmt.Sprintf("%s is managed again. Restored %d roles without creating any tasks or sending prompts.", b.DisplayName, len(members)), nil
}

func (d *desktopController) restoreWorkspace(actor *workspace.Actor, b workspace.Binding, generation uint64) error {
	return registerPrepared(d.service, d.state, d.manager, d.engine, d.config, b, d.bridge, func() error {
		if err := actor.Rebind(b, generation); err != nil {
			return err
		}
		d.engine.EnableWorkspace(b.WorkspaceKey)
		return nil
	})
}
