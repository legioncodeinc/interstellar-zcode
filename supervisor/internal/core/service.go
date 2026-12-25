// Package core coordinates independent workspace backends and bounded lifecycle scheduling.
package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

// Backend owns exactly one workspace. Implementations must never accept another workspace key.
type Backend interface {
	Dispatch(context.Context, api.Request) (json.RawMessage, error)
	Snapshot(context.Context) (json.RawMessage, error)
	Close(context.Context) error
}

type LifecycleBackend interface {
	Probe(context.Context)
}

type HandshakeHandler func(context.Context, string, json.RawMessage) (json.RawMessage, error)
type RevocationHandler func(context.Context, string, uint64) (json.RawMessage, error)

type Service struct {
	generation    uint64
	instanceStart time.Time
	handshake     HandshakeHandler
	revocation    RevocationHandler
	shutdown      func()

	mu         sync.RWMutex
	workspaces map[string]*workspaceSlot
	closed     bool

	schedulerMu      sync.RWMutex
	lifecycleEnabled bool
	probeInterval    time.Duration
	paused           atomic.Bool

	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	probeMu         sync.Mutex
	probeRunning    bool
	probeDone       chan struct{}
	probeCancel     context.CancelFunc
}

type workspaceSlot struct {
	gate    sync.RWMutex // fences admitted requests and probes from removal
	retired bool
	backend Backend
	mu      sync.Mutex
}

func NewService(handshake HandshakeHandler) *Service {
	seed := make([]byte, 8)
	_, _ = rand.Read(seed)
	generation := binary.BigEndian.Uint64(seed)
	if generation == 0 {
		generation = 1
	}
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())
	return &Service{
		generation:      generation,
		instanceStart:   time.Now().UTC(),
		handshake:       handshake,
		workspaces:      make(map[string]*workspaceSlot),
		probeInterval:   30 * time.Second,
		lifecycleCtx:    lifecycleCtx,
		lifecycleCancel: lifecycleCancel,
	}
}

func (s *Service) Generation() uint64                      { return s.generation }
func (s *Service) SetHandshake(handler HandshakeHandler)   { s.handshake = handler }
func (s *Service) SetRevocation(handler RevocationHandler) { s.revocation = handler }
func (s *Service) SetShutdown(shutdown func())             { s.shutdown = shutdown }
func (s *Service) SetLifecycle(enabled bool, interval time.Duration) {
	if interval < time.Second {
		interval = time.Second
	}
	s.schedulerMu.Lock()
	s.lifecycleEnabled = enabled
	s.probeInterval = interval
	s.schedulerMu.Unlock()
}
func (s *Service) LifecycleEnabled() bool {
	s.schedulerMu.RLock()
	defer s.schedulerMu.RUnlock()
	return s.lifecycleEnabled && !s.paused.Load()
}
func (s *Service) SetPaused(paused bool) {
	s.paused.Store(paused)
	if paused {
		s.probeMu.Lock()
		cancel := s.probeCancel
		s.probeMu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}
func (s *Service) Paused() bool { return s.paused.Load() }

func (s *Service) isClosed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.closed
}

func (s *Service) Register(key string, backend Backend) error {
	return s.RegisterPrepared(key, backend, nil)
}

// RegisterPrepared publishes the backend only after the local operator has
// committed a verified rebind. No MCP request can call this transition.
func (s *Service) RegisterPrepared(key string, backend Backend, prepare func() error) error {
	if key == "" || backend == nil {
		return api.Reject("workspaceUnknown")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return api.Reject("workspaceDisabled")
	}
	if _, exists := s.workspaces[key]; exists {
		return api.Reject("workspaceConflict")
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}
	s.workspaces[key] = &workspaceSlot{backend: backend}
	return nil
}

func (s *Service) Handle(ctx context.Context, req api.Request) (json.RawMessage, error) {
	switch req.Method {
	case "connectionInfo":
		return api.JSON(map[string]any{
			"schemaVersion":          1,
			"protocolVersion":        1,
			"instanceGeneration":     s.generation,
			"principalProofRequired": true,
			"resultEnvelope":         "negotiated",
			"maxRequestBytes":        api.MaxRequestBytes,
			"maxMessageBodyChars":    4000,
		})
	case "connection_start", "connection_proof":
		if s.handshake == nil {
			return nil, api.Reject("principalProofRequired")
		}
		return s.handshake(ctx, req.Method, req.Params)
	case "operator_status":
		return s.status(ctx)
	case "operator_pause":
		var params struct {
			Paused bool `json:"paused"`
		}
		if err := strictParams(req.Params, &params); err != nil {
			return nil, api.Reject("invalidToolInput")
		}
		s.SetPaused(params.Paused)
		return api.JSON(map[string]any{"ok": true, "paused": params.Paused})
	case "operator_check":
		if s.Paused() {
			return nil, api.Reject("lifecyclePaused")
		}
		if s.isClosed() {
			return nil, api.Reject("supervisorUnavailable")
		}
		probeCtx, started := s.beginProbe(s.lifecycleCtx)
		if started {
			go func() {
				defer s.finishProbe()
				s.runProbe(probeCtx)
			}()
		}
		return api.JSON(map[string]any{"ok": true})
	case "operator_revoke":
		var params struct {
			PrincipalID string `json:"principalId"`
			Generation  uint64 `json:"generation"`
		}
		if strictParams(req.Params, &params) != nil || params.PrincipalID == "" || params.Generation == 0 || s.revocation == nil {
			return nil, api.Reject("principalRevocationFailed")
		}
		return s.revocation(ctx, params.PrincipalID, params.Generation)
	case "operator_shutdown":
		if s.shutdown != nil {
			s.shutdown()
		}
		return api.JSON(map[string]any{"ok": true})
	}
	if req.WorkspaceKey == "" {
		return nil, api.Reject("workspaceScopeRejected")
	}
	s.mu.RLock()
	slot := s.workspaces[req.WorkspaceKey]
	s.mu.RUnlock()
	if slot == nil {
		return nil, api.Reject("workspaceUnknown")
	}
	// Desktop can run the recipient's prompt hook before returning send
	// admission. A signed roster read must finish even while that route holds
	// the workspace lock. Dispatch still authenticates the request and the
	// actor takes its own snapshot lock. Keep mutations serialized.
	if req.Method != "role_list" {
		slot.mu.Lock()
		defer slot.mu.Unlock()
	}
	slot.gate.RLock()
	defer slot.gate.RUnlock()
	if slot.retired {
		return nil, api.Reject("workspaceDisabled")
	}
	return slot.backend.Dispatch(ctx, req)
}

func (s *Service) status(ctx context.Context) (json.RawMessage, error) {
	s.mu.RLock()
	keys := make([]string, 0, len(s.workspaces))
	slots := make([]*workspaceSlot, 0, len(s.workspaces))
	for key, slot := range s.workspaces {
		keys = append(keys, key)
		slots = append(slots, slot)
	}
	s.mu.RUnlock()
	type row struct {
		key      string
		snapshot json.RawMessage
		err      error
	}
	rows := make(chan row, len(slots))
	var wg sync.WaitGroup
	for index := range slots {
		wg.Add(1)
		go func(key string, slot *workspaceSlot) {
			defer wg.Done()
			snapshot, err := slot.backend.Snapshot(ctx)
			rows <- row{key: key, snapshot: snapshot, err: err}
		}(keys[index], slots[index])
	}
	wg.Wait()
	close(rows)
	result := make(map[string]json.RawMessage, len(slots))
	state := "healthy"
	for row := range rows {
		if row.err != nil || len(row.snapshot) == 0 || !json.Valid(row.snapshot) {
			state = "degraded"
			failure, _ := json.Marshal(map[string]any{"state": "degraded", "lastErrorCode": "workspaceSnapshotFailed"})
			row.snapshot = failure
		}
		var health struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(row.snapshot, &health); err == nil && health.State == "degraded" {
			state = "degraded"
		}
		result[row.key] = row.snapshot
	}
	return api.JSON(map[string]any{
		"schemaVersion":      1,
		"instanceGeneration": s.generation,
		"startedAt":          s.instanceStart.Format(time.RFC3339),
		"state":              state,
		"lifecycleEnabled":   s.LifecycleEnabled(),
		"workspaces":         result,
	})
}

func (s *Service) RunScheduler(ctx context.Context) {
	for {
		s.schedulerMu.RLock()
		interval := s.probeInterval
		s.schedulerMu.RUnlock()
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !s.LifecycleEnabled() {
			continue
		}
		s.probeAll(ctx)
	}
}

func (s *Service) beginProbe(parent context.Context) (context.Context, bool) {
	if parent == nil {
		parent = context.Background()
	}
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	if s.probeRunning || s.Paused() || s.isClosed() || parent.Err() != nil {
		return nil, false
	}
	probeCtx, cancel := context.WithCancel(s.lifecycleCtx)
	stopParent := context.AfterFunc(parent, cancel)
	s.probeRunning = true
	s.probeDone = make(chan struct{})
	s.probeCancel = func() {
		stopParent()
		cancel()
	}
	return probeCtx, true
}

func (s *Service) finishProbe() {
	s.probeMu.Lock()
	cancel := s.probeCancel
	s.probeCancel = nil
	s.probeRunning = false
	close(s.probeDone)
	s.probeMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) probeAll(ctx context.Context) {
	probeCtx, started := s.beginProbe(ctx)
	if !started {
		return
	}
	defer s.finishProbe()
	s.runProbe(probeCtx)
}

func (s *Service) runProbe(ctx context.Context) {
	s.mu.RLock()
	slots := make([]*workspaceSlot, 0, len(s.workspaces))
	for _, slot := range s.workspaces {
		slots = append(slots, slot)
	}
	s.mu.RUnlock()
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, slot := range slots {
		probe, ok := slot.backend.(LifecycleBackend)
		if !ok {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Add(1)
		go func(probe LifecycleBackend) {
			defer wg.Done()
			defer func() { <-sem }()
			slot.gate.RLock()
			defer slot.gate.RUnlock()
			if !slot.retired {
				probe.Probe(ctx)
			}
		}(probe)
	}
}

func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	backends := make([]Backend, 0, len(s.workspaces))
	for _, slot := range s.workspaces {
		backends = append(backends, slot.backend)
	}
	s.mu.Unlock()
	s.lifecycleCancel()
	s.probeMu.Lock()
	probeRunning := s.probeRunning
	probeDone := s.probeDone
	s.probeMu.Unlock()
	if probeRunning {
		select {
		case <-probeDone:
		case <-ctx.Done():
		}
	}
	for _, backend := range backends {
		_ = backend.Close(ctx)
	}
	return nil
}

func strictParams(data []byte, value any) error {
	if len(data) == 0 {
		data = []byte("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value)
}

// CheckCrewReply is local to the desktop controller. It has no IPC or MCP
// method. The caller already checked the signed recipient's delivery receipt.
func (s *Service) CheckCrewReply(ctx context.Context, key, session, input, expected string) error {
	s.mu.RLock()
	slot := s.workspaces[key]
	s.mu.RUnlock()
	if slot == nil {
		return api.Reject("workspaceUnknown")
	}
	host, ok := slot.backend.(interface {
		CheckCrewReply(context.Context, string, string, string) error
	})
	if !ok {
		return api.Reject("unsupportedCapability")
	}
	return host.CheckCrewReply(ctx, session, input, expected)
}

// Detach is reserved for the native operator. Never queue removal behind a
// delivery, or let a previously queued call resume on a replacement backend.
func (s *Service) Detach(ctx context.Context, key string, persist func() error) error {
	s.mu.RLock()
	slot := s.workspaces[key]
	s.mu.RUnlock()
	if slot == nil || persist == nil {
		return api.Reject("workspaceUnknown")
	}
	if !slot.mu.TryLock() {
		return api.Reject("workspaceBusy")
	}
	defer slot.mu.Unlock()
	// Allow the last background probe to finish. Block further snapshots of
	// authority until the binding and per-workspace authentication are fenced.
	slot.gate.Lock()
	defer slot.gate.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	if s.closed || slot.retired || s.workspaces[key] != slot {
		s.mu.Unlock()
		return api.Reject("workspaceDisabled")
	}
	if err := persist(); err != nil {
		s.mu.Unlock()
		return err
	}
	slot.retired = true
	delete(s.workspaces, key)
	s.mu.Unlock()
	return slot.backend.Close(ctx)
}
