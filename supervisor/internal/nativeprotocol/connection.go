package nativeprotocol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	metadataReadTimeout = 250 * time.Millisecond
	connectTimeout      = 10 * time.Second
	readyTimeout        = 60 * time.Second
	sendTimeout         = 60 * time.Second
	closeTimeout        = 5 * time.Second
)

// defaultSupportedEventTypes is the bounded operational subset observed from
// the installed public session event mapper. Their payloads are always redacted.
var defaultSupportedEventTypes = [...]string{
	"session.resumed",
	"session.titleUpdated",
	"session.updated",
	"turn.started",
	"turn.completed",
	"turn.failed",
	"message.upserted",
	"model.streaming",
	"checkpoint.created",
}

type pendingCall struct {
	response chan message
}

// Connection is one generation-fenced, workspace-bound native app-server client.
type Connection struct {
	codec          *codec
	binding        WorkspaceBinding
	generation     uint64
	packageVersion string
	preferences    RuntimePreferences
	resolver       ModelResolver

	readerClose io.Closer
	writerClose io.Closer
	cmd         *exec.Cmd
	processDone chan error

	pendingMu sync.Mutex
	pending   map[string]pendingCall
	nextID    uint64
	terminal  error

	done      chan struct{}
	doneOnce  sync.Once
	closeOnce sync.Once
	closeErr  error
	abortOnce sync.Once

	notifications chan Notification

	methodMu       sync.Mutex
	lastMethod     string
	lastEffectCode string

	eventMu        sync.Mutex
	supportedTypes map[string]struct{}
	cursors        map[string]EventCursor
	eventIDs       map[string]string
	eventIDOrder   []string
}

// NewConnection starts a client on an existing native transport. Connect also
// performs the mandatory capability gate; callers using NewConnection must call
// Capabilities before other operations.
func NewConnection(config Config, reader io.Reader, writer io.Writer) (*Connection, error) {
	if err := config.Workspace.validate(); err != nil {
		return nil, err
	}
	if config.Generation == 0 {
		return nil, errorf(CodeInvalidInput, "missing connection generation")
	}
	codec, err := newCodec(reader, writer, config.MaxFrameBytes)
	if err != nil {
		return nil, err
	}
	connection := &Connection{
		codec:          codec,
		binding:        config.Workspace,
		generation:     config.Generation,
		preferences:    config.RuntimePreferences,
		resolver:       config.ModelResolver,
		pending:        make(map[string]pendingCall),
		done:           make(chan struct{}),
		notifications:  make(chan Notification, 32),
		supportedTypes: make(map[string]struct{}),
		cursors:        make(map[string]EventCursor),
		eventIDs:       make(map[string]string),
	}
	if closer, ok := reader.(io.Closer); ok {
		connection.readerClose = closer
	}
	if closer, ok := writer.(io.Closer); ok {
		connection.writerClose = closer
	}
	configuredTypes := config.SupportedEventTypes
	if configuredTypes == nil {
		configuredTypes = defaultSupportedEventTypes[:]
	}
	if len(configuredTypes) > maxEventTypes {
		return nil, errorf(CodeInvalidInput, "too many event types")
	}
	for _, eventType := range configuredTypes {
		if !validateIdentifier(eventType, 128) {
			return nil, errorf(CodeInvalidInput, "invalid event type")
		}
		connection.supportedTypes[eventType] = struct{}{}
	}
	go connection.readLoop()
	return connection, nil
}

// ConnectConfig identifies an explicitly approved executable and fixed launch scope.
type PackageApproval struct {
	AllowedDistributions     []string `json:"allowedDistributions"`
	AllowedPackagePaths      []string `json:"allowedPackagePaths"`
	AllowedSigningIdentities []string `json:"allowedSigningIdentities"`
	AllowedVersions          []string `json:"allowedVersions"`
	AllowedCapabilities      []string `json:"allowedCapabilities"`
	AllowedExecutableSHA256  []string `json:"allowedExecutableSha256"`
	AllowedInterpreterPaths  []string `json:"allowedInterpreterPaths"`
	AllowedInterpreterSHA256 []string `json:"allowedInterpreterSha256"`
	signingVerifier          SigningVerifier
}

type PackageProvenance struct {
	SchemaVersion        int      `json:"schemaVersion"`
	Distribution         string   `json:"distribution"`
	PackagePath          string   `json:"packagePath"`
	Version              string   `json:"version"`
	SigningIdentity      string   `json:"signingIdentity"`
	SigningEvidence      string   `json:"signingEvidence"`
	ExecutableSHA256     string   `json:"executableSha256"`
	InterpreterPath      string   `json:"interpreterPath"`
	InterpreterSHA256    string   `json:"interpreterSha256"`
	RequiredCapabilities []string `json:"requiredCapabilities"`
}

type ConnectConfig struct {
	ExecutablePath      string
	PackageMetadataPath string
	PackageApproval     *PackageApproval
	Workspace           WorkspaceBinding
	Generation          uint64
	ResumeSessionID     string
	MaxFrameBytes       int
	RuntimePreferences  RuntimePreferences
	ModelResolver       ModelResolver
	SupportedEventTypes []string
}

// Connect launches "zcode app-server" directly with fixed argv and gates the
// connection on required capabilities. No shell or PATH discovery is used.
func Connect(ctx context.Context, config ConnectConfig) (*Connection, error) {
	ctx, cancel := withDefaultDeadline(ctx, connectTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, wrapError(CodeTimeout, err)
	}
	if config.ResumeSessionID != "" {
		if err := validateSessionID(config.ResumeSessionID); err != nil {
			return nil, err
		}
	}
	launch, err := approvedPackageLaunch(config.ExecutablePath, config.PackageMetadataPath, config.PackageApproval)
	if err != nil {
		return nil, err
	}
	workspacePath, err := canonicalWorkspacePath(config.Workspace.WorkspacePath)
	if err != nil {
		return nil, err
	}
	config.Workspace.WorkspacePath = workspacePath

	argv := []string{"app-server", "--cwd", config.Workspace.WorkspacePath, "--surface", "desktop"}
	if config.ResumeSessionID != "" {
		argv = append(argv, "--resume", config.ResumeSessionID)
	}
	executable, packageVersion := launch.entrypoint, launch.version
	if launch.interpreter != "" {
		executable = launch.interpreter
		argv = append([]string{launch.entrypoint}, argv...)
	}
	command := exec.Command(executable, argv...)
	command.Env = sanitizedInterpreterEnvironment(os.Environ())
	if launch.builtinProvider != "" {
		command.Env = append(command.Env, "ZCODE_BUILTIN_PROVIDER_CONFIG_FILE="+launch.builtinProvider)
	}
	command.Stderr = io.Discard
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, errorf(CodeConnectionClosed, "stdout pipe failed")
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, errorf(CodeConnectionClosed, "stdin pipe failed")
	}
	if err := command.Start(); err != nil {
		return nil, errorf(CodeConnectionClosed, "owned app-server start failed")
	}

	connection, err := NewConnection(Config{
		Workspace:           config.Workspace,
		Generation:          config.Generation,
		MaxFrameBytes:       config.MaxFrameBytes,
		RuntimePreferences:  config.RuntimePreferences,
		ModelResolver:       config.ModelResolver,
		SupportedEventTypes: config.SupportedEventTypes,
	}, stdout, stdin)
	if err != nil {
		_ = command.Process.Kill()
		_, _ = stdin, stdout
		_ = command.Wait()
		return nil, err
	}
	connection.cmd = command
	connection.packageVersion = packageVersion
	connection.processDone = make(chan error, 1)
	go func() { connection.processDone <- command.Wait() }()

	if _, err := connection.Capabilities(ctx); err != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
		_ = connection.Close(closeCtx)
		closeCancel()
		return nil, err
	}
	return connection, nil
}

func allowedValue(values []string, candidate string) bool {
	for _, value := range values {
		if value == candidate {
			return true
		}
	}
	return false
}

func safeOwnedFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, errorf(CodeInvalidInput, "unsafe package metadata")
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != uint32(os.Geteuid()) {
		return nil, errorf(CodeInvalidInput, "unexpected package metadata owner")
	}
	return info, nil
}

func approvedExecutable(path, metadataPath string, approval *PackageApproval) (string, error) {
	launch, err := approvedPackageLaunch(path, metadataPath, approval)
	return launch.entrypoint, err
}

type approvedAppServerLaunch struct {
	entrypoint      string
	version         string
	interpreter     string
	builtinProvider string
}

func approvedPackageLaunch(path, metadataPath string, approval *PackageApproval) (approvedAppServerLaunch, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || approval == nil {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "approved package policy is required")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(resolved) || filepath.Clean(resolved) != resolved {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "executable resolution failed")
	}
	info, err := safeOwnedFile(resolved)
	if err != nil {
		return approvedAppServerLaunch{}, err
	}
	if !info.Mode().IsRegular() {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "unsafe executable")
	}
	if metadataPath == "" {
		metadataPath = resolved + ".supervisor-package.json"
	}
	if !filepath.IsAbs(metadataPath) || filepath.Clean(metadataPath) != metadataPath {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package metadata path is not canonical")
	}
	metadataPath, err = filepath.EvalSymlinks(metadataPath)
	if err != nil {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package metadata resolution failed")
	}
	metadataInfo, err := safeOwnedFile(metadataPath)
	if err != nil || metadataInfo.Size() > 64*1024 {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package metadata is missing or unsafe")
	}
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package metadata read failed")
	}
	var provenance PackageProvenance
	if err := decodeStrict(data, &provenance); err != nil {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package metadata schema rejected")
	}
	packagePath, err := filepath.EvalSymlinks(provenance.PackagePath)
	if err != nil || !filepath.IsAbs(packagePath) || filepath.Clean(packagePath) != packagePath {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package root resolution failed")
	}
	packageInfo, err := os.Stat(packagePath)
	if err != nil || !packageInfo.IsDir() || packageInfo.Mode().Perm()&0o022 != 0 {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "unsafe package root")
	}
	relative, err := filepath.Rel(packagePath, resolved)
	if err != nil || relative == ".." || len(relative) >= 3 && relative[:3] == ".."+string(filepath.Separator) {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "executable is outside the approved package")
	}
	file, err := os.Open(resolved)
	if err != nil {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "executable hash read failed")
	}
	hash := sha256.New()
	_, hashErr := io.Copy(hash, file)
	closeErr := file.Close()
	if hashErr != nil || closeErr != nil {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "executable hash failed")
	}
	actualHash := hex.EncodeToString(hash.Sum(nil))
	lifecycleCapability, routingCapability := false, false
	for _, capability := range provenance.RequiredCapabilities {
		switch capability {
		case "sessionLifecycleWorkspace":
			lifecycleCapability = true
		case "sessionWorkspaceRouting":
			routingCapability = true
		}
	}
	if len(approval.AllowedExecutableSHA256) == 0 || !allowedValue(approval.AllowedExecutableSHA256, actualHash) ||
		!allowedValue(approval.AllowedCapabilities, "sessionLifecycleWorkspace") || !allowedValue(approval.AllowedCapabilities, "sessionWorkspaceRouting") {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package approval does not bind executable bytes and capabilities")
	}
	verifier := approval.signingVerifier
	if verifier == nil {
		verifier = codesignSigningIdentity
	}
	observedIdentity, err := verifier(packagePath, resolved)
	if err != nil || observedIdentity != provenance.SigningIdentity {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "platform signing identity rejected")
	}
	if provenance.SchemaVersion != 1 || provenance.SigningEvidence != "platform-codesign" || provenance.ExecutableSHA256 != actualHash ||
		!allowedValue(approval.AllowedDistributions, provenance.Distribution) || !allowedValue(approval.AllowedPackagePaths, packagePath) ||
		!allowedValue(approval.AllowedSigningIdentities, observedIdentity) || !allowedValue(approval.AllowedVersions, provenance.Version) || !lifecycleCapability || !routingCapability {
		return approvedAppServerLaunch{}, errorf(CodeInvalidInput, "package provenance rejected")
	}
	launch := approvedAppServerLaunch{entrypoint: resolved, version: provenance.Version}
	launch.interpreter, err = approvedScriptInterpreter(resolved, provenance, approval)
	if err != nil {
		return approvedAppServerLaunch{}, err
	}
	if launch.interpreter != "" && relative == filepath.Join("Contents", "Resources", "glm", "zcode.cjs") {
		launch.builtinProvider, err = desktopBuiltinProvider(packagePath)
		if err != nil {
			return approvedAppServerLaunch{}, err
		}
	}
	return launch, nil
}

// The Desktop CLI's standalone search misses the sibling config directory.
// Only pass a resource inside the bundle whose signature was verified above.
func desktopBuiltinProvider(packagePath string) (string, error) {
	resource := filepath.Join(packagePath, "Contents", "Resources", "config", "provider", "zcode-builtin.json")
	resolved, err := filepath.EvalSymlinks(resource)
	if err != nil || resolved != resource {
		return "", errorf(CodeInvalidInput, "Desktop provider resource missing or redirected")
	}
	if _, err := safeOwnedFile(resource); err != nil {
		return "", errorf(CodeInvalidInput, "unsafe Desktop provider resource")
	}
	return resource, nil
}

func approvedScriptInterpreter(entrypoint string, provenance PackageProvenance, approval *PackageApproval) (string, error) {
	file, err := os.Open(entrypoint)
	if err != nil {
		return "", errorf(CodeInvalidInput, "entrypoint header read failed")
	}
	header := make([]byte, 128)
	count, readErr := file.Read(header)
	closeErr := file.Close()
	if readErr != nil && readErr != io.EOF || closeErr != nil {
		return "", errorf(CodeInvalidInput, "entrypoint header read failed")
	}
	line, _, _ := strings.Cut(string(header[:count]), "\n")
	if !strings.HasPrefix(line, "#!") {
		if provenance.InterpreterPath != "" || provenance.InterpreterSHA256 != "" {
			return "", errorf(CodeInvalidInput, "native executable declares an interpreter")
		}
		return "", nil
	}
	if line != "#!/usr/bin/env node" {
		return "", errorf(CodeInvalidInput, "script interpreter is not approved")
	}
	interpreter, err := filepath.EvalSymlinks(provenance.InterpreterPath)
	if err != nil || !filepath.IsAbs(interpreter) || filepath.Clean(interpreter) != interpreter {
		return "", errorf(CodeInvalidInput, "interpreter resolution failed")
	}
	if !allowedValue(approval.AllowedInterpreterPaths, interpreter) {
		return "", errorf(CodeInvalidInput, "interpreter path is not approved")
	}
	if _, err := safeOwnedFile(interpreter); err != nil {
		return "", errorf(CodeInvalidInput, "interpreter is unsafe")
	}
	file, err = os.Open(interpreter)
	if err != nil {
		return "", errorf(CodeInvalidInput, "interpreter hash read failed")
	}
	hash := sha256.New()
	_, hashErr := io.Copy(hash, file)
	closeErr = file.Close()
	if hashErr != nil || closeErr != nil {
		return "", errorf(CodeInvalidInput, "interpreter hash failed")
	}
	actualHash := hex.EncodeToString(hash.Sum(nil))
	if provenance.InterpreterSHA256 != actualHash || !allowedValue(approval.AllowedInterpreterSHA256, actualHash) {
		return "", errorf(CodeInvalidInput, "interpreter bytes are not approved")
	}
	return interpreter, nil
}

func sanitizedInterpreterEnvironment(environment []string) []string {
	blocked := map[string]bool{
		"NODE_OPTIONS": true, "NODE_PATH": true, "NODE_REPL_EXTERNAL_MODULE": true, "NODE_COMPILE_CACHE": true,
		"LD_PRELOAD": true, "LD_LIBRARY_PATH": true,
	}
	sanitized := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if !blocked[name] && !strings.HasPrefix(name, "DYLD_") {
			sanitized = append(sanitized, entry)
		}
	}
	return sanitized
}

func canonicalWorkspacePath(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errorf(CodeInvalidInput, "workspace path must be canonical and absolute")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errorf(CodeInvalidInput, "workspace resolution failed")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", errorf(CodeInvalidInput, "workspace is not a directory")
	}
	return resolved, nil
}

func (c *Connection) readLoop() {
	defer func() {
		c.methodMu.Lock()
		method := c.lastMethod
		c.methodMu.Unlock()
		c.finish(errorf(CodeConnectionClosed, "last native method: "+method))
	}()
	for {
		incoming, err := c.codec.readMessage()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed) {
				return
			}
			if errors.Is(err, errFrameTooLarge) {
				c.finish(errorf(CodeInvalidProtocol, "native frame exceeded configured limit"))
			} else {
				c.finish(errorf(CodeInvalidProtocol, "native framing failed"))
			}
			return
		}
		if incoming.hasMethod {
			if err := c.handleMethod(incoming); err != nil {
				c.finish(err)
				return
			}
			continue
		}
		key := incoming.id.key
		c.pendingMu.Lock()
		call, found := c.pending[key]
		if found {
			delete(c.pending, key)
		}
		c.pendingMu.Unlock()
		if found {
			call.response <- incoming
		}
	}
}

func (c *Connection) handleMethod(incoming message) error {
	c.methodMu.Lock()
	c.lastMethod = incoming.method
	c.methodMu.Unlock()
	if !incoming.hasID {
		switch incoming.method {
		case "startup/storageState", "process/mcpTelemetry", "state.updated", "computer-use/operation-event", "v4/conversation/contextCompositionChanged", "v4/telemetry/event", "v4/telemetry/model-request-metrics", "v4/telemetry/turn-admission":
			// Observed diagnostic notifications are ignored, never stored or emitted.
			return nil
		}
		if incoming.method != "session/lifecycle/changed" {
			return errorf(CodeInvalidProtocol, "unsupported notification")
		}
		notification, err := decodeLifecycleNotification(incoming.params)
		if err != nil {
			if errorCode(err) == CodeInvalidEvent {
				// Unknown future states are not consumed; getState remains authoritative.
				return nil
			}
			return err
		}
		select {
		case c.notifications <- notification:
		default:
			// Lifecycle getState remains authoritative if a consumer falls behind.
		}
		return nil
	}

	var response any
	switch incoming.method {
	case "session/requestRuntimePreferences":
		var params struct {
			SessionID          string           `json:"sessionId"`
			Scope              string           `json:"scope"`
			Workspace          WorkspaceBinding `json:"workspace,omitempty"`
			DirectorySessionID string           `json:"directorySessionId,omitempty"`
		}
		if err := decodeStrict(incoming.params, &params); err != nil || validateSessionID(params.SessionID) != nil || params.Scope != "runtime-materialization" && params.Scope != "user-execution" || params.DirectorySessionID != "" && validateSessionID(params.DirectorySessionID) != nil || params.Workspace.WorkspacePath != "" && !sameWorkspace(params.Workspace, c.binding) {
			response = hostErrorResponse(incoming.id, -32602, "invalidParams", "invalidParams")
		} else {
			response = struct {
				ID     requestID          `json:"id"`
				Result RuntimePreferences `json:"result"`
			}{ID: incoming.id, Result: c.preferences}
		}
	case "session/readReplyLanguage":
		var params struct {
			SessionID string `json:"sessionId"`
		}
		if err := decodeStrict(incoming.params, &params); err != nil || validateSessionID(params.SessionID) != nil {
			response = hostErrorResponse(incoming.id, -32602, "invalidParams", "invalidParams")
		} else {
			response = struct {
				ID     requestID `json:"id"`
				Result struct {
					Language *string `json:"language"`
				} `json:"result"`
			}{ID: incoming.id}
		}
	case "interaction/requestOfficialMcpAuthHeaders", "interaction/requestCredentialCipher", "interaction/requestProviderRuntimeHeaders":
		// Lifecycle-only connections never return credential material or provider headers.
		c.methodMu.Lock()
		c.lastEffectCode = CodeCredentialUnavailable
		c.methodMu.Unlock()
		response = hostErrorResponse(incoming.id, -32601, CodeCredentialUnavailable, CodeCredentialUnavailable)
	default:
		response = hostErrorResponse(incoming.id, -32601, "methodNotFound", "methodNotFound")
	}
	if err := c.codec.writeMessage(response); err != nil {
		return errorf(CodeConnectionClosed, "host response write failed")
	}
	return nil
}

func hostErrorResponse(id requestID, nativeCode int, code string, message string) any {
	var data any = struct {
		Code string `json:"code"`
	}{Code: code}
	if code == CodeCredentialUnavailable {
		data = nil
	}
	return struct {
		ID    requestID `json:"id"`
		Error struct {
			Code    int         `json:"code"`
			Message string      `json:"message"`
			Data    interface{} `json:"data"`
		} `json:"error"`
	}{
		ID: id,
		Error: struct {
			Code    int         `json:"code"`
			Message string      `json:"message"`
			Data    interface{} `json:"data"`
		}{Code: nativeCode, Message: message, Data: data},
	}
}

func decodeLifecycleNotification(raw json.RawMessage) (Notification, error) {
	var params struct {
		SessionID  string          `json:"sessionId"`
		State      string          `json:"state"`
		Generation uint64          `json:"generation"`
		Revision   uint64          `json:"revision"`
		LastError  json.RawMessage `json:"lastError"`
	}
	if err := decodeStrict(raw, &params); err != nil {
		return Notification{}, errorf(CodeInvalidProtocol, "lifecycle notification schema")
	}
	if err := validateSessionID(params.SessionID); err != nil {
		return Notification{}, errorf(CodeInvalidProtocol, "lifecycle notification session ID")
	}
	if !validLifecycleState(params.State) {
		return Notification{}, errorf(CodeInvalidEvent, "lifecycle notification state")
	}
	return Notification{
		Method:     "session/lifecycle/changed",
		SessionID:  params.SessionID,
		State:      params.State,
		Generation: params.Generation,
		Revision:   params.Revision,
	}, nil
}

func (c *Connection) call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, bool, error) {
	ctx, cancel := withDefaultDeadline(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, false, wrapError(CodeTimeout, err)
	}
	encodedParams, err := json.Marshal(params)
	if err != nil || !isJSONObject(encodedParams) {
		return nil, false, errorf(CodeInvalidInput, "invalid native params")
	}

	c.pendingMu.Lock()
	if c.terminal != nil {
		terminal := c.terminal
		c.pendingMu.Unlock()
		return nil, false, terminal
	}
	c.nextID++
	if c.nextID == 0 {
		c.pendingMu.Unlock()
		return nil, false, errorf(CodeConnectionClosed, "request ID exhausted")
	}
	id := requestID{raw: strconv.FormatUint(c.nextID, 10), key: "n:" + strconv.FormatUint(c.nextID, 10)}
	call := pendingCall{response: make(chan message, 1)}
	c.pending[id.key] = call
	c.pendingMu.Unlock()

	removePending := func() {
		c.pendingMu.Lock()
		delete(c.pending, id.key)
		c.pendingMu.Unlock()
	}
	request := struct {
		ID     requestID       `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{ID: id, Method: method, Params: encodedParams}
	writeDone := make(chan error, 1)
	go func() { writeDone <- c.codec.writeMessage(request) }()
	select {
	case err := <-writeDone:
		if err != nil {
			removePending()
			c.abortTransport()
			return nil, false, errorf(CodeConnectionClosed, "native request write failed")
		}
	case <-ctx.Done():
		removePending()
		c.abortTransport()
		return nil, false, wrapError(CodeTimeout, ctx.Err())
	case <-c.done:
		removePending()
		return nil, false, c.terminalError()
	}

	select {
	case response := <-call.response:
		if response.nativeError != nil {
			mapped := mapNativeError(response.nativeError)
			if mapped.detail != "" {
				mapped.detail = method + ": " + mapped.detail
			}
			return nil, true, mapped
		}
		return response.result, true, nil
	case <-ctx.Done():
		removePending()
		return nil, true, wrapError(CodeTimeout, ctx.Err())
	case <-c.done:
		removePending()
		return nil, true, c.terminalError()
	}
}

func mapNativeError(nativeError *wireError) *Error {
	mapped := &Error{Code: "nativeRequestFailed"}
	code := nativeError.Code
	mapped.NativeCode = &code
	var data struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if len(nativeError.Data) > 0 {
		_ = decodeStrict(nativeError.Data, &data)
	}
	switch data.Code {
	case "proto.sessionNotFound":
		mapped.Code = CodeStaleBinding
	case CodeRuntimeNotReady, CodeModelUnavailable, CodeUnsupportedCap:
		mapped.Code = data.Code
	case "sessionBusy", "staleGeneration", "desktopProjectUnavailable", "rebindUnconfirmed":
		mapped.Code = data.Code
	}
	if mapped.Code == "nativeRequestFailed" {
		switch nativeError.Message {
		case "Session not found", "proto.sessionNotFound":
			mapped.Code = CodeStaleBinding
		case "Session is not active", CodeRuntimeNotReady:
			mapped.Code = CodeRuntimeNotReady
		case CodeModelUnavailable:
			mapped.Code = CodeModelUnavailable
		}
	}
	if mapped.Code == "nativeRequestFailed" && nativeError.Code == -32602 {
		mapped.Code = CodeInvalidProtocol
		mapped.detail = "native request rejected"
	}
	if data.Name == "ZodError" || data.Name == "SessionLifecycleError" || data.Name == "Error" {
		mapped.detail += ": " + data.Name
	}
	return mapped
}

func (c *Connection) finish(err error) {
	c.doneOnce.Do(func() {
		c.pendingMu.Lock()
		if c.terminal == nil {
			c.terminal = err
		}
		c.pending = make(map[string]pendingCall)
		c.pendingMu.Unlock()
		close(c.done)
	})
}

func (c *Connection) terminalError() error {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	if c.terminal == nil {
		return errorf(CodeConnectionClosed, "connection closed")
	}
	c.methodMu.Lock()
	method := c.lastMethod
	c.methodMu.Unlock()
	if typed, ok := c.terminal.(*Error); ok && typed.detail == "" && method != "" {
		copy := *typed
		copy.detail = "last native method: " + method
		return &copy
	}
	return c.terminal
}

func (c *Connection) abortTransport() {
	c.abortOnce.Do(func() {
		if c.readerClose != nil {
			_ = c.readerClose.Close()
		}
		if c.writerClose != nil {
			_ = c.writerClose.Close()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	})
}

// Close closes this transport and, when present, only the child owned by this connection.
func (c *Connection) Close(ctx context.Context) error {
	c.closeOnce.Do(func() {
		ctx, cancel := withDefaultDeadline(ctx, closeTimeout)
		defer cancel()
		if c.writerClose != nil {
			_ = c.writerClose.Close()
		}
		if c.cmd == nil {
			c.abortTransport()
			<-c.done
			c.closeErr = nil
			return
		}
		select {
		case <-c.processDone:
			c.closeErr = nil
		case <-ctx.Done():
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			c.abortTransport()
			c.closeErr = wrapError(CodeTimeout, ctx.Err())
		}
		c.abortTransport()
	})
	return c.closeErr
}

func (c *Connection) terminalDone() <-chan struct{} { return c.done }

// Notifications returns bounded, validated lifecycle observations.
func (c *Connection) Notifications() <-chan Notification { return c.notifications }

// Generation returns the adapter fence assigned by supervisor core.
func (c *Connection) Generation() uint64 { return c.generation }

// SetModelResolver attaches the workspace owner's resolver before a work send.
// Lifecycle observation and recovery do not require a model inventory.
func (c *Connection) SetModelResolver(resolver ModelResolver) {
	c.resolver = resolver
}

func (c *Connection) Healthy() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// LastEffectCode reports only the fixed public effect of refused host callbacks.
func (c *Connection) LastEffectCode() string {
	c.methodMu.Lock()
	defer c.methodMu.Unlock()
	return c.lastEffectCode
}

// CheckGeneration rejects use through a stale actor fence.
func (c *Connection) CheckGeneration(generation uint64) error {
	if generation != c.generation {
		return errorf("staleGeneration", "stale connection generation")
	}
	return nil
}

func (c *Connection) Workspace() WorkspaceBinding { return c.binding }

// PackageVersion returns the version captured from verified package provenance during Connect.
func (c *Connection) PackageVersion() string { return c.packageVersion }
