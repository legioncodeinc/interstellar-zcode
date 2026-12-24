package ipc

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

// Desktop is an outbound-only adapter. The extension cannot dispatch
// supervisor operations, name a principal, or ask for arbitrary workspace data.
type Desktop struct {
	mu       sync.Mutex
	listener *net.UnixListener
	peer     *net.UnixConn
	attached atomic.Pointer[net.UnixConn]
	reader   *bufio.Reader
	secret   []byte
	keyFile  string
	closed   bool
}

type DesktopRequest struct {
	Action    string `json:"action"`
	Path      string `json:"path"`
	SessionID string `json:"sessionId,omitempty"`
	AnchorID  string `json:"anchorId,omitempty"`
	RequestID string `json:"requestId"`
	Prompt    string `json:"prompt,omitempty"`
	Model     string `json:"model,omitempty"`
	CommandID string `json:"commandId,omitempty"`
}
type DesktopReply struct {
	RequestID string `json:"requestId"`
	Code      string `json:"code"`
	SessionID string `json:"sessionId,omitempty"`
	CommandID string `json:"commandId,omitempty"`
	State     string `json:"state,omitempty"`
	Reply     string `json:"reply,omitempty"`
}

// ListenDesktop is called only by the instance holding the supervisor lock.
func ListenDesktop(root string) (*Desktop, error) {
	control := filepath.Join(root, "control")
	if err := privateMkdirAll(control); err != nil {
		return nil, err
	}
	socket := filepath.Join(control, "ui.sock")
	if info, err := os.Lstat(socket); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, api.Reject("instanceConflict")
		}
		if err = os.Remove(socket); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: socket})
	if err != nil {
		return nil, err
	}
	d := &Desktop{listener: listener, secret: make([]byte, 32), keyFile: filepath.Join(control, "desktop.json")}
	if err = os.Chmod(socket, 0600); err == nil {
		_, err = rand.Read(d.secret)
	}
	if err == nil {
		if info, e := os.Lstat(d.keyFile); e == nil {
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
				listener.Close()
				return nil, api.Reject("instanceConflict")
			}
			err = os.Remove(d.keyFile)
		}
	}
	if err == nil {
		err = writePrivate(d.keyFile, hex.EncodeToString(d.secret))
	}
	if err != nil {
		listener.Close()
		return nil, err
	}
	go d.accept()
	return d, nil
}
func desktopProof(secret []byte, side, challenge string) string {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("interstellar.desktop.v1/" + side + "/" + challenge))
	return hex.EncodeToString(h.Sum(nil))
}
func (d *Desktop) accept() {
	for {
		c, err := d.listener.AcceptUnix()
		if err != nil {
			return
		}
		if !sameUser(c) {
			c.Close()
			continue
		}
		if !d.attach(c) {
			c.Close()
		}
	}
}
func (d *Desktop) attach(c *net.UnixConn) bool {
	c.SetDeadline(time.Now().Add(4 * time.Second))
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return false
	}
	challenge := hex.EncodeToString(buf)
	if err := json.NewEncoder(c).Encode(map[string]string{"challenge": challenge, "proof": desktopProof(d.secret, "server", challenge)}); err != nil {
		return false
	}
	r := bufio.NewReaderSize(c, 64*1024)
	line, err := r.ReadSlice('\n')
	var hello struct{ Proof string }
	if err != nil || len(line) > 256 || json.Unmarshal(line, &hello) != nil || !hmac.Equal([]byte(hello.Proof), []byte(desktopProof(d.secret, "extension", challenge))) {
		return false
	}
	c.SetDeadline(time.Time{})
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	if d.peer != nil {
		d.peer.Close()
	}
	d.peer = c
	d.attached.Store(c)
	d.reader = r
	return true
}
func (d *Desktop) Close() {
	d.listener.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	if d.peer != nil {
		d.peer.Close()
		d.peer = nil
		d.attached.Store(nil)
	}
	_ = os.Remove(d.keyFile)
}
func (d *Desktop) Call(ctx context.Context, req DesktopRequest) (DesktopReply, error) {
	var out DesktopReply
	if d == nil {
		return out, api.Reject("desktopDisconnected")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if d.peer == nil || d.closed {
		return out, api.Reject("desktopDisconnected")
	}
	deadline := time.Now().Add(45 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(deadline) {
		deadline = t
	}
	d.peer.SetDeadline(deadline)
	err := json.NewEncoder(d.peer).Encode(req)
	if err == nil {
		var line []byte
		line, err = d.reader.ReadSlice('\n')
		if err == nil {
			err = json.Unmarshal(line, &out)
		}
		if err == nil && out.RequestID != req.RequestID {
			err = errors.New("mismatched Desktop response")
		}
	}
	if err != nil {
		d.peer.Close()
		d.peer = nil
		d.attached.Store(nil)
		return DesktopReply{}, api.Reject("desktopOutcomeUnknown")
	}
	d.peer.SetDeadline(time.Time{})
	if out.Code != "ok" {
		switch out.Code {
		case "permission", "not-granted", "unavailable", "invalid-input", "forbidden", "rejected", "unknown", "ambiguous", "unsupported", "mismatch", "busy", "missing", "incompatible", "not-declared", "failed", "needs_attention":
			return out, api.Reject("desktop-" + out.Code)
		}
		return out, api.Reject("desktopRejected")
	}
	return out, nil
}

// WaitForOperation only asks about an already admitted operation. It never
// submits a turn, even when the extension disconnects or ZCode is busy.
func (d *Desktop) WaitForOperation(ctx context.Context, path, id, command, expected string) error {
	if id == "" || command == "" || expected == "" {
		return api.Reject("desktop-mismatch")
	}
	for {
		marker := make([]byte, 16)
		if _, err := rand.Read(marker); err != nil {
			return err
		}
		result, err := d.Call(ctx, DesktopRequest{Action: "wait", Path: path, SessionID: id, CommandID: command, RequestID: hex.EncodeToString(marker), Prompt: expected})
		if err != nil {
			return err
		}
		if result.SessionID != id || result.CommandID != command {
			return api.Reject("desktop-mismatch")
		}
		switch result.State {
		case "completed":
			return nil
		case "accepted", "queued", "running":
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(450 * time.Millisecond):
			}
		default:
			return api.Reject("desktop-unconfirmed")
		}
	}
}

// Connected checks the authenticated socket, without waiting behind a provider
// turn, consuming a reply or sending a probe to Desktop.
func (d *Desktop) Connected() bool {
	if d == nil {
		return false
	}
	peer := d.attached.Load()
	return peer != nil && peerAlive(peer)
}
