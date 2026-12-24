package main

import (
	"context"
	"fmt"
	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
	"sort"
	"time"
)

func relativeAge(age time.Duration) string {
	switch {
	case age < 5*time.Second:
		return "Just now"
	case age < time.Minute:
		return fmt.Sprintf("%ds ago", age/time.Second)
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", age/time.Minute)
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh ago", age/time.Hour)
	default:
		return fmt.Sprintf("%dd ago", age/(24*time.Hour))
	}
}

func uniqueClaim(roster workspace.Roster, role string) (workspace.Claim, bool) {
	var match workspace.Claim
	for _, c := range roster.Claims {
		if c.Role != role {
			continue
		}
		if match.Role != "" || c.State != "owned" {
			return workspace.Claim{}, false
		}
		match = c
	}
	return match, match.SessionID != "" && match.ClaimGeneration > 0
}

func panelMembers(roster workspace.Roster, health workspace.Health, w *tray.WorkspaceSnapshot) {
	states := make(map[string]string)
	for _, s := range health.Sessions {
		states[s.SessionID] = s.State
	}
	for _, r := range auth.Roles() {
		role := string(r)
		m := tray.Member{Role: role, State: "unclaimed"}
		if claim, ok := uniqueClaim(roster, role); ok {
			m.Owned = true
			m.Generation = claim.ClaimGeneration
			m.State = states[claim.SessionID]
			if m.State == "" {
				m.State = "starting"
			}
			w.Owned++
			switch m.State {
			case "ready":
				w.Ready++
			case "recovering":
				w.Recovering++
			}
		}
		w.Crew = append(w.Crew, m)
	}
}

func (d *desktopController) populateCrew(s *tray.Snapshot, now time.Time) {
	s.Connected = d.bridge.Connected()
	s.Working = d.busy.Load() || s.PendingMail > 0
	for i := range s.Workspaces {
		w := &s.Workspaces[i]
		actor, err := d.manager.Workspace(w.Key)
		if err != nil {
			continue
		}
		panelMembers(actor.Roster(), actor.Health(), w)
		for _, h := range actor.RecentHandoffs() {
			w.Recent = append(w.Recent, tray.Handoff{From: h.From, To: h.To, Age: relativeAge(now.Sub(h.At))})
		}
	}
	sort.Slice(s.Workspaces, func(i, j int) bool {
		a, b := s.Workspaces[i], s.Workspaces[j]
		if a.Owned != b.Owned {
			return a.Owned > b.Owned
		}
		if a.Label == b.Label {
			return a.Key < b.Key
		}
		return a.Label < b.Label
	})
}

// Re-resolve on click. A changed enrollment invalidates the button. Never
// infer a conversation by title, open another workspace, create or send.
func (d *desktopController) openCrewMember(parent context.Context, key, role string, generation uint64) error {
	if !auth.Role(role).Valid() || generation == 0 {
		return api.Reject("invalidArguments")
	}
	actor, err := d.manager.Workspace(key)
	if err != nil {
		return err
	}
	b := actor.Binding()
	if b.WorkspaceKey != key || !b.Enabled || !b.InteractiveCompatible {
		return api.Reject("workspaceUnavailable")
	}
	member, err := d.member(key, role)
	if err != nil {
		return err
	}
	claim, ok := uniqueClaim(actor.Roster(), role)
	if !ok || claim.ClaimGeneration != generation || member.Generation != generation || member.Session != claim.SessionID {
		return api.Reject("staleClaim")
	}
	id, err := nativeprotocol.NewInputID()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	out, err := d.bridge.Call(ctx, ipc.DesktopRequest{Action: "open", Path: b.Workspace.WorkspacePath, SessionID: member.Session, RequestID: id})
	if err != nil {
		return err
	}
	if out.State != "opened" || out.SessionID != member.Session {
		return api.Reject("desktop-mismatch")
	}
	return nil
}
