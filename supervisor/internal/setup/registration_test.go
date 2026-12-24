package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const testWorkspaceKey = "ws1_0123456789abcdef0123"

func testExecutable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "supervisor")
	if err := os.WriteFile(path, []byte("test executable"), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func testRegistration(t *testing.T, root string) ProjectRegistration {
	t.Helper()
	return ProjectRegistration{
		WorkspaceKey:         testWorkspaceKey,
		SupervisorExecutable: testExecutable(t),
		StateRoot:            filepath.Join(root, "state"),
		ConfigFile:           filepath.Join(root, "config.json"),
	}
}

func writeFixture(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestApplyProjectConfigPreservesUnrelatedValuesAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	original := `{
  "schema": "keep & exactly",
  "large": 900719925474099312345,
  "disabled": false,
  "nothing": null,
  "nested": [1, {"text": "leave me", "array": [true, null]}],
  "mcp": {
    "other": {"enabled": true},
    "servers": {
      "another": {"type": "stdio", "command": "other", "args": [1, 2]}
    }
  },
  "hooks": {
    "customOption": "preserved",
    "events": {
      "SessionStart": [
        {
          "matcher": "keep this group",
          "hooks": [
            {"type": "command", "command": "unrelated-session-hook", "timeout": 2}
          ]
        }
      ],
      "Notification": [{"hooks": [{"type": "command", "command": "unrelated-notification"}]}]
    }
  }
}`
	writeFixture(t, root, projectConfigName, original)
	registration := testRegistration(t, root)
	changed, err := ApplyProjectConfig(root, registration)
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if !changed {
		t.Fatal("first apply did not report a change")
	}
	written, err := os.ReadFile(filepath.Join(root, projectConfigName))
	if err != nil {
		t.Fatal(err)
	}
	actual, err := decodeConfig(written)
	if err != nil {
		t.Fatal(err)
	}
	want, err := decodeConfig([]byte(original))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema", "large", "disabled", "nothing", "nested"} {
		if !reflect.DeepEqual(actual[key], want[key]) {
			t.Errorf("unrelated %s changed: got %#v want %#v", key, actual[key], want[key])
		}
	}
	mcp := actual["mcp"].(map[string]any)
	if !reflect.DeepEqual(mcp["other"], map[string]any{"enabled": true}) {
		t.Errorf("unrelated MCP setting changed: %#v", mcp["other"])
	}
	servers := mcp["servers"].(map[string]any)
	if _, ok := servers["another"]; !ok {
		t.Error("unrelated MCP server was removed")
	}
	server := servers[MCPServerName].(map[string]any)
	canonicalExecutable, err := CanonicalExecutable(registration.SupervisorExecutable)
	if err != nil {
		t.Fatal(err)
	}
	if server["command"] != canonicalExecutable || server["type"] != "stdio" {
		t.Errorf("wrong MCP executable registration: %#v", server)
	}
	if _, ok := server["environment"]; ok {
		t.Error("MCP registration used environment instead of env")
	}
	environment := server["env"].(map[string]any)
	if environment["INTERSTELLAR_WORKSPACE_KEY"] != testWorkspaceKey {
		t.Errorf("workspace key is not literal: %#v", environment)
	}

	hooks := actual["hooks"].(map[string]any)
	if hooks["customOption"] != "preserved" || hooks["enabled"] != true {
		t.Errorf("hook settings changed incorrectly: %#v", hooks)
	}
	events := hooks["events"].(map[string]any)
	if !reflect.DeepEqual(events["Notification"], decodeObjectFixture(t, original, "hooks", "events")["Notification"]) {
		t.Error("unrelated event changed")
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		groups := events[event].([]any)
		found := false
		for _, groupValue := range groups {
			group := groupValue.(map[string]any)
			for _, entryValue := range group["hooks"].([]any) {
				entry := entryValue.(map[string]any)
				command, _ := entry["command"].(string)
				if command == "unrelated-session-hook" || command == "unrelated-notification" {
					continue
				}
				if strings.HasPrefix(command, workspaceAssignment(testWorkspaceKey)+" ") {
					want := workspaceAssignment(testWorkspaceKey) + " node \"${CLAUDE_PLUGIN_ROOT}/hooks/crew-hook.mjs\" " + event
					if command != want || entry["timeout"] != json.Number("10") {
						t.Errorf("wrong %s hook: %#v", event, entry)
					}
					found = true
				}
			}
		}
		if !found {
			t.Errorf("managed %s hook is absent", event)
		}
	}
	if groupsContainCommand(events["SessionStart"], "unrelated-session-hook") == false {
		t.Error("unrelated SessionStart hook was removed")
	}
	info, err := os.Stat(filepath.Join(root, projectConfigName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("config mode = %04o, want 0600", info.Mode().Perm())
	}

	first := append([]byte(nil), written...)
	changed, err = ApplyProjectConfig(root, registration)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if changed {
		t.Error("repeated apply reported a change")
	}
	second, err := os.ReadFile(filepath.Join(root, projectConfigName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Error("repeated apply changed bytes")
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, projectConfigName), compact.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err = ApplyProjectConfig(root, registration)
	if err != nil {
		t.Fatalf("canonical comparison apply: %v", err)
	}
	if changed {
		t.Error("equivalent JSON formatting caused a write")
	}
	third, err := os.ReadFile(filepath.Join(root, projectConfigName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(compact.Bytes(), third) {
		t.Error("equivalent JSON was reformatted")
	}
}

func decodeObjectFixture(t *testing.T, data string, keys ...string) map[string]any {
	t.Helper()
	root, err := decodeConfig([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	current := root
	for _, key := range keys {
		current = current[key].(map[string]any)
	}
	return current
}

func groupsContainCommand(value any, command string) bool {
	for _, groupValue := range value.([]any) {
		group := groupValue.(map[string]any)
		for _, entryValue := range group["hooks"].([]any) {
			if entryValue.(map[string]any)["command"] == command {
				return true
			}
		}
	}
	return false
}

func TestApplyProjectConfigRejectsOutputSymlinks(t *testing.T) {
	t.Run("file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, ".zcode"), 0700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, "untouched.json")
		if err := os.WriteFile(target, []byte(`{"keep":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, projectConfigName)); err != nil {
			t.Fatal(err)
		}
		_, err := ApplyProjectConfig(root, testRegistration(t, root))
		if !errors.Is(err, errStorageRejected) {
			t.Fatalf("error = %v, want storageRejected", err)
		}
		contents, readErr := os.ReadFile(target)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(contents) != `{"keep":true}` {
			t.Error("symlink target was modified")
		}
	})
	t.Run("directory", func(t *testing.T) {
		root := t.TempDir()
		target := t.TempDir()
		if err := os.Symlink(target, filepath.Join(root, ".zcode")); err != nil {
			t.Fatal(err)
		}
		_, err := ApplyProjectConfig(root, testRegistration(t, root))
		if !errors.Is(err, errStorageRejected) {
			t.Fatalf("error = %v, want storageRejected", err)
		}
		entries, readErr := os.ReadDir(target)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(entries) != 0 {
			t.Error("symlinked directory was modified")
		}
	})
}

func TestRegistrationValidation(t *testing.T) {
	root := t.TempDir()
	registration := testRegistration(t, root)
	for _, key := range []string{"", "ws1_ABCDEFABCDEFABCDEF0123", "${WORKSPACE_KEY}", "ws1_0123"} {
		registration.WorkspaceKey = key
		if _, err := ApplyProjectConfig(root, registration); err == nil {
			t.Errorf("workspace key %q was accepted", key)
		}
	}
	registration = testRegistration(t, root)
	if err := os.Chmod(registration.SupervisorExecutable, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProjectConfig(root, registration); err == nil || !strings.Contains(err.Error(), "world-writable") {
		t.Fatalf("world-writable executable error = %v", err)
	}

	canonicalRoot := t.TempDir()
	canonical := testRegistration(t, canonicalRoot)
	link := filepath.Join(canonicalRoot, "supervisor-link")
	if err := os.Symlink(canonical.SupervisorExecutable, link); err != nil {
		t.Fatal(err)
	}
	resolved, err := CanonicalExecutable(link)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := CanonicalExecutable(canonical.SupervisorExecutable)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != direct {
		t.Errorf("canonical executable = %q, want %q", resolved, direct)
	}
}
