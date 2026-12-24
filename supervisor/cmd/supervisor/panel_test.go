package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestPanelUsesOwnedSessionHealthInVisualOrder(t *testing.T) {
	roles := strings.Fields("TARS KIPP CASE LADY MOON OWEL COOP MURPH RANGER BRAND")
	var roster workspace.Roster
	var health workspace.Health
	for i := 9; i >= 0; i-- {
		id := fmt.Sprintf("private_task_%d", i)
		roster.Claims = append(roster.Claims, workspace.Claim{Role: roles[i], SessionID: id, ClaimGeneration: uint64(i + 1), State: "owned"})
		state := "ready"
		if i == 4 {
			state = "recovering"
		}
		health.Sessions = append(health.Sessions, workspace.SessionHealth{SessionID: id, State: state})
	}
	health.Sessions = append(health.Sessions, workspace.SessionHealth{SessionID: "private_stale", State: "ready"})
	var w tray.WorkspaceSnapshot
	panelMembers(roster, health, &w)
	if w.Owned != 10 || w.Ready != 9 || w.Recovering != 1 || len(w.Crew) != 10 {
		t.Fatalf("%+v", w)
	}
	for i, m := range w.Crew {
		if m.Role != roles[i] || !m.Owned || m.Generation != uint64(i+1) {
			t.Fatalf("%+v", m)
		}
	}
	encoded, _ := json.Marshal(w)
	if strings.Contains(string(encoded), "private_") {
		t.Fatal("session metadata exposed")
	}
	roster.Claims = append(roster.Claims, workspace.Claim{Role: "KIPP", State: "ambiguous"})
	if _, ok := uniqueClaim(roster, "KIPP"); ok {
		t.Fatal("ambiguous role action enabled")
	}
	roster.Claims[9].State = "released"
	if _, ok := uniqueClaim(roster, "TARS"); ok {
		t.Fatal("released role action enabled")
	}
}

func TestRelativeHandoffAge(t *testing.T) {
	for elapsed, want := range map[time.Duration]string{-time.Second: "Just now", 4 * time.Second: "Just now", 12 * time.Second: "12s ago", 90 * time.Second: "1m ago", 2 * time.Hour: "2h ago", 25 * time.Hour: "1d ago"} {
		if got := relativeAge(elapsed); got != want {
			t.Fatalf("age %v = %s", elapsed, got)
		}
	}
}
