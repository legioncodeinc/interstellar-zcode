package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type desktopController struct {
	bridge   *ipc.Desktop
	service  *core.Service
	state    *store.Store
	manager  *workspace.Manager
	engine   *auth.Engine
	config   setup.Config
	busy     atomic.Bool
	progress atomic.Pointer[string]
}

func (d *desktopController) perform(parent context.Context, action func(context.Context) (string, error)) {
	if !d.busy.CompareAndSwap(false, true) {
		tray.ShowDetails("Interstellar Supervisor", "Another setup is in progress.")
		return
	}
	defer d.busy.Store(false)
	ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
	defer cancel()
	result, err := action(ctx)
	if err != nil {
		code := api.ErrorCode(err)
		var native *nativeprotocol.Error
		if errors.As(err, &native) {
			code = native.Code
		}
		tray.ShowDetails("Setup stopped", result+"\n"+code+"\nCheck the project before trying again. No prompt was replayed.")
	} else if result != "" {
		tray.ShowDetails("Interstellar Supervisor", result)
	}
}
func (d *desktopController) packageFor(key string) (durableHostPackage, error) {
	var pack durableHostPackage
	if key != "" {
		err := d.state.ReadJSON("projects/"+key+"/host.json", &pack)
		return pack, err
	}
	base := filepath.Join(filepath.Dir(d.state.Root()), "approval")
	return durableHostPackage{d.config.ZCode.CLICommand, filepath.Join(base, "approval.json"), filepath.Join(base, "zcode-package.json")}, nil
}
func desktopConnection(ctx context.Context, pack durableHostPackage, b nativeprotocol.WorkspaceBinding) (*nativeprotocol.Connection, error) {
	a, err := nativeprotocol.LoadPackageApproval(pack.PackageApprovalPath)
	if err != nil {
		return nil, err
	}
	return nativeprotocol.Connect(ctx, nativeprotocol.ConnectConfig{ExecutablePath: pack.ExecutablePath, PackageApproval: a, PackageMetadataPath: pack.PackageMetadataPath, Generation: 1, Workspace: b, MaxFrameBytes: 8 << 20})
}
func closeDesktop(c *nativeprotocol.Connection) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Close(ctx)
}
func modelLabel(m nativeprotocol.ModelSelection) string {
	label := m.ModelID
	if m.Options.ReasoningLevel != "" {
		label += " · " + m.Options.ReasoningLevel
	}
	return label + " (" + m.ProviderID + ")"
}
func desktopWorkspaceKey(b nativeprotocol.WorkspaceBinding) (string, error) {
	identity, err := workspace.NewCanonicalIdentity(workspace.IdentityInput{SourceServerID: nativeSourceServer, WorkspacePath: b.WorkspacePath})
	if err != nil {
		return "", err
	}
	return workspace.DeriveWorkspaceKey(identity)
}
func (d *desktopController) bindWorkspace(ctx context.Context) (string, error) {
	pack, err := d.packageFor("")
	if err != nil {
		return "The ZCode approval is unavailable.", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "Cannot find the home directory.", err
	}
	discovery, err := desktopConnection(ctx, pack, nativeprotocol.WorkspaceBinding{WorkspacePath: filepath.Join(home, "Documents"), WorkspaceKey: "desktop-discovery"})
	if err != nil {
		return "Cannot open the approved ZCode app.", err
	}
	projects, err := discovery.DesktopProjects(ctx)
	closeDesktop(discovery)
	if err != nil {
		return "Could not list ZCode projects.", err
	}
	labels := []string{}
	choices := []nativeprotocol.WorkspaceBinding{}
	known, err := d.state.List("projects")
	if err != nil && !store.IsNotFound(err) {
		return "Cannot load existing projects.", err
	}
	managed := 0
	removed := map[string]workspace.Binding{}
	for _, row := range known {
		if !row.Directory {
			continue
		}
		current, e := d.manager.Binding(row.Name)
		if e != nil {
			return "Cannot check an existing binding.", e
		}
		if current.UnmanagedAt != "" {
			removed[row.Name] = current
		} else {
			managed++
		}
	}
	if managed >= d.config.WorkspaceLimit {
		return "Workspace limit reached.", nil
	}
	for _, b := range projects {
		key, e := desktopWorkspaceKey(b)
		if e != nil {
			continue
		}
		if saved, ok := removed[key]; ok {
			if saved.Workspace.WorkspacePath == b.WorkspacePath && saved.Workspace.WorkspaceKey == b.WorkspaceKey {
				labels = append(labels, "Rebind · "+b.WorkspacePath)
				choices = append(choices, b)
			}
			continue
		}
		var existing workspace.Binding
		e = d.state.ReadJSON("projects/"+key+"/binding.json", &existing)
		if e == nil {
			continue
		}
		if !store.IsNotFound(e) {
			return "Cannot check an existing binding.", e
		}
		labels = append(labels, b.WorkspacePath)
		choices = append(choices, b)
	}
	if len(choices) == 0 {
		return "No new projects found. Open the folder in ZCode and send a first message, then try Bind Workspace again.", nil
	}
	i := tray.Choose("Bind Workspace", "Choose a trusted local ZCode project. Rebind restores saved conversations without a new prompt. New projects require model verification.", "Continue", labels)
	if i < 0 || i >= len(choices) {
		return "", nil
	}
	b := choices[i]
	c, err := desktopConnection(ctx, pack, b)
	if err != nil {
		return "Cannot open the project.", err
	}
	defer closeDesktop(c)
	verified, err := c.DiscoverWorkspace(ctx)
	if err != nil || verified != b {
		return "The folder has no unique ZCode project.", api.Reject("workspaceScopeRejected")
	}
	if k, e := desktopWorkspaceKey(verified); e == nil {
		if saved, ok := removed[k]; ok {
			return d.rebindWorkspace(ctx, saved, verified)
		}
	}
	anchor, models, err := c.DesktopCatalog(ctx)
	if err != nil {
		return "Open an idle ZCode task for this project before selecting a model.", err
	}
	labels = nil
	for _, m := range models {
		labels = append(labels, modelLabel(m))
	}
	if len(labels) == 0 {
		return "No models are available in ZCode.", nil
	}
	j := tray.Choose("Verify Workspace", b.WorkspacePath+"\n\nChoose a model. Verification sends one billable test prompt and checks its completed reply in two connections.", "Verify and Bind", labels)
	if j < 0 || j >= len(models) {
		return "", nil
	}
	m := models[j]
	id, q, err := d.createInDesktop(ctx, b.WorkspacePath, anchor, "VERIFY", m)
	if err != nil {
		return "Desktop could not confirm the verification task.", err
	}
	key, err := desktopWorkspaceKey(b)
	if err != nil {
		return "Invalid workspace identity.", err
	}
	args := []string{"--apply", "--state-root", d.state.Root(), "--workspace", b.WorkspacePath, "--host-workspace-key", b.WorkspaceKey, "--display-name", filepath.Base(b.WorkspacePath), "--session-id", id, "--role", "TARS", "--zcode-command", pack.ExecutablePath, "--package-approval", pack.PackageApprovalPath, "--package-metadata", pack.PackageMetadataPath, "--model-provider", m.ProviderID, "--model-id", m.ModelID, "--reasoning-level", m.Options.ReasoningLevel, "--intentional-turns", "1"}
	live := &nativeSetupVerificationHost{host: c, connect: connectNativeSetupHost, challenge: q}
	if err := runSetup(args, live); err != nil {
		return "ZCode verification failed. No crew was started.", err
	}
	binding, err := d.manager.Binding(key)
	if err != nil || !binding.Enabled || !binding.InteractiveCompatible {
		return "Could not confirm the saved binding.", api.Reject("workspaceVerificationRequired")
	}
	if err = registerOne(d.service, d.state, d.manager, d.engine, d.config, binding, d.bridge); err != nil {
		return "Binding saved. Service registration failed.", err
	}
	return fmt.Sprintf("%s is bound and interactive.\n\nChoose %s in the Supervisor popover and click Start Crew.", binding.DisplayName, binding.DisplayName), nil
}

func (d *desktopController) showProgress(text string) { d.progress.Store(&text) }
