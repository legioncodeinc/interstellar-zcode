//go:build darwin

package runtime

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

// Run the actual plugin client, Go MCP subprocess, private socket and extension
// handshake in a disposable home. The extension gets no session API. No
// provider, real project, LaunchAgent or installed identity participates.
func TestNativeSupervisorDetection(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	scripts, err := filepath.Abs("../../../plugins/interstellar-zcode/scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(scripts); os.IsNotExist(err) {
		t.Skip("plugin not bundled with module")
	}
	// macOS limits Unix socket paths to 103 bytes including the entire
	// per-user Application Support path. Keep the temporary home short.
	home := filepath.Join("/private/tmp", rand.Text()[:7])
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	exe := filepath.Join(home, "Applications/Interstellar Supervisor.app/Contents/MacOS/interstellar-supervisor")
	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", exe, "../../cmd/supervisor")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	f := newRuntimeFixture(t)
	b := f.backends["a"]
	actor, err := b.workspace()
	if err != nil {
		t.Fatal(err)
	}
	binding := actor.Binding()
	binding.Workspace.WorkspacePath, err = filepath.EvalSymlinks(binding.Workspace.WorkspacePath)
	if err != nil {
		t.Fatal(err)
	}
	key := binding.WorkspaceKey
	client := f.clients["a:tars"]
	root := filepath.Join(home, "Library/Application Support/Interstellar Supervisor/state")
	files, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, value any) {
		t.Helper()
		if err := files.WriteJSON("projects/"+key+"/"+name, value); err != nil {
			t.Fatal(err)
		}
	}
	put("binding.json", binding)
	put("roster.json", actor.Roster())
	put("crew/TARS.json", map[string]any{"session": client.identity.SessionID, "role": "TARS", "principal": "prin_fixture", "generation": 1})
	ids, err := store.Open(filepath.Join(home, "Library/Application Support/Interstellar/identities"))
	if err != nil {
		t.Fatal(err)
	}
	synthetic := clientauth.IdentityFile{SchemaVersion: 1, Identity: client.identity, PrivateKey: base64.RawURLEncoding.EncodeToString(client.privateKey.Seed())}
	if err = ids.WriteJSON("test/identity.json", synthetic); err != nil {
		t.Fatal(err)
	}
	service := core.NewService(func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		return (handshakeDispatcher{engine: f.engine}).Dispatch(ctx, api.Request{Method: method, Params: params})
	})
	bridge, err := ipc.ListenDesktop(root)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	b.desktop = bridge
	if err = service.Register(key, b); err != nil {
		t.Fatal(err)
	}
	server, err := ipc.Listen(root, service.Generation(), os.Getpid(), service)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go server.Serve(ctx)

	probe := func(session, want, reason string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, node, filepath.Join(scripts, "supervisor-client.mjs"), "mode")
		cmd.Dir = binding.Workspace.WorkspacePath
		cmd.Env = []string{"HOME=" + home, "ZCODE_SESSION_ID=" + session, "ZCODE_PROJECT_DIR=" + cmd.Dir}
		data, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var status struct{ Mode, Reason, Role string }
		if json.Unmarshal(data, &status) != nil || status.Mode != want || status.Reason != reason || (want == "supervised" && status.Role != "TARS") {
			t.Fatalf("expected %s/%s, got %s", want, reason, data)
		}
		t.Logf("%s (%s)", status.Mode, status.Reason)
	}
	probe("sess_ordinary", "plugin-only", "other-task-in-crew-workspace")
	probe(client.identity.SessionID, "disconnected", "desktop-offline")
	extension := exec.CommandContext(ctx, node, "--input-type=module", "-e",
		"const {activate}=await import(process.argv[1]);activate({log:{info(){},warn(){}}});", filepath.Join(scripts, "desktop-extension.mjs"))
	extension.Env = []string{"HOME=" + home}
	if err = extension.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if extension.ProcessState == nil {
			_ = extension.Wait()
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !bridge.Connected() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !bridge.Connected() {
		t.Fatal("extension did not attach")
	}
	probe(client.identity.SessionID, "supervised", "connected")
	if err = extension.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = extension.Wait()
	probe(client.identity.SessionID, "disconnected", "desktop-offline")
	if len(f.hosts["a"].sentText()) != 0 {
		t.Fatal("mode check sent a turn")
	}
}
