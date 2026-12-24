package main

import (
	"context"
	"encoding/json"
	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
	"testing"
)

type trayTestBackend struct{ snapshot json.RawMessage }

func (b trayTestBackend) Dispatch(context.Context, api.Request) (json.RawMessage, error) {
	return nil, api.Reject("methodUnknown")
}
func (b trayTestBackend) Snapshot(context.Context) (json.RawMessage, error) { return b.snapshot, nil }
func (b trayTestBackend) Close(context.Context) error                       { return nil }

func TestTrayShowsVerifiedIdleWorkspaceAndPausedRecovery(t *testing.T) {
	data := json.RawMessage(`{"bindingLabels":{"displayName":"Example","enabled":true,"interactiveCompatible":true},"state":"starting","health":{"total":0},"roles":{"total":0}}`)
	service := core.NewService(nil)
	service.SetLifecycle(true, 0)
	if err := service.Register("ws1_0123456789abcdef0123", trayTestBackend{snapshot: data}); err != nil {
		t.Fatal(err)
	}
	for _, paused := range []bool{false, true, false} {
		service.SetPaused(paused)
		p := tray.Present(readTraySnapshot(context.Background(), service))
		state, lifecycle := tray.StateIdle, "Lifecycle: Running"
		if paused {
			state, lifecycle = tray.StatePaused, "Lifecycle: Paused"
		}
		if p.State != state || len(p.Workspaces) != 1 || p.Workspaces[0].Lifecycle != lifecycle ||
			p.Workspaces[0].Compatibility != "Interactive: Compatible" || p.Workspaces[0].Readiness != "Readiness: Waiting for a crew role" {
			t.Fatalf("unexpected idle projection: %+v", p)
		}
	}
}

func TestTrayProjectionUsesActualHealthAndUnknownIsNotHealthy(t *testing.T) {
	tests := []struct {
		name, healthState, errorCode string
		want                         tray.State
		readiness                    tray.Readiness
	}{
		{name: "healthy", healthState: "healthy", want: tray.StateHealthy, readiness: tray.ReadinessReady},
		{name: "unknown", healthState: "vendor-future-state", want: tray.StateDegraded, readiness: tray.ReadinessStarting},
		{name: "missing", healthState: "", want: tray.StateStarting, readiness: tray.ReadinessStarting},
		{name: "failed", healthState: "failed", errorCode: "connectionTimeout", want: tray.StateDegraded, readiness: tray.ReadinessStarting},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inner, _ := api.JSON(map[string]any{"bindingLabels": map[string]any{"displayName": "Local", "enabled": true, "interactiveCompatible": true}, "state": test.healthState, "lastErrorCode": test.errorCode, "health": map[string]int{"total": 1, "ready": 1}, "mailbox": map[string]int{"pending": 1, "priorityPending": 2, "deadLetter": 3}})
			service := core.NewService(nil)
			if err := service.Register("ws1_0123456789abcdef0123", trayTestBackend{snapshot: inner}); err != nil {
				t.Fatal(err)
			}
			snapshot := readTraySnapshot(context.Background(), service)
			if snapshot.State != test.want {
				t.Fatalf("overall state = %q, want %q", snapshot.State, test.want)
			}
			if len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].State != test.want {
				t.Fatalf("workspace snapshot = %#v", snapshot.Workspaces)
			}
			if snapshot.Workspaces[0].Readiness != test.readiness {
				t.Fatalf("readiness = %q", snapshot.Workspaces[0].Readiness)
			}
			if snapshot.LastErrorCode != test.errorCode || snapshot.Workspaces[0].LastErrorCode != test.errorCode {
				t.Fatalf("last error was lost: %#v", snapshot)
			}
			presentation := tray.Present(snapshot)
			if test.errorCode != "" && presentation.Workspaces[0].LastError != "Last error: "+test.errorCode {
				t.Fatalf("presentation lost error: %#v", presentation)
			}
		})
	}
}
