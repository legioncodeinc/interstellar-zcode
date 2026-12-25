package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestManagementLifecycleSurvivesSupervisorRestart(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	open := func() *desktopController {
		s := core.NewService(nil)
		t.Cleanup(func() { _ = s.Close(ctx) })
		cfg := setup.DefaultConfig()
		state, m, engine, err := registerWorkspaces(s, root, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		return &desktopController{service: s, state: state, manager: m, engine: engine, config: cfg}
	}
	d := open()
	bind := func() *workspace.Actor {
		work := t.TempDir()
		b, err := d.manager.Bind(workspace.BindInput{Identity: workspace.IdentityInput{SourceServerID: nativeSourceServer, WorkspacePath: work}, WorkspacePath: work, HostWorkspaceKey: "fixture", DisplayName: "same name"})
		if err != nil {
			t.Fatal(err)
		}
		a, err := d.manager.Workspace(b.WorkspaceKey)
		if err != nil {
			t.Fatal(err)
		}
		b, err = a.Enable(workspace.ActivationEvidence{InteractiveCompatible: true, TrustPassed: true, LifecyclePassed: true, BidirectionalHistoryPassed: true, ConnectionGeneration: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err = registerOne(d.service, d.state, d.manager, d.engine, d.config, b, nil); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a, other := bind(), bind()
	key := a.Binding().WorkspaceKey
	check := func(want bool) {
		raw, err := d.service.Handle(ctx, api.Request{Method: "operator_status"})
		if err != nil {
			t.Fatal(err)
		}
		var status statusSnapshot
		if err = json.Unmarshal(raw, &status); err != nil {
			t.Fatal(err)
		}
		if _, ok := status.Workspaces[key]; ok != want {
			t.Fatal("wrong management state")
		}
		if _, ok := status.Workspaces[other.Binding().WorkspaceKey]; !ok {
			t.Fatal("lost other project")
		}
	}
	check(true)
	if _, err := d.detachWorkspace(ctx, a, a.Binding(), a.Roster().Generation); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := d.service.Close(ctx); err != nil {
		t.Fatal(err)
	}
	d = open()
	check(false)
	a, err := d.manager.Workspace(key)
	if err != nil {
		t.Fatal(err)
	}
	off := a.Binding()
	if _, err = d.rebindWorkspace(ctx, off, nativeprotocol.WorkspaceBinding{WorkspacePath: off.Workspace.WorkspacePath, WorkspaceKey: "wrong"}); err == nil {
		t.Fatal("accepted wrong project")
	}
	check(false)
	if err = d.restoreWorkspace(a, off, a.Roster().Generation); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err = d.service.Close(ctx); err != nil {
		t.Fatal(err)
	}
	d = open()
	check(true)
}
