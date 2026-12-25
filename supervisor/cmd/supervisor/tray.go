package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
)

type statusSnapshot struct {
	LifecycleEnabled bool `json:"lifecycleEnabled"`
	Workspaces       map[string]struct {
		BindingLabels struct {
			DisplayName           string `json:"displayName"`
			Enabled               bool   `json:"enabled"`
			InteractiveCompatible bool   `json:"interactiveCompatible"`
		} `json:"bindingLabels"`
		State         string         `json:"state"`
		LastErrorCode string         `json:"lastErrorCode"`
		Health        map[string]int `json:"health"`
		Roles         map[string]int `json:"roles"`

		Mailbox struct {
			Pending         int    `json:"pending"`
			PriorityPending int    `json:"priorityPending"`
			DeadLetter      int    `json:"deadLetter"`
			Delivered       int    `json:"delivered"`
			LastErrorCode   string `json:"lastErrorCode"`
		} `json:"mailbox"`
	} `json:"workspaces"`
}

func logsRoot(stateRoot string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(stateRoot))), "Logs", "Interstellar Supervisor")
}

func (d *desktopController) runTray(ctx context.Context, service *core.Service, stateRoot string, shutdown func()) error {
	logRoot := logsRoot(stateRoot)
	go d.reconnectCrew(ctx)
	presentation := func() tray.Presentation { return tray.Present(readTraySnapshot(ctx, service)) }
	actions := tray.Actions{
		OpenMember: func(key, role string, generation uint64) {
			if err := d.openCrewMember(ctx, key, role, generation); err != nil {
				tray.ShowDetails("Couldn’t open "+role, "Check the workspace and ZCode connection. "+api.ErrorCode(err))
			}
		},
		RemoveWorkspace: func(key string) {
			d.perform(ctx, func(ctx context.Context) (string, error) { return d.removeWorkspace(ctx, key) })
		},
		BindWorkspace: func() { d.perform(ctx, d.bindWorkspace) },
		TestCrew: func(key string) {
			d.perform(ctx, func(ctx context.Context) (string, error) { return d.checkCrew(ctx, key) })
		},
		StartCrew: func(key string) {
			d.perform(ctx, func(ctx context.Context) (string, error) { return d.startCrew(ctx, key) })
		},

		ShowSummary: func() {
			p := presentation()
			lines := []string{p.SummaryTitle, p.ProjectSummary, p.SessionSummary, p.MailSummary, p.LastError}
			if p.State == tray.StateIdle {
				lines = append(lines, "", "Waiting for a crew role to claim a session.")
			}
			tray.ShowDetails("Interstellar Supervisor", strings.Join(lines, "\n"))
		},
		ShowWorkspace: func(key string) {
			for _, row := range presentation().Workspaces {
				if row.Key == key {
					tray.ShowDetails(row.Title, strings.Join([]string{row.Readiness, row.Lifecycle, row.Compatibility, row.Mail, row.LastDelivery, row.LastError, d.crewSummary(key)}, "\n"))
					return
				}
			}
			tray.ShowDetails("Workspace status", "This workspace is no longer available.")
		},
		ShowMailbox: func() {
			p := presentation()
			lines := []string{p.MailSummary}
			for _, row := range p.Workspaces {
				if len(lines) >= 16 {
					lines = append(lines, "", "Use the gear menu for workspace details.")
					break
				}
				lines = append(lines, "", row.Title, row.Mail, row.LastDelivery)
			}
			tray.ShowDetails("Mailbox status", strings.Join(lines, "\n"))
		},
		OpenLogs: func() {
			if os.MkdirAll(logRoot, 0o700) == nil {
				_ = exec.Command("/usr/bin/open", logRoot).Run()
			}
		},
		CheckConnections: func() {
			_, err := service.Handle(ctx, api.Request{Method: "operator_check"})
			if err != nil {
				tray.ShowDetails("Check connections", "Check unavailable. "+api.ErrorCode(err))
				return
			}
			message := "Checking claimed sessions. Select the workspace to see the crew’s status."
			if presentation().State == tray.StateIdle {
				message = "No crew sessions are claimed. The supervisor is waiting for a role."
			}
			tray.ShowDetails("Check connections", message)
		},
		PauseRecovery: func() {
			service.Handle(ctx, api.Request{Method: "operator_pause", Params: json.RawMessage(`{"paused":true}`)})
		},
		ResumeRecovery: func() {
			service.Handle(ctx, api.Request{Method: "operator_pause", Params: json.RawMessage(`{"paused":false}`)})
		},
		Quit: shutdown,
	}
	snapshots := make(chan tray.Snapshot, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer close(snapshots)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			snapshot := readTraySnapshot(ctx, service)
			d.populateCrew(&snapshot, time.Now())
			if p := d.progress.Load(); p != nil {
				snapshot.Progress = *p
			}
			select {
			case snapshots <- snapshot:
			default:
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	runFinished := make(chan struct{})
	defer close(runFinished)
	go func() {
		select {
		case <-ctx.Done():
			tray.Quit()
		case <-runFinished:
		}
	}()
	return tray.Run(snapshots, actions)
}

func readTraySnapshot(ctx context.Context, service *core.Service) tray.Snapshot {
	result := tray.Snapshot{State: tray.StateStarting, Workspaces: []tray.WorkspaceSnapshot{}}
	data, err := service.Handle(ctx, api.Request{Method: "operator_status"})
	if err != nil {
		result.State = tray.StateOffline
		result.LastErrorCode = api.ErrorCode(err)
		return result
	}
	var status statusSnapshot
	if err := json.Unmarshal(data, &status); err != nil {
		result.State = tray.StateDegraded
		result.LastErrorCode = "invalidProtocolEnvelope"
		return result
	}
	if len(status.Workspaces) > 0 {
		result.State = tray.StateHealthy
	}
	idle := 0
	for key, workspace := range status.Workspaces {
		errorCode := workspace.LastErrorCode
		if errorCode == "" {
			errorCode = workspace.Mailbox.LastErrorCode
		}
		row := tray.WorkspaceSnapshot{
			Key: key, Label: workspace.BindingLabels.DisplayName,
			State: tray.StateStarting, Readiness: tray.ReadinessStarting,
			Lifecycle: tray.LifecycleStarting, Compatibility: tray.CompatibilityUnknown,
			PendingMail: workspace.Mailbox.Pending, PriorityMail: workspace.Mailbox.PriorityPending,
			DeadLetters: workspace.Mailbox.DeadLetter, Delivered: workspace.Mailbox.Delivered, LastErrorCode: errorCode,
			LastDeliveryResult: workspace.Mailbox.LastErrorCode,
		}
		healthy := workspace.State == "healthy" || workspace.State == "ready" || workspace.State == "running"
		if workspace.Health["recovering"] > 0 || workspace.Health["error"] > 0 || errorCode != "" {
			healthy = false
		}
		if workspace.BindingLabels.InteractiveCompatible {
			row.Compatibility = tray.CompatibilityCompatible
		}
		claims, hasRoster := workspace.Roles["total"]
		if (workspace.State == "starting" || workspace.State == "") && hasRoster && claims == 0 && workspace.Health["total"] == 0 &&
			workspace.BindingLabels.Enabled && workspace.BindingLabels.InteractiveCompatible && errorCode == "" {
			row.State = tray.StateIdle
			row.Readiness = tray.ReadinessIdle
			row.Lifecycle = tray.LifecycleRunning
			idle++
		} else if healthy && workspace.BindingLabels.Enabled && workspace.BindingLabels.InteractiveCompatible {
			row.State = tray.StateHealthy
			row.Readiness = tray.ReadinessReady
			row.Lifecycle = tray.LifecycleRunning
			row.Compatibility = tray.CompatibilityCompatible
		} else {
			if result.State == tray.StateHealthy {
				result.State = tray.StateStarting
			}
			switch workspace.State {
			case "degraded", "error", "failed", "stale", "unavailable", "offline", "stopped":
				row.State = tray.StateDegraded
			default:
				if healthy || errorCode != "" {
					row.State = tray.StateDegraded
				} else if workspace.State != "" && workspace.State != "starting" && workspace.State != "unloaded" && workspace.State != "unknown" {
					row.State = tray.StateDegraded
				}
			}
			if row.State == tray.StateDegraded {
				result.State = tray.StateDegraded
			}
			if !workspace.BindingLabels.InteractiveCompatible {
				row.Compatibility = tray.CompatibilityIncompatible
				row.Readiness = tray.ReadinessUnavailable
				if row.State == tray.StateStarting {
					row.State = tray.StateDegraded
					result.State = tray.StateDegraded
				}
			}
			if workspace.Health["recovering"] > 0 || workspace.Health["error"] > 0 {
				row.Readiness = tray.ReadinessRecovering
			}
		}
		if service.Paused() {
			row.Lifecycle = tray.LifecyclePaused
		} else if !status.LifecycleEnabled {
			row.Lifecycle = tray.LifecycleStopped
		}
		if errorCode != "" {
			result.LastErrorCode = errorCode
		}
		result.ReadySessions += workspace.Health["ready"]
		result.RecoveringSessions += workspace.Health["recovering"] + workspace.Health["error"]
		result.PendingMail += workspace.Mailbox.Pending + workspace.Mailbox.PriorityPending
		result.PriorityMail += workspace.Mailbox.PriorityPending
		result.Workspaces = append(result.Workspaces, row)
	}
	if idle > 0 && idle == len(status.Workspaces) {
		result.State = tray.StateIdle
	}
	if service.Paused() {
		result.State = tray.StatePaused
	}
	return result
}
