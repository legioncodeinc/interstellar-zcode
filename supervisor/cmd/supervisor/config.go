package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func defaultStateRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", api.Reject("configurationRejected")
	}
	return filepath.Join(home, "Library", "Application Support", "Interstellar Supervisor", "state"), nil
}

func loadConfig(path string) (setup.Config, error) {
	if path == "" {
		return setup.DefaultConfig(), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return setup.DefaultConfig(), nil
		}
		return setup.Config{}, api.Reject("configurationRejected")
	}
	if len(data) > 64*1024 {
		return setup.Config{}, api.Reject("configurationRejected")
	}
	var config setup.Config
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil || config.SchemaVersion != 1 || config.WorkspaceLimit < 1 || config.WorkspaceLimit > workspace.MaxConfiguredWorkspaces {
		return setup.Config{}, api.Reject("configurationRejected")
	}
	return config, nil
}

func probeInterval(config setup.Config) time.Duration {
	seconds := config.Lifecycle.ProbeIntervalSeconds
	if seconds < 1 {
		seconds = 30
	}
	return time.Duration(seconds) * time.Second
}
