package tray

import (
	"strings"
	"testing"
	"time"
)

func TestPresentSummaryAndWorkspaces(t *testing.T) {
	p := Present(Snapshot{
		State:              StatePaused,
		ReadySessions:      6,
		RecoveringSessions: 1,
		PendingMail:        4,
		PriorityMail:       1,
		LastErrorCode:      "connectionTimeout",
		Workspaces: []WorkspaceSnapshot{
			{
				Key:                "ws1_abc",
				Label:              "Workspace A",
				State:              StateHealthy,
				Readiness:          ReadinessReady,
				Lifecycle:          LifecycleRunning,
				Compatibility:      CompatibilityCompatible,
				PendingMail:        3,
				PriorityMail:       1,
				DeadLetters:        2,
				OldestPending:      90 * time.Second,
				LastDeliveryResult: "retryScheduled",
			},
			{Key: "ws2_def", Label: "Workspace B", State: StateOffline},
		},
	})

	if p.State != StatePaused || p.SummaryTitle != "Supervisor: Paused" {
		t.Fatalf("unexpected state presentation: %#v", p)
	}
	if p.Tooltip != "Interstellar Supervisor: Paused" {
		t.Fatalf("unexpected tooltip: %q", p.Tooltip)
	}
	if p.ProjectSummary != "Projects: 1 active" {
		t.Fatalf("unexpected project summary: %q", p.ProjectSummary)
	}
	if p.SessionSummary != "Sessions: 6 ready, 1 recovering" {
		t.Fatalf("unexpected session summary: %q", p.SessionSummary)
	}
	if p.MailSummary != "Mail: 4 pending, 1 priority" {
		t.Fatalf("unexpected mail summary: %q", p.MailSummary)
	}
	if p.LastError != "Last error: connectionTimeout" {
		t.Fatalf("unexpected error summary: %q", p.LastError)
	}
	if p.PauseTitle != "Resume lifecycle recovery" || p.PauseTooltip != "Resume future lifecycle probes and wakes" {
		t.Fatalf("unexpected pause action: %q, %q", p.PauseTitle, p.PauseTooltip)
	}
	if len(p.Workspaces) != 2 {
		t.Fatalf("got %d workspaces, want 2", len(p.Workspaces))
	}
	w := p.Workspaces[0]
	if w.Key != "ws1_abc" || w.Title != "Workspace A: Healthy" {
		t.Fatalf("unexpected workspace identity: %#v", w)
	}
	if w.Readiness != "Readiness: Ready" || w.Lifecycle != "Lifecycle: Running" {
		t.Fatalf("unexpected workspace status: %#v", w)
	}
	if w.Compatibility != "Interactive: Compatible" {
		t.Fatalf("unexpected compatibility: %q", w.Compatibility)
	}
	if w.Mail != "Mail: 3 pending, 1 priority, 2 dead letters" {
		t.Fatalf("unexpected workspace mail: %q", w.Mail)
	}
	if w.OldestPending != "Oldest pending: 1m30s" {
		t.Fatalf("unexpected pending age: %q", w.OldestPending)
	}
	if w.LastDelivery != "Last delivery: retryScheduled" {
		t.Fatalf("unexpected last delivery: %q", w.LastDelivery)
	}
}

func TestPresentBoundsAndRejectsArbitraryDiagnosticText(t *testing.T) {
	p := Present(Snapshot{
		State:              State("not-a-state"),
		ReadySessions:      -1,
		RecoveringSessions: -2,
		PendingMail:        -3,
		PriorityMail:       -4,
		LastErrorCode:      "secret body\nwith text",
		Workspaces: []WorkspaceSnapshot{{
			Label:              "  Workspace\nname  ",
			State:              State("bad"),
			Readiness:          Readiness("raw Readout"),
			Lifecycle:          Lifecycle("private detail"),
			Compatibility:      Compatibility("maybe"),
			PendingMail:        -5,
			OldestPending:      -time.Second,
			LastDeliveryResult: "raw delivery body",
		}},
	})
	if p.State != StateStarting || p.SummaryTitle != "Supervisor: Starting" {
		t.Fatalf("unknown state must not look healthy: %#v", p)
	}
	if p.SessionSummary != "Sessions: 0 ready, 0 recovering" || p.MailSummary != "Mail: 0 pending, 0 priority" {
		t.Fatalf("negative counts were not bounded: %#v", p)
	}
	if p.LastError != "Last error: invalidErrorCode" {
		t.Fatalf("arbitrary error text was not rejected: %q", p.LastError)
	}
	w := p.Workspaces[0]
	if w.Title != "Workspace name: Starting" {
		t.Fatalf("label was not normalized: %q", w.Title)
	}
	if w.Readiness != "Readiness: Unknown" || w.Lifecycle != "Lifecycle: Unknown" || w.Compatibility != "Interactive: Unknown" {
		t.Fatalf("unknown metadata was not normalized: %#v", w)
	}
	if w.Mail != "Mail: 0 pending, 0 priority, 0 dead letters" || w.OldestPending != "Oldest pending: none" {
		t.Fatalf("workspace counts were not bounded: %#v", w)
	}
	if w.LastDelivery != "Last delivery: invalidErrorCode" {
		t.Fatalf("arbitrary delivery text was not rejected: %q", w.LastDelivery)
	}
}

func TestPresentBoundsWorkspaceListAndText(t *testing.T) {
	workspaces := make([]WorkspaceSnapshot, maxWorkspaces+1)
	for i := range workspaces {
		workspaces[i] = WorkspaceSnapshot{Label: strings.Repeat("x", maxLabelRunes+20), State: StateHealthy}
	}
	p := Present(Snapshot{State: StateDegraded, Workspaces: workspaces})
	if len(p.Workspaces) != maxWorkspaces || p.OmittedWorkspaceCount != 1 {
		t.Fatalf("workspace bounds not applied: shown=%d omitted=%d", len(p.Workspaces), p.OmittedWorkspaceCount)
	}
	if got := len([]rune(p.Workspaces[0].Title)); got > maxLabelRunes+len(": Healthy") {
		t.Fatalf("workspace title exceeds bound: %d", got)
	}
}

func TestSnapshotCloneDeepCopiesWorkspaces(t *testing.T) {
	original := Snapshot{Workspaces: []WorkspaceSnapshot{{Key: "ws1", Label: "Before"}}}
	clone := original.Clone()
	clone.Workspaces[0].Label = "After"
	if original.Workspaces[0].Label != "Before" {
		t.Fatal("clone shares workspace storage with source")
	}
}

func TestTrayReportsDeliveredCountWithoutInferringLastResult(t *testing.T) {
	p := Present(Snapshot{Workspaces: []WorkspaceSnapshot{{Label: "Test", Delivered: 6, LastErrorCode: "timeout"}}})
	if got := p.Workspaces[0]; got.LastDelivery != "Delivered: 6" || got.LastError != "Last error: timeout" {
		t.Fatalf("unexpected mailbox detail: %+v", got)
	}
}
