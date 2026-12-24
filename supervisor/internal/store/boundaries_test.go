package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestJSONRejectsOversizeFileBeforeDecode(t *testing.T) {
	state, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	relative := "bounded/state.json"
	if err := state.WriteJSON(relative, fixture{Name: "valid", Count: 1}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state.Root(), relative)
	if err := os.Truncate(path, maxJSONBytes+1); err != nil {
		t.Fatal(err)
	}
	var destination fixture
	if err := state.ReadJSON(relative, &destination); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("oversize JSON error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != maxJSONBytes+1 {
		t.Fatalf("oversize file changed to %d", info.Size())
	}
}

func TestAppendDoesNotIgnoreDirectorySymlinkFailure(t *testing.T) {
	state, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON("events/intact.json", fixture{Name: "intact"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(state.Root(), "events/intact.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(state.Root(), "events"), filepath.Join(state.Root(), "events/link.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendJSONL("events/2026-12-14.jsonl", []byte(`{"sequence":1}`), RotateOptions{MaxFileBytes: 1024, MaxTotalBytes: 1024}); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("append symlink error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(state.Root(), "events/2026-12-14.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("append wrote after directory failure: %v", err)
	}
}
