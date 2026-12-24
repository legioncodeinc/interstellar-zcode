//go:build darwin

package ipc

import (
	"context"
	"encoding/json"
	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDesktopLocalAdapter(t *testing.T) {
	dir, err := os.MkdirTemp("/private/tmp", "is-dd-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	d, err := ListenDesktop(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	r := DesktopRequest{Action: "inspect", SessionID: "sess_example", RequestID: "lookup-01"}
	if _, err := d.Call(ctx, r); api.ErrorCode(err) != "desktopDisconnected" {
		t.Fatal("missing extension was treated as ready")
	}
	conn, err := net.Dial("unix", filepath.Join(dir, "control", "ui.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	dec := json.NewDecoder(conn)
	enc := json.NewEncoder(conn)
	var hello struct{ Challenge, Proof string }
	if dec.Decode(&hello) != nil || hello.Proof != desktopProof(d.secret, "server", hello.Challenge) {
		t.Fatal("missing server proof")
	}
	if err := enc.Encode(map[string]string{"proof": desktopProof(d.secret, "extension", hello.Challenge)}); err != nil {
		t.Fatal(err)
	}
	for {
		d.mu.Lock()
		connected := d.peer != nil
		d.mu.Unlock()
		if connected && d.Connected() {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	go func() {
		for _, id := range []string{r.RequestID, "wrong"} {
			var req DesktopRequest
			if dec.Decode(&req) != nil || req != r {
				return
			}
			if enc.Encode(DesktopReply{RequestID: id, SessionID: req.SessionID, State: "idle", Code: "ok"}) != nil {
				return
			}
		}
	}()
	if result, err := d.Call(ctx, r); err != nil || result.State != "idle" {
		t.Fatalf("inspect failed: %v", err)
	}
	if _, err := d.Call(ctx, r); api.ErrorCode(err) != "desktopOutcomeUnknown" {
		t.Fatal("a mismatched response was accepted")
	}
	if _, err := d.Call(ctx, r); api.ErrorCode(err) != "desktopDisconnected" {
		t.Fatal("unknown operation was replayed")
	}
	if d.Connected() {
		t.Fatal("closed extension still connected")
	}
}

// This exercises the shipped extension's real framing against Go, with
// a synthetic Desktop facade and no app, provider, or user state.
func TestDesktopExtensionLocalHandshake(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node not available")
	}
	file, err := filepath.Abs("../../../plugins/interstellar-zcode/scripts/desktop-extension.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Skip("extension not packaged with module")
	}
	home, err := os.MkdirTemp("/private/tmp", "ed")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	root := filepath.Join(home, "Library/Application Support/Interstellar Supervisor/state")
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	d, err := ListenDesktop(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", `
const {activate}=await import(process.argv[1]);
const path=process.env.HOME;
activate({sessions:{async readSession({sessionId}){
return {view:"summary", summary:{status:"idle",availableActions:["openSession"],session:{sessionId,workspacePath:path,kind:"app"}}}
},async openSession({session}){return {status:"opened",session}}},log:{info(){},warn(){}}});
`, file)
	cmd.Env = []string{"HOME=" + home}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	for {
		d.mu.Lock()
		active := d.peer != nil
		d.mu.Unlock()
		if active {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("no extension handshake")
		case <-time.After(50 * time.Millisecond):
		}
	}
	got, err := d.Call(ctx, DesktopRequest{Action: "inspect", RequestID: "inspect-1234", SessionID: "sess_test", Path: home})
	if err != nil || got.State != "idle" || got.SessionID != "sess_test" {
		t.Fatalf("unexpected local extension result: %v %v", got, err)
	}

	opened, err := d.Call(ctx, DesktopRequest{Action: "open", RequestID: "open-1234", SessionID: "sess_test", Path: home})
	if err != nil || opened.State != "opened" || opened.SessionID != "sess_test" {
		t.Fatalf("open failed: %+v %v", opened, err)
	}
}
