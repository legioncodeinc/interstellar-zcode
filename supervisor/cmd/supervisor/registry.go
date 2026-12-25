package main

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	supervisorRuntime "github.com/legioncodeinc/interstellar-supervisor/internal/runtime"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func registerWorkspaces(service *core.Service, stateRoot string, config setup.Config, bridge *ipc.Desktop) (*store.Store, *workspace.Manager, *auth.Engine, error) {
	state, err := store.Open(stateRoot)
	if err != nil {
		return nil, nil, nil, api.Reject("storageRejected")
	}
	engine, err := auth.NewEngine(auth.Config{})
	if err != nil {
		return nil, nil, nil, api.Reject("invalidConfiguration")
	}
	if err := bootstrap.Restore(state, engine); err != nil {
		return nil, nil, nil, err
	}
	limits := workspace.DefaultLimits()
	limits.MaxWorkspaces = config.WorkspaceLimit
	limits.MaxPendingPerWorkspace = config.Mailbox.MaxPendingPerWorkspace
	limits.MaxPriorityPendingPerWorkspace = config.Mailbox.MaxPriorityPendingPerWorkspace
	limits.MaxDeliveredRetainedPerWorkspace = config.Mailbox.MaxDeliveredRetainedPerWorkspace
	limits.MaxDeadLetterRetainedPerWorkspace = config.Mailbox.MaxDeadLetterRetainedPerWorkspace
	limits.MaxBodyChars = config.Mailbox.MaxBodyChars
	limits.MaxMessageBytes = int64(config.Mailbox.MaxMessageBytes)
	limits.MaxBytesPerWorkspace = config.Mailbox.MaxBytesPerWorkspace
	limits.ReservedPriorityBytesPerWorkspace = config.Mailbox.ReservedPriorityBytesPerWorkspace
	limits.MaxEventBytesPerWorkspace = config.Retention.MaxEventBytesPerWorkspace
	limits.MaxEventFileBytes = config.Retention.MaxEventFileBytes
	limits.Global.MaxBytesAllWorkspaces = config.Retention.MaxBytesAllWorkspaces
	limits.Global.ReservedPriorityBytesAllWorkspaces = config.Retention.ReservedPriorityBytesAllWorkspaces
	manager, err := workspace.NewManager(state, workspace.NewMemoryCounter(), limits)
	if err != nil {
		return nil, nil, nil, api.Reject("invalidConfiguration")
	}
	projects, err := state.List("projects")
	if err != nil && !store.IsNotFound(err) {
		return nil, nil, nil, api.Reject("storageRejected")
	}
	managed := 0
	for _, project := range projects {
		if !project.Directory {
			continue
		}
		binding, err := manager.Binding(project.Name)
		if err != nil {
			return nil, nil, nil, api.Reject("storageRejected")
		}
		if binding.UnmanagedAt != "" {
			engine.DisableWorkspace(binding.WorkspaceKey)
			continue
		}
		managed++
		if managed > config.WorkspaceLimit {
			return nil, nil, nil, api.Reject("workspaceLimitExceeded")
		}
		if err := registerOne(service, state, manager, engine, config, binding, bridge); err != nil {
			return nil, nil, nil, err
		}
	}
	service.SetHandshake(func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		switch method {
		case "connection_start":
			var input struct {
				KeyID string `json:"keyId"`
			}
			decoder := json.NewDecoder(bytes.NewReader(params))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&input); err != nil || input.KeyID == "" {
				return nil, api.Reject("principalProofRejected")
			}
			challenge, err := engine.StartConnection(ctx, input.KeyID)
			if err != nil {
				return nil, safeAuthError(err)
			}
			return api.JSON(challenge)
		case "connection_proof":
			proof, err := engine.VerifyConnectionProofJSON(ctx, params)
			if err != nil {
				return nil, safeAuthError(err)
			}
			return api.JSON(proof)
		default:
			return nil, api.Reject("methodUnknown")
		}
	})
	service.SetRevocation(func(_ context.Context, principalID string, generation uint64) (json.RawMessage, error) {
		revocation, err := engine.RevokePrincipal(principalID, generation)
		if err != nil {
			return nil, safeAuthError(err)
		}
		return api.JSON(revocation)
	})
	return state, manager, engine, nil
}

type durableHostPackage struct {
	ExecutablePath      string `json:"executablePath"`
	PackageApprovalPath string `json:"packageApprovalPath"`
	PackageMetadataPath string `json:"packageMetadataPath"`
}

func hostFactory(executable string) supervisorRuntime.HostFactory {
	return hostFactoryWithPackage(executable, executable+".supervisor-approval.json", "")
}

func hostFactoryWithPackage(executable, approvalPath, metadataPath string) supervisorRuntime.HostFactory {
	return func(ctx context.Context, binding workspace.Binding) (supervisorRuntime.Host, error) {
		if executable == "" {
			return nil, api.Reject("desktopProjectUnavailable")
		}
		approval, err := nativeprotocol.LoadPackageApproval(approvalPath)
		if err != nil {
			return nil, err
		}
		return nativeprotocol.Connect(ctx, nativeprotocol.ConnectConfig{
			ExecutablePath:      executable,
			PackageMetadataPath: metadataPath,
			PackageApproval:     approval,
			Workspace:           nativeprotocol.WorkspaceBinding{WorkspacePath: binding.Workspace.WorkspacePath, WorkspaceKey: binding.Workspace.WorkspaceKey},
			Generation:          binding.ConnectionGeneration,
			MaxFrameBytes:       8 << 20,
			RuntimePreferences:  nativeprotocol.RuntimePreferences{NativeSearchEnhancementsEnabled: false},
		})
	}
}

func modelSelection(state *store.Store, workspaceKey string) nativeprotocol.ModelSelection {
	var selection nativeprotocol.ModelSelection
	if err := state.ReadJSON("projects/"+workspaceKey+"/model.json", &selection); err != nil {
		return nativeprotocol.ModelSelection{}
	}
	return selection
}

func safeAuthError(err error) error {
	if code := auth.CodeOf(err); code != "" {
		return api.Reject(string(code))
	}
	return api.Reject("principalProofRejected")
}

func registerOne(service *core.Service, state *store.Store, manager *workspace.Manager, engine *auth.Engine, config setup.Config, binding workspace.Binding, bridge *ipc.Desktop) error {
	return registerPrepared(service, state, manager, engine, config, binding, bridge, nil)
}

func registerPrepared(service *core.Service, state *store.Store, manager *workspace.Manager, engine *auth.Engine, config setup.Config, binding workspace.Binding, bridge *ipc.Desktop, prepare func() error) error {
	selection := modelSelection(state, binding.WorkspaceKey)
	host := hostFactory(config.ZCode.CLICommand)
	var durable durableHostPackage
	if err := state.ReadJSON("projects/"+binding.WorkspaceKey+"/host.json", &durable); err == nil {
		host = hostFactoryWithPackage(durable.ExecutablePath, durable.PackageApprovalPath, durable.PackageMetadataPath)
	} else if !store.IsNotFound(err) {
		return api.Reject("storageRejected")
	}
	backend, err := supervisorRuntime.New(supervisorRuntime.Config{
		Desktop:          bridge,
		WorkspaceKey:     binding.WorkspaceKey,
		Auth:             engine,
		Manager:          manager,
		HostFactory:      host,
		OriginalModel:    selection,
		VerifyActivation: bootstrap.Verify(state, binding.WorkspaceKey),
		Now:              time.Now,
	})
	if err != nil {
		return err
	}
	if err := service.RegisterPrepared(binding.WorkspaceKey, backend, prepare); err != nil {
		return err
	}
	return nil
}
