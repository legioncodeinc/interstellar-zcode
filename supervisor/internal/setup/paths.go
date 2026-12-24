package setup

import (
	"fmt"
	"os"
	"path/filepath"
)

const (
	applicationDirectory = "Library/Application Support/Interstellar Supervisor"
	applicationName      = "Interstellar Supervisor.app"
	LaunchAgentLabel     = "inc.legion.interstellar.supervisor"
)

// InstallationPaths contains only per-user installation and state locations.
type InstallationPaths struct {
	Home                 string
	AppBundle            string
	SupervisorExecutable string
	ConfigFile           string
	StateRoot            string
	ControlSocket        string
	LogRoot              string
	LaunchAgentFile      string
}

// LocalInstallationPaths resolves the macOS per-user paths below home.
func LocalInstallationPaths(home string) (InstallationPaths, error) {
	if home == "" || !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return InstallationPaths{}, fmt.Errorf("home must be a clean absolute path")
	}
	appSupport := filepath.Join(home, applicationDirectory)
	appBundle := filepath.Join(home, "Applications", applicationName)
	stateRoot := filepath.Join(appSupport, "state")
	return InstallationPaths{
		Home:                 home,
		AppBundle:            appBundle,
		SupervisorExecutable: filepath.Join(appBundle, "Contents", "MacOS", "interstellar-supervisor"),
		ConfigFile:           filepath.Join(appSupport, "config.json"),
		StateRoot:            stateRoot,
		ControlSocket:        filepath.Join(stateRoot, "control", "supervisor.sock"),
		LogRoot:              filepath.Join(home, "Library", "Logs", "Interstellar Supervisor"),
		LaunchAgentFile:      filepath.Join(home, "Library", "LaunchAgents", LaunchAgentLabel+".plist"),
	}, nil
}

// UserInstallationPaths resolves paths using the current user's home.
func UserInstallationPaths() (InstallationPaths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return InstallationPaths{}, fmt.Errorf("resolve user home: %w", err)
	}
	return LocalInstallationPaths(home)
}
