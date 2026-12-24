package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
)

const (
	projectConfigName = ".zcode/config.json"
	MCPServerName     = "interstellar-supervisor"
)

var workspaceKeyPattern = regexp.MustCompile(`^ws1_[0-9a-f]{20}$`)

// ProjectRegistration contains validated setup values. The workspace key is a
// namespace selector, not a credential or authorization claim.
type ProjectRegistration struct {
	WorkspaceKey         string
	SupervisorExecutable string
	StateRoot            string
	ConfigFile           string
	IdentitiesRoot       string
}

// ValidateWorkspaceKey validates the literal key format accepted by setup.
func ValidateWorkspaceKey(key string) error {
	if !workspaceKeyPattern.MatchString(key) {
		return fmt.Errorf("workspace key must be ws1_ followed by 20 lowercase hexadecimal characters")
	}
	return nil
}

// CanonicalExecutable resolves an absolute executable to its canonical path
// and rejects non-regular, non-executable, and world-writable files.
func CanonicalExecutable(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", fmt.Errorf("supervisor executable must be a clean absolute path")
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve supervisor executable: %w", err)
	}
	if !filepath.IsAbs(canonical) {
		return "", fmt.Errorf("supervisor executable did not resolve to an absolute path")
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", fmt.Errorf("inspect supervisor executable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("supervisor executable must be a regular file")
	}
	if info.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("supervisor executable is not executable")
	}
	if info.Mode().Perm()&0002 != 0 {
		return "", fmt.Errorf("supervisor executable must not be world-writable")
	}
	return filepath.Clean(canonical), nil
}

func validateRegistration(registration ProjectRegistration) (ProjectRegistration, error) {
	if err := ValidateWorkspaceKey(registration.WorkspaceKey); err != nil {
		return ProjectRegistration{}, err
	}
	executable, err := CanonicalExecutable(registration.SupervisorExecutable)
	if err != nil {
		return ProjectRegistration{}, err
	}
	registration.SupervisorExecutable = executable
	if registration.StateRoot == "" || !filepath.IsAbs(registration.StateRoot) || filepath.Clean(registration.StateRoot) != registration.StateRoot {
		return ProjectRegistration{}, fmt.Errorf("state root must be a clean absolute path")
	}
	if registration.ConfigFile == "" || !filepath.IsAbs(registration.ConfigFile) || filepath.Clean(registration.ConfigFile) != registration.ConfigFile {
		return ProjectRegistration{}, fmt.Errorf("config file must be a clean absolute path")
	}
	if registration.IdentitiesRoot != "" && (!filepath.IsAbs(registration.IdentitiesRoot) || filepath.Clean(registration.IdentitiesRoot) != registration.IdentitiesRoot) {
		return ProjectRegistration{}, fmt.Errorf("identities root must be a clean absolute path")
	}
	return registration, nil
}

func workspaceAssignment(key string) string {
	return "INTERSTELLAR_WORKSPACE_KEY=" + key
}

func shellArgument(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func hookCommand(registration ProjectRegistration, event string) string {
	command := workspaceAssignment(registration.WorkspaceKey)
	if registration.IdentitiesRoot != "" {
		command += " INTERSTELLAR_IDENTITIES_ROOT=" + shellArgument(registration.IdentitiesRoot)
	}
	return command + " node \"${CLAUDE_PLUGIN_ROOT}/hooks/crew-hook.mjs\" " + event
}

func managedHook(registration ProjectRegistration, event string) map[string]any {
	return map[string]any{
		"type":    "command",
		"command": hookCommand(registration, event),
		"timeout": json.Number("10"),
	}
}

func object(value any, name string) (map[string]any, error) {
	result, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	return result, nil
}

func array(value any, name string) ([]any, error) {
	result, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a JSON array", name)
	}
	return result, nil
}

func mergeMCPServer(root map[string]any, registration ProjectRegistration) error {
	var mcp map[string]any
	if current, exists := root["mcp"]; exists {
		var err error
		mcp, err = object(current, "mcp")
		if err != nil {
			return err
		}
	} else {
		mcp = make(map[string]any)
		root["mcp"] = mcp
	}
	var servers map[string]any
	if current, exists := mcp["servers"]; exists {
		var err error
		servers, err = object(current, "mcp.servers")
		if err != nil {
			return err
		}
	} else {
		servers = make(map[string]any)
		mcp["servers"] = servers
	}
	servers[MCPServerName] = map[string]any{
		"type":    "stdio",
		"command": registration.SupervisorExecutable,
		"args": []any{
			"mcp",
			"--state-root",
			registration.StateRoot,
		},
		"env": map[string]any{
			"INTERSTELLAR_SUPERVISOR_CONFIG": registration.ConfigFile,
			"INTERSTELLAR_WORKSPACE_KEY":     registration.WorkspaceKey,
		},
	}
	if registration.IdentitiesRoot != "" {
		server := servers[MCPServerName].(map[string]any)
		server["env"].(map[string]any)["INTERSTELLAR_IDENTITIES_ROOT"] = registration.IdentitiesRoot
	}
	return nil
}

func mergeHooks(root map[string]any, registration ProjectRegistration) error {
	var hooks map[string]any
	if current, exists := root["hooks"]; exists {
		var err error
		hooks, err = object(current, "hooks")
		if err != nil {
			return err
		}
	} else {
		hooks = make(map[string]any)
		root["hooks"] = hooks
	}
	hooks["enabled"] = true
	var events map[string]any
	if current, exists := hooks["events"]; exists {
		var err error
		events, err = object(current, "hooks.events")
		if err != nil {
			return err
		}
	} else {
		events = make(map[string]any)
		hooks["events"] = events
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		if err := mergeHookEvent(events, event, registration); err != nil {
			return err
		}
	}
	return nil
}

func mergeHookEvent(events map[string]any, event string, registration ProjectRegistration) error {
	var groups []any
	if current, exists := events[event]; exists {
		var err error
		groups, err = array(current, "hooks.events."+event)
		if err != nil {
			return err
		}
	}
	managed := managedHook(registration, event)
	assignment := workspaceAssignment(registration.WorkspaceKey) + " "
	for _, groupValue := range groups {
		group, ok := groupValue.(map[string]any)
		if !ok {
			continue
		}
		entries, ok := group["hooks"].([]any)
		if !ok {
			continue
		}
		for index, entryValue := range entries {
			entry, ok := entryValue.(map[string]any)
			if !ok {
				continue
			}
			command, ok := entry["command"].(string)
			if ok && entry["type"] == "command" && strings.HasPrefix(command, assignment) {
				entries[index] = managed
				return nil
			}
		}
	}
	groups = append(groups, map[string]any{"hooks": []any{managed}})
	events[event] = groups
	return nil
}

func decodeConfig(data []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return nil, fmt.Errorf("decode project config: %w", err)
	}
	if root == nil {
		return nil, fmt.Errorf("project config must be a JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("project config contains multiple JSON values")
		}
		return nil, fmt.Errorf("decode trailing project config: %w", err)
	}
	return root, nil
}

// ApplyProjectConfig preserves the whole project configuration while adding or
// updating only this supervisor's MCP and lifecycle hook entries. The boolean
// reports whether bytes were replaced.
func ApplyProjectConfig(projectRoot string, registration ProjectRegistration) (bool, error) {
	registration, err := validateRegistration(registration)
	if err != nil {
		return false, err
	}
	if err := validateOutputRoot(projectRoot); err != nil {
		return false, err
	}
	var root map[string]any
	existing, present, err := readOutputIfPresent(projectRoot, projectConfigName)
	if err != nil {
		return false, err
	}
	if present {
		root, err = decodeConfig(existing)
		if err != nil {
			return false, err
		}
	} else {
		root = make(map[string]any)
	}
	before, err := json.Marshal(root)
	if err != nil {
		return false, fmt.Errorf("canonicalize existing project config: %w", err)
	}
	if err := mergeMCPServer(root, registration); err != nil {
		return false, err
	}
	if err := mergeHooks(root, registration); err != nil {
		return false, err
	}
	after, err := json.Marshal(root)
	if err != nil {
		return false, fmt.Errorf("canonicalize updated project config: %w", err)
	}
	if present && bytes.Equal(before, after) {
		return false, nil
	}
	formatted, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false, fmt.Errorf("format project config: %w", err)
	}
	formatted = append(formatted, '\n')
	changed, err := writeOutput(projectRoot, projectConfigName, formatted)
	if err != nil {
		return false, err
	}
	validation, err := readOutput(projectRoot, projectConfigName)
	if err != nil {
		return changed, err
	}
	actual, err := decodeConfig(validation)
	if err != nil {
		return changed, fmt.Errorf("validate written project config: %w", err)
	}
	if !reflect.DeepEqual(root, actual) {
		return changed, fmt.Errorf("written project config differs from the intended canonical value")
	}
	return changed, nil
}
