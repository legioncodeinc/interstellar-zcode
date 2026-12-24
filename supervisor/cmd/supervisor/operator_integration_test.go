package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/core"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func integrationRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRunMigrateRequiresExplicitApprovedRoot(t *testing.T) {
	root := integrationRoot(t)
	source := filepath.Join(root, "legacy")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "private.json"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"archive", "--source", source, "--state-root", filepath.Join(root, "state"), "--apply"}
	unapproved := filepath.Join(root, "unapproved")
	if err := RunMigrate(append(append([]string{}, base...), "--destination", unapproved)); api.ErrorCode(err) != "destinationNotApproved" {
		t.Fatalf("unapproved migration error = %v", err)
	}
	if _, err := os.Stat(unapproved); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unapproved destination exists: %v", err)
	}
	approved := filepath.Join(root, "approved")
	args := append(append([]string{}, base...), "--destination", approved, "--approved-root", root)
	if err := RunMigrate(args); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(approved, "files", "private.json")); err != nil {
		t.Fatalf("approved migration did not archive source: %v", err)
	}
}

func TestRunMailboxExportRequiresExplicitApprovedRoot(t *testing.T) {
	root := integrationRoot(t)
	stateRoot := filepath.Join(root, "state")
	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspaceKey := "ws1_0123456789abcdef0123"
	message := workspace.Message{SchemaVersion: 1, MessageID: "msg_private", WorkspaceKey: workspaceKey, TargetSessionID: "sess_coop", State: workspace.DeadLetter, Text: "private mailbox body"}
	if err := state.WriteJSON("projects/"+workspaceKey+"/mailboxes/sess_coop/msg_private.json", message); err != nil {
		t.Fatal(err)
	}
	base := []string{"export", "--state-root", stateRoot, "--workspace", workspaceKey, "--max-bytes", "1048576", "--apply"}
	unapproved := filepath.Join(root, "unapproved-export")
	if err := RunMailbox(append(append([]string{}, base...), "--destination", unapproved)); api.ErrorCode(err) != "destinationNotApproved" {
		t.Fatalf("unapproved export error = %v", err)
	}
	if _, err := os.Stat(unapproved); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unapproved export exists: %v", err)
	}
	approved := filepath.Join(root, "approved-export")
	args := append(append([]string{}, base...), "--destination", approved, "--approved-root", root)
	if err := RunMailbox(args); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(approved, "msg_private.json")); err != nil {
		t.Fatalf("approved export did not copy message: %v", err)
	}
}

func TestCommandLiveRevokeUsesAuthenticatedInstanceTransport(t *testing.T) {
	temporary, err := os.MkdirTemp("", "ipc-revoke-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(temporary) })
	root, err := filepath.EvalSymlinks(temporary)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := auth.NewEngine(auth.Config{})
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := auth.PublicKeyID(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := engine.RegisterPrincipal(auth.Principal{
		WorkspaceKey: "ws1_0123456789abcdef0123", SessionID: "sess_live_revoke",
		Role: auth.RoleTARS, PrincipalGeneration: 1, KeyID: keyID, PublicKey: publicKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ConfirmPrincipal(principal.ID, 1); err != nil {
		t.Fatal(err)
	}
	challenge, err := engine.StartConnection(context.Background(), keyID)
	if err != nil || challenge.ConnectionID == "" {
		t.Fatalf("live proof setup: %#v, %v", challenge, err)
	}
	service := core.NewService(nil)
	service.SetRevocation(func(_ context.Context, principalID string, generation uint64) (json.RawMessage, error) {
		revocation, err := engine.RevokePrincipal(principalID, generation)
		if err != nil {
			return nil, err
		}
		return api.JSON(revocation)
	})
	server, err := ipc.Listen(root, service.Generation(), os.Getpid(), service)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(context.Background()) }()
	t.Cleanup(func() { _ = server.Close() })
	liveRevoke, err := commandLiveRevoke(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := liveRevoke(principal.ID, 1); err != nil {
		t.Fatal(err)
	}
	revoked, found := engine.Principal(principal.ID)
	if !found || revoked.State != auth.PrincipalRevoked {
		t.Fatalf("running principal was not revoked: %#v, found=%t", revoked, found)
	}
	if _, err := engine.StartConnection(context.Background(), keyID); err == nil {
		t.Fatal("revoked principal obtained a new live proof generation")
	}
}
