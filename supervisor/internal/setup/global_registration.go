package setup

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

const GlobalMCPServerName = "interstellar-supervisor"

// GlobalMCPRegistration contains only non-secret local host discovery paths.
// The workspace and principal remain explicit server-verified boundaries.
type GlobalMCPRegistration struct {
	SupervisorExecutable string
	StateRoot            string
	ConfigFile           string
	ControlConfigFile    string
	IdentitiesRoot       string
}

// RegisterGlobalMCP adds one stdio supervisor entry without modifying any other
// setting. It never registers a workspace or grants any principal authority.
func RegisterGlobalMCP(registration GlobalMCPRegistration) (changed bool, backup string, err error) {
	registration, err = validateGlobalRegistration(registration)
	if err != nil {
		return false, "", err
	}
	rootDir := filepath.Dir(registration.ConfigFile)
	if err := validateOutputRoot(rootDir); err != nil {
		return false, "", err
	}
	lock, err := os.OpenFile(filepath.Join(rootDir, ".interstellar-supervisor.registration.lock"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, "", api.Reject("registrationConflict")
	}
	lock.Close()
	defer os.Remove(lock.Name())

	existing, present, err := readOutputIfPresent(rootDir, "config.json")
	if err != nil {
		return false, "", err
	}
	var before map[string]any
	if present {
		before, err = decodeRegistrationJSON(existing)
		if err != nil {
			return false, "", api.RejectDetail("configurationRejected", "initial configuration decode")
		}
	} else {
		before = make(map[string]any)
	}
	beforeUnrelated := cloneRegistrationValue(before)
	removeGlobalServer(beforeUnrelated)

	after := cloneRegistrationValue(before)
	nestedServers, err := validateMCPContainers(after)
	if err != nil {
		return false, "", api.RejectDetail("configurationRejected", "MCP container validation")
	}
	if registration.ControlConfigFile == "" {
		registration.ControlConfigFile = filepath.Join(filepath.Dir(registration.StateRoot), "config.json")
	}
	servers := nestedServers
	servers[GlobalMCPServerName] = map[string]any{
		"type":    "stdio",
		"command": registration.SupervisorExecutable,
		"args":    []any{"mcp", "--state-root", registration.StateRoot},
		"env": map[string]any{
			"INTERSTELLAR_SUPERVISOR_CONFIG": registration.ControlConfigFile,
			"INTERSTELLAR_IDENTITIES_ROOT":   registration.IdentitiesRoot,
		},
	}
	if reflect.DeepEqual(before, after) {
		return false, "", nil
	}
	if unrelated := cloneRegistrationValue(after); !reflect.DeepEqual(beforeUnrelated, removeGlobalServer(unrelated)) {
		return false, "", api.RejectDetail("configurationConflict", firstRegistrationDifference(beforeUnrelated, removeGlobalServer(unrelated)))
	}
	formatted, err := json.MarshalIndent(after, "", "  ")
	if err != nil {
		return false, "", api.Reject("configurationRejected")
	}
	formatted = append(formatted, '\n')

	if present {
		backup = registration.ConfigFile + ".before-supervisor-" + time.Now().UTC().Format("20060102-150405.000000000") + ".json"
		changed, err := writeOutput(rootDir, filepath.Base(backup), existing)
		if err != nil || !changed {
			return false, "", api.Reject("backupFailed")
		}
	}
	changed, err = writeOutput(rootDir, "config.json", formatted)
	if err != nil {
		return false, backup, err
	}
	written, err := readOutput(rootDir, "config.json")
	if err != nil {
		return true, backup, err
	}
	parsed, err := decodeRegistrationJSON(written)
	if err != nil || !reflect.DeepEqual(parsed, after) {
		return true, backup, api.RejectDetail("configurationConflict", "written server document differs")
	}
	if unrelated := cloneRegistrationValue(parsed); !reflect.DeepEqual(beforeUnrelated, removeGlobalServer(unrelated)) {
		return true, backup, api.RejectDetail("configurationConflict", "unrelated settings differ after write")
	}
	return true, backup, nil
}

func validateGlobalRegistration(registration GlobalMCPRegistration) (GlobalMCPRegistration, error) {
	executable, err := CanonicalExecutable(registration.SupervisorExecutable)
	if err != nil {
		return registration, api.Reject("invalidConfiguration")
	}
	registration.SupervisorExecutable = executable
	for name, path := range map[string]string{
		"state root": registration.StateRoot, "config file": registration.ConfigFile, "identities root": registration.IdentitiesRoot, "control config file": registration.ControlConfigFile,
	} {
		if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return registration, api.Reject("invalidArguments")
		}
		if name == "config file" && filepath.Base(path) != "config.json" {
			return registration, api.Reject("invalidArguments")
		}
	}
	if _, err := os.Stat(registration.StateRoot); err != nil {
		return registration, api.Reject("workspaceVerificationRequired")
	}
	return registration, nil
}

func decodeRegistrationJSON(data []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var result map[string]any
	if err := decoder.Decode(&result); err != nil || result == nil {
		return nil, api.Reject("configurationRejected")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, api.Reject("configurationRejected")
	}
	return result, nil
}

func cloneRegistrationValue(value map[string]any) map[string]any {
	data, _ := json.Marshal(value)
	var result map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	_ = decoder.Decode(&result)
	return result
}

func validateMCPContainers(root map[string]any) (map[string]any, error) {
	group, exists := root["mcp"]
	if !exists {
		root["mcp"] = make(map[string]any)
		group = root["mcp"]
	}
	groupObject, ok := group.(map[string]any)
	if !ok {
		return nil, api.Reject("configurationRejected")
	}
	servers, exists := groupObject["servers"]
	if !exists {
		servers = make(map[string]any)
		groupObject["servers"] = servers
	}
	serverObject, ok := servers.(map[string]any)
	if !ok {
		return nil, api.Reject("configurationRejected")
	}
	return serverObject, nil
}

func nestedObject(root map[string]any, parent, child string) map[string]any {
	group, present := root[parent]
	if !present {
		group = make(map[string]any)
		root[parent] = group
	}
	groupObject := group.(map[string]any)
	nested, present := groupObject[child]
	if !present {
		nested = make(map[string]any)
		groupObject[child] = nested
	}
	return nested.(map[string]any)
}

func removeGlobalServer(root map[string]any) map[string]any {
	if mcp, ok := root["mcp"].(map[string]any); ok {
		if servers, ok := mcp["servers"].(map[string]any); ok {
			delete(servers, GlobalMCPServerName)
			if len(servers) == 0 {
				delete(mcp, "servers")
			}
		}
		if len(mcp) == 0 {
			delete(root, "mcp")
		}
	}
	return root
}

func firstRegistrationDifference(before, after map[string]any) string {
	keys := make(map[string]struct{}, len(before)+len(after))
	for key := range before {
		keys[key] = struct{}{}
	}
	for key := range after {
		keys[key] = struct{}{}
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	for _, key := range ordered {
		if difference := registrationValueDifference(before[key], after[key], key); difference != "" {
			return difference
		}
	}
	return "unknown unrelated setting difference"
}

func registrationValueDifference(before, after any, path string) string {
	beforeMap, beforeObject := before.(map[string]any)
	afterMap, afterObject := after.(map[string]any)
	if beforeObject || afterObject {
		if beforeObject != afterObject {
			return "object type changed at " + path
		}
		keys := make(map[string]struct{}, len(beforeMap)+len(afterMap))
		for key := range beforeMap {
			keys[key] = struct{}{}
		}
		for key := range afterMap {
			keys[key] = struct{}{}
		}
		ordered := make([]string, 0, len(keys))
		for key := range keys {
			ordered = append(ordered, key)
		}
		sort.Strings(ordered)
		for _, key := range ordered {
			if difference := registrationValueDifference(beforeMap[key], afterMap[key], path+"."+key); difference != "" {
				return difference
			}
		}
		return ""
	}
	beforeList, beforeIsList := before.([]any)
	afterList, afterIsList := after.([]any)
	if beforeIsList || afterIsList {
		if beforeIsList != afterIsList {
			return "array type changed at " + path
		}
		if len(beforeList) != len(afterList) {
			return "array length changed at " + path
		}
		for index := range beforeList {
			if difference := registrationValueDifference(beforeList[index], afterList[index], path+"["+strconv.Itoa(index)+"]"); difference != "" {
				return difference
			}
		}
		return ""
	}
	if reflect.TypeOf(before) != reflect.TypeOf(after) {
		return "value type changed at " + path
	}
	if !reflect.DeepEqual(before, after) {
		return path
	}
	return ""
}
