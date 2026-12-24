package setup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildLaunchAgent(t *testing.T) {
	directory := t.TempDir()
	executable := filepath.Join(directory, "supervisor&worker")
	if err := os.WriteFile(executable, []byte("test executable"), 0755); err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(directory, "state&private")
	content, err := BuildLaunchAgent(executable, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := CanonicalExecutable(executable)
	if err != nil {
		t.Fatal(err)
	}
	expected := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>inc.legion.interstellar.supervisor</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + strings.ReplaceAll(canonical, "&", "&amp;") + `</string>
    <string>run</string>
    <string>--foreground</string>
    <string>--tray</string>
    <string>--state-root</string>
    <string>` + strings.ReplaceAll(stateRoot, "&", "&amp;") + `</string>
  </array>
  <key>WorkingDirectory</key>
  <string>` + strings.ReplaceAll(stateRoot, "&", "&amp;") + `</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
`
	if string(content) != expected {
		t.Errorf("launch agent mismatch\ngot:\n%s\nwant:\n%s", content, expected)
	}
	for _, forbidden := range []string{"StandardOutPath", "StandardErrorPath", "EnvironmentVariables", "PASSWORD", "TOKEN", "API_KEY"} {
		if bytes.Contains(content, []byte(forbidden)) {
			t.Errorf("launch agent contains forbidden key %s", forbidden)
		}
	}
}

func TestWriteLaunchAgentIsIdempotentAndRejectsSymlinks(t *testing.T) {
	home := t.TempDir()
	executable := testExecutable(t)
	stateRoot := filepath.Join(home, "state")
	path, changed, err := WriteLaunchAgent(home, executable, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("initial launch agent write did not report a change")
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("launch agent mode = %04o, want 0600", info.Mode().Perm())
	}
	_, changed, err = WriteLaunchAgent(home, executable, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("repeated launch agent write reported a change")
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Error("repeated launch agent write changed bytes")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "other-agent.plist")
	if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	_, _, err = WriteLaunchAgent(home, executable, stateRoot)
	if !errors.Is(err, errStorageRejected) {
		t.Fatalf("launch agent symlink error = %v, want storageRejected", err)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "untouched" {
		t.Error("launch agent symlink target was changed")
	}
}
