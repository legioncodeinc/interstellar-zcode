// Package ipc provides same-user local Unix-socket transport for front ends.
package ipc

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

const maxConnections = 64

type Instance struct {
	SchemaVersion int    `json:"schemaVersion"`
	Generation    uint64 `json:"generation"`
	PID           int    `json:"pid"`
}

type Server struct {
	root          string
	handler       api.Handler
	listener      *net.UnixListener
	lock          *os.File
	instance      Instance
	closeOnce     atomic.Bool
	operatorToken []byte
}

func Listen(root string, generation uint64, pid int, handler api.Handler) (*Server, error) {
	if generation == 0 || pid <= 0 || root == "" {
		return nil, api.Reject("instanceConflict")
	}
	control := filepath.Join(root, "control")
	if err := privateMkdirAll(control); err != nil {
		return nil, api.Reject("storageRejected")
	}
	lockPath := filepath.Join(control, "core.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		stale, staleErr := staleLock(lockPath)
		if staleErr != nil || !stale {
			return nil, api.Reject("instanceConflict")
		}
		if removeErr := os.Remove(lockPath); removeErr != nil {
			return nil, api.Reject("instanceConflict")
		}
		lock, err = os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	if err != nil {
		return nil, api.Reject("instanceConflict")
	}
	socket := filepath.Join(control, "supervisor.sock")
	if info, statErr := os.Lstat(socket); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			lock.Close()
			os.Remove(lockPath)
			return nil, api.Reject("instanceConflict")
		}
		conn, dialErr := net.DialTimeout("unix", socket, 100*time.Millisecond)
		if dialErr == nil {
			conn.Close()
			lock.Close()
			os.Remove(lockPath)
			return nil, api.Reject("instanceConflict")
		}
		if removeErr := os.Remove(socket); removeErr != nil {
			lock.Close()
			os.Remove(lockPath)
			return nil, api.Reject("instanceConflict")
		}
	}
	address := &net.UnixAddr{Name: socket, Net: "unix"}
	listener, err := net.ListenUnix("unix", address)
	if err != nil {
		lock.Close()
		os.Remove(lockPath)
		return nil, api.Reject("instanceConflict")
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		listener.Close()
		lock.Close()
		os.Remove(lockPath)
		os.Remove(socket)
		return nil, api.Reject("instanceConflict")
	}
	s := &Server{root: root, handler: handler, listener: listener, lock: lock, instance: Instance{SchemaVersion: 1, Generation: generation, PID: pid}}
	_ = os.Remove(filepath.Join(control, "operator.token"))
	s.operatorToken = make([]byte, 32)
	if _, err := rand.Read(s.operatorToken); err != nil {
		s.Close()
		return nil, api.Reject("instanceConflict")
	}
	if err := writePrivate(filepath.Join(control, "operator.token"), s.operatorToken); err != nil {
		s.Close()
		return nil, err
	}
	lockData, _ := json.Marshal(s.instance)
	if _, err := lock.Write(append(lockData, '\n')); err != nil {
		s.Close()
		return nil, api.Reject("storageRejected")
	}
	if err := lock.Sync(); err != nil {
		s.Close()
		return nil, api.Reject("storageRejected")
	}
	instancePath := filepath.Join(control, "instance.json")
	if err := os.Remove(instancePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.Close()
		return nil, api.Reject("storageRejected")
	}
	if err := writePrivate(instancePath, s.instance); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func staleLock(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 1024 {
		return false, api.Reject("instanceConflict")
	}
	var instance Instance
	if err := json.Unmarshal(data, &instance); err != nil || instance.PID <= 0 {
		return false, api.Reject("instanceConflict")
	}
	err = syscall.Kill(instance.PID, 0)
	return errors.Is(err, syscall.ESRCH), nil
}

func (s *Server) Serve(ctx context.Context) error {
	sem := make(chan struct{}, maxConnections)
	for {
		conn, err := s.listener.AcceptUnix()
		if err != nil {
			if s.closeOnce.Load() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		select {
		case sem <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		go func() {
			defer func() { <-sem }()
			defer conn.Close()
			s.serveConn(ctx, conn)
		}()
	}
}

func (s *Server) serveConn(ctx context.Context, conn *net.UnixConn) {
	_ = conn.SetDeadline(time.Now().Add(65 * time.Second))
	if !sameUser(conn) {
		return
	}
	var req api.Request
	decoder := json.NewDecoder(io.LimitReader(conn, api.MaxRequestBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeResponse(conn, api.Response{ProtocolVersion: api.ProtocolVersion, Generation: s.instance.Generation, Error: &api.Error{Code: "invalidProtocolEnvelope"}})
		return
	}
	if req.ProtocolVersion != api.ProtocolVersion || req.Method == "" {
		writeResponse(conn, api.Response{ProtocolVersion: api.ProtocolVersion, Generation: s.instance.Generation, Error: &api.Error{Code: "invalidProtocolEnvelope"}})
		return
	}
	if req.Generation != 0 && req.Generation != s.instance.Generation {
		writeResponse(conn, api.Response{ProtocolVersion: api.ProtocolVersion, Generation: s.instance.Generation, Error: &api.Error{Code: "staleGeneration"}})
		return
	}
	if privilegedOperatorMethod(req.Method) {
		var proof struct {
			OperatorTransportProof []byte `json:"operatorTransportProof"`
		}
		if err := decoder.Decode(&proof); err != nil || len(proof.OperatorTransportProof) != len(s.operatorToken) || subtle.ConstantTimeCompare(proof.OperatorTransportProof, s.operatorToken) != 1 {
			writeResponse(conn, api.Response{ProtocolVersion: api.ProtocolVersion, Generation: s.instance.Generation, Error: &api.Error{Code: "principalProofRequired"}})
			return
		}
	}
	result, err := s.handler.Handle(ctx, req)
	response := api.Response{ProtocolVersion: api.ProtocolVersion, Generation: s.instance.Generation, Result: result}
	if err != nil {
		response.Result = nil
		var domain *api.Error
		if errors.As(err, &domain) {
			response.Error = domain
		} else {
			response.Error = &api.Error{Code: api.ErrorCode(err)}
		}
	}
	writeResponse(conn, response)
}

func writeResponse(writer io.Writer, response api.Response) {
	encoder := json.NewEncoder(writer)
	_ = encoder.Encode(response)
}

func (s *Server) Close() error {
	if !s.closeOnce.CompareAndSwap(false, true) {
		return nil
	}
	err := s.listener.Close()
	s.lock.Close()
	os.Remove(filepath.Join(s.root, "control", "instance.json"))
	os.Remove(filepath.Join(s.root, "control", "core.lock"))
	os.Remove(filepath.Join(s.root, "control", "supervisor.sock"))
	os.Remove(filepath.Join(s.root, "control", "operator.token"))
	return err
}

func privilegedOperatorMethod(method string) bool {
	return method == "operator_status" || method == "operator_pause" || method == "operator_check" || method == "operator_shutdown" || method == "operator_revoke"
}

type Client struct {
	Root       string
	Generation uint64
}

func (c *Client) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	if req.ProtocolVersion == 0 {
		req.ProtocolVersion = api.ProtocolVersion
	}
	if c.Generation != 0 {
		req.Generation = c.Generation
	}
	var operatorToken []byte
	if privilegedOperatorMethod(req.Method) {
		tokenData, err := os.ReadFile(filepath.Join(c.Root, "control", "operator.token"))
		if err != nil || json.Unmarshal(tokenData, &operatorToken) != nil || len(operatorToken) != 32 {
			return nil, api.Reject("principalProofRequired")
		}
	}
	dialer := &net.Dialer{}
	conn, err := dialer.DialContext(ctx, "unix", filepath.Join(c.Root, "control", "supervisor.sock"))
	if err != nil {
		return nil, api.Reject("supervisorUnavailable")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(65 * time.Second))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, api.Reject("supervisorUnavailable")
	}
	if privilegedOperatorMethod(req.Method) {
		if err := json.NewEncoder(conn).Encode(map[string]any{"operatorTransportProof": operatorToken}); err != nil {
			return nil, api.Reject("supervisorUnavailable")
		}
	}
	var response api.Response
	decoder := json.NewDecoder(bufio.NewReader(io.LimitReader(conn, api.MaxResponseBytes+1)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return nil, api.Reject("invalidProtocolEnvelope")
	}
	if response.ProtocolVersion != api.ProtocolVersion || response.Generation == 0 {
		return nil, api.Reject("invalidProtocolEnvelope")
	}
	if c.Generation != 0 && response.Generation != c.Generation {
		return nil, api.Reject("staleGeneration")
	}
	if response.Error != nil {
		return nil, response.Error
	}
	return response.Result, nil
}

func CurrentGeneration(root string) (uint64, error) {
	data, err := os.ReadFile(filepath.Join(root, "control", "instance.json"))
	if err != nil || len(data) > 1024 {
		return 0, api.Reject("supervisorUnavailable")
	}
	var instance Instance
	if err := json.Unmarshal(data, &instance); err != nil || instance.Generation == 0 {
		return 0, api.Reject("invalidProtocolEnvelope")
	}
	return instance.Generation, nil
}

func privateMkdirAll(root string) error {
	current := filepath.Clean(root)
	if !filepath.IsAbs(current) {
		return fmt.Errorf("relative state root")
	}
	if err := os.MkdirAll(current, 0o700); err != nil {
		return err
	}
	for path := current; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return api.Reject("storageRejected")
		}
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		// Stop below the user-owned state parent; system directories need not be 0700.
		if filepath.Base(parent) == "Application Support" || parent == filepath.Dir(current) {
			break
		}
	}
	return os.Chmod(current, 0o700)
}

func writePrivate(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return api.Reject("storageRejected")
	}
	directory := filepath.Dir(path)
	if err := privateMkdirAll(directory); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return api.Reject("storageRejected")
	}
	ok := false
	defer func() {
		file.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	if _, err := file.Write(append(data, '\n')); err != nil {
		return api.Reject("storageRejected")
	}
	if err := file.Sync(); err != nil {
		return api.Reject("storageRejected")
	}
	ok = true
	return nil
}
