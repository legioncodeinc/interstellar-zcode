package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/getlantern/systray"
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
			LastErrorCode   string `json:"lastErrorCode"`
		} `json:"mailbox"`
	} `json:"workspaces"`
}

func logsRoot(stateRoot string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(stateRoot))), "Logs", "Interstellar Supervisor")
}

func runTray(ctx context.Context, service *core.Service, stateRoot string, shutdown func()) error {
	logRoot := logsRoot(stateRoot)
	actions := tray.Actions{
		ShowSummary: func() {
			result, _ := service.Handle(ctx, api.Request{Method: "operator_status"})
			fmt.Println(string(result))
		},
		ShowWorkspace: func(key string) {
			result, _ := service.Handle(ctx, api.Request{Method: "workspace_status", WorkspaceKey: key})
			fmt.Println(string(result))
		},
		ShowMailbox: func() {
			result, _ := service.Handle(ctx, api.Request{Method: "operator_status"})
			fmt.Println(string(result))
		},
		OpenLogs: func() {
			if os.MkdirAll(logRoot, 0o700) == nil {
				_ = exec.Command("open", logRoot).Start()
			}
		},
		CheckConnections: func() { go service.Handle(ctx, api.Request{Method: "operator_check"}) },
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
			systray.Quit()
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
			DeadLetters: workspace.Mailbox.DeadLetter, LastErrorCode: errorCode,
			LastDeliveryResult: errorCode,
		}
		healthy := workspace.State == "healthy" || workspace.State == "ready" || workspace.State == "running"
		if workspace.Health["recovering"] > 0 || workspace.Health["error"] > 0 || errorCode != "" {
			healthy = false
		}
		if healthy && workspace.BindingLabels.Enabled && workspace.BindingLabels.InteractiveCompatible {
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
		if errorCode != "" {
			result.LastErrorCode = errorCode
		}
		result.ReadySessions += workspace.Health["ready"]
		result.RecoveringSessions += workspace.Health["recovering"] + workspace.Health["error"]
		result.PendingMail += workspace.Mailbox.Pending + workspace.Mailbox.PriorityPending
		result.PriorityMail += workspace.Mailbox.PriorityPending
		result.Workspaces = append(result.Workspaces, row)
	}
	if service.Paused() {
		result.State = tray.StatePaused
	}
	return result
}
