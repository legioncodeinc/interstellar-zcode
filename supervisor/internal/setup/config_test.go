package setup

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	config := DefaultConfig("/usr/local/bin/zcode")
	if config.SchemaVersion != 1 || config.ZCode.CLICommand != "/usr/local/bin/zcode" || config.ZCode.Surface != "desktop" {
		t.Errorf("wrong base defaults: %#v", config)
	}
	if config.Connection.ConnectTimeoutMS != 10000 || config.Connection.ReadyTimeoutMS != 60000 || config.Connection.ProbeTimeoutMS != 250 || config.Connection.SendTimeoutMS != 60000 {
		t.Errorf("wrong connection defaults: %#v", config.Connection)
	}
	if config.WorkspaceLimit != 50 || config.MaxRoleClaimsPerWorkspace != 10 {
		t.Errorf("wrong workspace defaults: %#v", config)
	}
	if config.Mailbox.MaxPendingPerWorkspace != 100 || config.Mailbox.MaxPriorityPendingPerWorkspace != 20 || config.Mailbox.MaxDeliveredRetainedPerWorkspace != 500 || config.Mailbox.MaxDeadLetterRetainedPerWorkspace != 200 {
		t.Errorf("wrong mailbox count defaults: %#v", config.Mailbox)
	}
	if config.Mailbox.MaxBodyChars != 4000 || config.Mailbox.MaxMessageBytes != 16384 || config.Mailbox.MaxBytesPerWorkspace != 536870912 || config.Mailbox.ReservedPriorityBytesPerWorkspace != 67108864 {
		t.Errorf("wrong mailbox byte defaults: %#v", config.Mailbox)
	}
	if config.Retention.MaxBytesAllWorkspaces != 1073741824 || config.Retention.ReservedPriorityBytesAllWorkspaces != 268435456 || config.Retention.MaxEventBytesPerWorkspace != 134217728 || config.Retention.MaxEventFileBytes != 1048576 || config.Retention.MaxConcurrentRecoveryOperations != 10 {
		t.Errorf("wrong retention defaults: %#v", config.Retention)
	}
	if config.Lifecycle.Enabled || config.Lifecycle.ProbeIntervalSeconds != 30 || config.Lifecycle.BaseBackoffSeconds != 5 || config.Lifecycle.MaxBackoffSeconds != 300 {
		t.Errorf("wrong lifecycle defaults: %#v", config.Lifecycle)
	}
	if config.Logging.IncludeMessageText || config.Logging.MaxFileBytes != 10485760 || config.Logging.MaxFiles != 5 {
		t.Errorf("wrong logging defaults: %#v", config.Logging)
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var shape map[string]any
	if err := json.Unmarshal(encoded, &shape); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schemaVersion", "zcode", "connection", "workspaceLimit", "maxRoleClaimsPerWorkspace", "mailbox", "retention", "lifecycle", "logging"} {
		if _, ok := shape[key]; !ok {
			t.Errorf("default JSON lacks %s", key)
		}
	}
}

func TestLocalInstallationPaths(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "operator")
	paths, err := LocalInstallationPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	support := filepath.Join(home, "Library", "Application Support", "Interstellar Supervisor")
	if paths.AppBundle != filepath.Join(home, "Applications", "Interstellar Supervisor.app") ||
		paths.SupervisorExecutable != filepath.Join(paths.AppBundle, "Contents", "MacOS", "interstellar-supervisor") ||
		paths.ConfigFile != filepath.Join(support, "config.json") ||
		paths.StateRoot != filepath.Join(support, "state") ||
		paths.ControlSocket != filepath.Join(paths.StateRoot, "control", "supervisor.sock") ||
		paths.LogRoot != filepath.Join(home, "Library", "Logs", "Interstellar Supervisor") ||
		paths.LaunchAgentFile != filepath.Join(home, "Library", "LaunchAgents", LaunchAgentLabel+".plist") {
		t.Errorf("wrong per-user paths: %#v", paths)
	}
	for _, invalid := range []string{"", "relative/home", home + "/../other"} {
		if _, err := LocalInstallationPaths(invalid); err == nil {
			t.Errorf("invalid home %q was accepted", invalid)
		}
	}
}
