package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/mcp"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
)

const version = "0.1.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, publicErrorCode(err))
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		args = []string{"run", "--tray"}
	}
	command := args[0]
	if command == "version" || command == "--version" {
		fmt.Println(version)
		return nil
	}
	switch command {
	case "setup":
		return RunSetup(args[1:])
	case "identity":
		if len(args) > 1 && args[1] == "delegate" {
			return RunDelegate(args[2:])
		}
		return RunIdentity(args[1:])
	case "hook":
		return RunHook(args[1:])
	case "register-global":
		return RunGlobalRegistration(args[1:])
	case "migrate":
		return RunMigrate(args[1:])
	case "reconcile":
		return RunReconcile(args[1:])
	case "mailbox":
		return RunMailbox(args[1:])
	}
	common := flag.NewFlagSet(command, flag.ContinueOnError)
	common.SetOutput(os.Stderr)
	var stateRoot string
	var configPath string
	var foreground bool
	var showTray bool
	common.StringVar(&stateRoot, "state-root", "", "private supervisor state root")
	common.StringVar(&configPath, "config", os.Getenv("INTERSTELLAR_SUPERVISOR_CONFIG"), "supervisor configuration file")
	common.BoolVar(&foreground, "foreground", false, "remain in the foreground")
	common.BoolVar(&showTray, "tray", false, "show the macOS status tray")
	if err := common.Parse(args[1:]); err != nil {
		return api.Reject("invalidArguments")
	}
	if stateRoot == "" {
		var err error
		stateRoot, err = defaultStateRoot()
		if err != nil {
			return err
		}
	}
	if configPath == "" {
		configPath = filepath.Join(filepath.Dir(stateRoot), "config.json")
	}
	config, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	switch command {
	case "run":
		return runCore(stateRoot, config, showTray)
	case "mcp":
		generation, err := ipc.CurrentGeneration(stateRoot)
		if err != nil {
			return err
		}
		client := &ipc.Client{Root: stateRoot, Generation: generation}
		dispatcher, err := configuredDispatcher(client)
		if err != nil {
			return err
		}
		server := mcp.New(dispatcher, os.Getenv("INTERSTELLAR_WORKSPACE_KEY"), os.Stdin, os.Stdout)
		return server.Serve(context.Background())
	case "status", "diagnose", "shutdown", "pause", "resume":
		return runOperator(context.Background(), command, stateRoot)
	default:
		return api.Reject("unknownCommand")
	}
}

type coreServer interface {
	Serve(context.Context) error
	Close() error
}

type trayRunner func(context.Context, *core.Service, string, func()) error

func runCore(stateRoot string, config setup.Config, showTray bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	service := core.NewService(nil)
	defer closeCoreService(service)
	server, err := ipc.Listen(stateRoot, service.Generation(), os.Getpid(), service)
	if err != nil {
		return err
	}
	bridge, err := ipc.ListenDesktop(stateRoot)
	if err != nil {
		server.Close()
		return err
	}
	defer bridge.Close()
	state, manager, engine, err := registerWorkspaces(service, stateRoot, config, bridge)
	if err != nil {
		server.Close()
		return err
	}
	service.SetLifecycle(config.Lifecycle.Enabled, probeInterval(config))
	desktop := &desktopController{bridge: bridge, service: service, state: state, manager: manager, engine: engine, config: config}
	return superviseCore(ctx, stop, service, server, stateRoot, showTray, desktop.runTray)
}

func closeCoreService(service *core.Service) {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = service.Close(shutdownCtx)
}

func superviseCore(ctx context.Context, stop context.CancelFunc, service *core.Service, server coreServer, stateRoot string, showTray bool, runTray trayRunner) error {
	defer closeCoreService(service)
	cancelShutdown := make(chan struct{})
	var closeOnce sync.Once
	shutdown := func() {
		closeOnce.Do(func() {
			close(cancelShutdown)
			stop()
		})
	}
	service.SetShutdown(shutdown)
	go service.RunScheduler(ctx)
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve(ctx) }()
	wait := func() error {
		var err error
		select {
		case <-ctx.Done():
		case err = <-serveResult:
		}
		shutdown()
		_ = server.Close()
		closeCoreService(service)
		return err
	}
	if showTray {
		result := make(chan error, 1)
		go func() { result <- wait() }()
		trayErr := runTray(ctx, service, stateRoot, shutdown)
		shutdown()
		if err := <-result; err != nil {
			return err
		}
		return trayErr
	}
	return wait()
}

func runOperator(ctx context.Context, command, stateRoot string) error {
	generation, err := ipc.CurrentGeneration(stateRoot)
	if err != nil {
		if command == "diagnose" {
			result, _ := api.JSON(map[string]any{"ok": false, "stateRootPresent": pathExists(stateRoot), "error": api.ErrorCode(err)})
			fmt.Println(string(result))
			return nil
		}
		return err
	}
	client := &ipc.Client{Root: stateRoot, Generation: generation}
	method := "operator_status"
	var params json.RawMessage
	switch command {
	case "shutdown":
		method = "operator_shutdown"
	case "pause", "resume":
		method = "operator_pause"
		params = json.RawMessage(fmt.Sprintf(`{"paused":%t}`, command == "pause"))
	}
	result, err := client.Dispatch(ctx, api.Request{Method: method, Params: params})
	if err != nil {
		return err
	}
	fmt.Println(string(result))
	return nil
}

func pathExists(path string) bool {
	info, err := os.Stat(filepath.Clean(path))
	return err == nil && info.IsDir()
}
