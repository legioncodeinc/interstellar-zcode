package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

func TestGlobalRegistrationPreservesUnrelatedSettingsAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.json")
	original := []byte(`{"unrelated":{"nested":1,"keep":"yes"},"mcp":{"servers":{"other":{"args":["--safe"],"number":2}}}}` + "\n")
	if err := os.WriteFile(config, original, 0o600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(root, "supervisor")
	if err := os.WriteFile(executable, []byte("fixture executable"), 0o755); err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(root, "state")
	if err := os.Mkdir(stateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	changed, backup, err := RegisterGlobalMCP(GlobalMCPRegistration{executable, stateRoot, config, filepath.Join(root, "control.json"), filepath.Join(root, "identities")})
	if err != nil || !changed {
		t.Fatalf("first registration: changed=%t err=%v", changed, err)
	}
	var parsed map[string]any
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err = decodeRegistrationJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed["unrelated"].(map[string]interface{})["nested"].(json.Number).String() != "1" {
		t.Fatal("unrelated number changed")
	}
	other := parsed["mcp"].(map[string]any)["servers"].(map[string]any)["other"].(map[string]any)
	if other["number"].(json.Number).String() != "2" {
		t.Fatal("other MCP server changed")
	}
	if parsed["mcp"].(map[string]any)["servers"].(map[string]any)["interstellar-supervisor"].(map[string]any)["type"] != "stdio" {
		t.Fatal("missing global stdio registration")
	}
	server := parsed["mcp"].(map[string]any)["servers"].(map[string]any)["interstellar-supervisor"].(map[string]any)
	if server["env"].(map[string]any)["INTERSTELLAR_SUPERVISOR_CONFIG"] != filepath.Join(root, "control.json") {
		t.Fatal("control and MCP configuration paths were conflated")
	}
	if rawBackup, err := os.ReadFile(backup); err != nil || string(rawBackup) != string(original) {
		t.Fatalf("backup is not byte exact: %v", err)
	}
	changed, secondBackup, err := RegisterGlobalMCP(GlobalMCPRegistration{executable, stateRoot, config, filepath.Join(root, "control.json"), filepath.Join(root, "identities")})
	if err != nil || changed || secondBackup != "" {
		t.Fatalf("registration changed on replay: changed=%t backup=%q err=%v", changed, secondBackup, err)
	}
}

func TestGlobalRegistrationRejectsInvalidMCPTypesWithoutWriting(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.json")
	content := []byte(`{"mcp":[]}`)
	if err := os.WriteFile(config, content, 0o600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(root, "supervisor")
	if err := os.WriteFile(executable, []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RegisterGlobalMCP(GlobalMCPRegistration{executable, state, config, filepath.Join(root, "control.json"), root}); api.ErrorCode(err) != "configurationRejected" {
		t.Fatalf("invalid config accepted: %v", err)
	}
	after, err := os.ReadFile(config)
	if err != nil || string(after) != string(content) {
		t.Fatal("invalid configuration was modified")
	}
}
