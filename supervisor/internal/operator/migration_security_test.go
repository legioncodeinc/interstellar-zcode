package operator

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestPrivateBodyArchivesRequireApprovedExternalRoots(t *testing.T) {
	for _, test := range []struct {
		name       string
		rootMarker string
	}{
		{name: "missing explicit approval"},
		{name: "repository or worktree", rootMarker: ".git"},
		{name: "plugin root", rootMarker: "plugins"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "boundary")
			if test.rootMarker == "plugins" {
				root = filepath.Join(root, "plugins")
			}
			source := filepath.Join(root, "legacy")
			if err := os.MkdirAll(source, 0o700); err != nil {
				t.Fatal(err)
			}
			privateBody := []byte("private message body")
			if err := os.WriteFile(filepath.Join(source, "private.json"), privateBody, 0o600); err != nil {
				t.Fatal(err)
			}
			if test.rootMarker == ".git" {
				if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var roots []string
			if test.rootMarker != "" {
				roots = []string{root}
			}
			destination := filepath.Join(root, "exported-private-body")
			_, err := RunMigration(MigrationOptions{Mode: "archive", Source: source, Destination: destination, ApprovedRoots: roots, Apply: true})
			if api.ErrorCode(err) != "destinationNotApproved" {
				t.Fatalf("archive destination error = %v", err)
			}
			if _, statErr := os.Stat(destination); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("rejected destination exists: %v", statErr)
			}
			if _, statErr := os.Stat(filepath.Join(destination, "files", "private.json")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("private body escaped: %v", statErr)
			}
		})
	}
}

func TestMailboxExportRejectsUnapprovedPrivateBodyDestinationBeforeCreation(t *testing.T) {
	root := t.TempDir()
	stateRoot := filepath.Join(root, "boundary")
	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspaceKey := "ws1_0123456789abcdef0123"
	message := workspace.Message{SchemaVersion: 1, MessageID: "msg_private", WorkspaceKey: workspaceKey, TargetSessionID: "sess_coop", State: workspace.DeadLetter, Text: "private mailbox body"}
	if err := state.WriteJSON("projects/"+workspaceKey+"/mailboxes/sess_coop/msg_private.json", message); err != nil {
		t.Fatal(err)
	}
	_, _, err = Export(ExportOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, States: []workspace.MessageState{workspace.DeadLetter}, Destination: filepath.Join(root, "export"), MaxBytes: 1 << 20, Apply: true})
	if api.ErrorCode(err) != "destinationNotApproved" {
		t.Fatalf("export error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "export")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("unapproved export destination exists: %v", statErr)
	}
}

func TestEmptyMigrationDestinationsRequireApprovedRoots(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "legacy")
	approved := filepath.Join(root, "approved")
	for _, path := range []string{source, approved} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(approved, "archive")
	stateRoot := filepath.Join(root, "state")
	if _, err := RunMigration(MigrationOptions{Mode: "archive", Source: source, Destination: archive, ApprovedRoots: []string{approved}, Apply: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := RunMigration(MigrationOptions{Mode: "shadow", Source: source, Archive: archive, StateRoot: stateRoot, ApprovedRoots: []string{approved}, Apply: true}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"archive", "cutover", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			destination := filepath.Join(root, "unapproved-"+mode)
			_, err := RunMigration(MigrationOptions{Mode: mode, Source: source, Archive: archive, Destination: destination, StateRoot: stateRoot, ApprovedRoots: []string{approved}, Apply: true})
			if api.ErrorCode(err) != "destinationNotApproved" {
				t.Fatalf("%s destination error = %v", mode, err)
			}
			if _, statErr := os.Stat(destination); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("rejected %s destination exists: %v", mode, statErr)
			}
		})
	}
}

func TestEmptyMailboxExportRequiresApprovedDestination(t *testing.T) {
	root := t.TempDir()
	stateRoot := filepath.Join(root, "state")
	if _, err := store.Open(stateRoot); err != nil {
		t.Fatal(err)
	}
	approved := filepath.Join(root, "approved")
	if err := os.Mkdir(approved, 0o700); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "export")
	_, _, err := Export(ExportOptions{StateRoot: stateRoot, WorkspaceKey: "ws1_0123456789abcdef0123", States: []workspace.MessageState{workspace.Delivered}, Destination: destination, ApprovedRoots: []string{approved}, MaxBytes: 1 << 20, Apply: true})
	if api.ErrorCode(err) != "destinationNotApproved" {
		t.Fatalf("empty export destination error = %v", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unapproved empty export destination exists: %v", err)
	}
}
