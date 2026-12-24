package main

import (
	"os"
	"path/filepath"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
)

func RunGlobalRegistration(args []string) error {
	flags := newFlagSet("register-global")
	var stateRoot, mcpConfigFile, controlConfigFile, identitiesRoot string
	var apply bool
	flags.StringVar(&stateRoot, "state-root", "", "private supervisor state root")
	flags.StringVar(&mcpConfigFile, "mcp-config", "", "user MCP configuration file")
	flags.StringVar(&controlConfigFile, "control-config", os.Getenv("INTERSTELLAR_SUPERVISOR_CONFIG"), "supervisor control configuration file")
	flags.StringVar(&identitiesRoot, "identities-root", "", "private client identities root")
	flags.BoolVar(&apply, "apply", false, "add supervisor registration once")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || !apply {
		return api.Reject("invalidArguments")
	}
	if stateRoot == "" {
		var err error
		stateRoot, err = defaultStateRoot()
		if err != nil {
			return err
		}
	}
	if mcpConfigFile == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return api.Reject("invalidConfiguration")
		}
		mcpConfigFile = filepath.Join(home, ".zcode", "cli", "config.json")
	}
	if controlConfigFile == "" {
		controlConfigFile = filepath.Join(filepath.Dir(stateRoot), "config.json")
	}
	if identitiesRoot == "" {
		identitiesRoot = identitiesRootOrDefault("")
	}
	executable, err := os.Executable()
	if err != nil {
		return api.Reject("invalidConfiguration")
	}
	changed, backup, err := setup.RegisterGlobalMCP(setup.GlobalMCPRegistration{
		SupervisorExecutable: executable,
		StateRoot:            stateRoot,
		ConfigFile:           mcpConfigFile,
		ControlConfigFile:    controlConfigFile,
		IdentitiesRoot:       identitiesRoot,
	})
	if err != nil {
		return err
	}
	return printPublicJSON(map[string]any{
		"changed": changed, "backupPath": backup, "server": setup.GlobalMCPServerName,
		"requiresNewSession": true, "privilegedProofRequired": true,
	})
}
