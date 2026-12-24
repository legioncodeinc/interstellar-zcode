package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGlobalRegistrationAddsFirstMCPContainerWithoutReshapingOtherSettings(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.json")
	if err := os.WriteFile(config, []byte(`{"connection":{"connectTimeoutMs":10000},"unrelated":true}`), 0o600); err != nil {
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
	changed, _, err := RegisterGlobalMCP(GlobalMCPRegistration{executable, state, config, filepath.Join(root, "control.json"), root})
	if err != nil || !changed {
		t.Fatalf("initial MCP container was rejected: changed=%t err=%v", changed, err)
	}
	parsed, err := decodeRegistrationJSON(mustRead(t, config))
	if err != nil {
		t.Fatal(err)
	}
	if parsed["connection"].(map[string]any)["connectTimeoutMs"].(json.Number).String() != "10000" {
		t.Fatal("timeout was replaced")
	}
	if parsed["unrelated"] != true {
		t.Fatal("unrelated setting was replaced")
	}
	changed, _, err = RegisterGlobalMCP(GlobalMCPRegistration{executable, state, config, filepath.Join(root, "control.json"), root})
	if err != nil || changed {
		t.Fatalf("second registration was not idempotent: changed=%t err=%v", changed, err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
