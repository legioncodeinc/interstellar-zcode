package setup

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
)

const plistHeader = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`

func xmlText(value string) (string, error) {
	var buffer bytes.Buffer
	if err := xml.EscapeText(&buffer, []byte(value)); err != nil {
		return "", err
	}
	return buffer.String(), nil
}

// BuildLaunchAgent returns exactly the property list for this supervisor's
// user agent. Logging remains in the application's bounded private logger.
func BuildLaunchAgent(executable, stateRoot string) ([]byte, error) {
	canonical, err := CanonicalExecutable(executable)
	if err != nil {
		return nil, err
	}
	if stateRoot == "" || !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return nil, fmt.Errorf("state root must be a clean absolute path")
	}
	escapedExecutable, err := xmlText(canonical)
	if err != nil {
		return nil, fmt.Errorf("encode executable path: %w", err)
	}
	escapedStateRoot, err := xmlText(stateRoot)
	if err != nil {
		return nil, fmt.Errorf("encode state root: %w", err)
	}
	content := plistHeader + `<dict>
  <key>Label</key>
  <string>` + LaunchAgentLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + escapedExecutable + `</string>
    <string>run</string>
    <string>--foreground</string>
    <string>--tray</string>
    <string>--state-root</string>
    <string>` + escapedStateRoot + `</string>
  </array>
  <key>WorkingDirectory</key>
  <string>` + escapedStateRoot + `</string>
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
	return []byte(content), nil
}

// WriteLaunchAgent writes only this installation's label-scoped user agent.
// It does not call launchctl, activate a service, or touch any other agent.
func WriteLaunchAgent(home, executable, stateRoot string) (string, bool, error) {
	paths, err := LocalInstallationPaths(home)
	if err != nil {
		return "", false, err
	}
	content, err := BuildLaunchAgent(executable, stateRoot)
	if err != nil {
		return "", false, err
	}
	name, err := filepath.Rel(home, paths.LaunchAgentFile)
	if err != nil {
		return "", false, fmt.Errorf("resolve launch agent output: %w", err)
	}
	changed, err := writeOutput(home, name, content)
	if err != nil {
		return "", false, err
	}
	written, err := readOutput(home, name)
	if err != nil {
		return paths.LaunchAgentFile, changed, err
	}
	if !bytes.Equal(content, written) {
		return paths.LaunchAgentFile, changed, fmt.Errorf("written launch agent differs from the intended content")
	}
	return paths.LaunchAgentFile, changed, nil
}
