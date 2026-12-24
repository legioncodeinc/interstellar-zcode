package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type fixture struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func TestAtomicJSONPermissionsAndStrictDecode(t *testing.T) {
	state, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON("projects/ws/events/value.json", fixture{Name: "one", Count: 1}); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"projects", "projects/ws", "projects/ws/events"} {
		info, statErr := os.Stat(filepath.Join(state.Root(), directory))
		if statErr != nil {
			t.Fatal(statErr)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode = %o", directory, info.Mode().Perm())
		}
	}
	path := filepath.Join(state.Root(), "projects/ws/events/value.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %o", info.Mode().Perm())
	}
	var loaded fixture
	if err := state.ReadJSON("projects/ws/events/value.json", &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Name != "one" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if err := os.WriteFile(path, []byte(`{"name":"bad","count":2,"extra":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.ReadJSON("projects/ws/events/value.json", &loaded); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("unknown field error = %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"name":"bad","count":2} {}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.ReadJSON("projects/ws/events/value.json", &loaded); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("trailing JSON error = %v", err)
	}
}

func TestSymlinkFromRootToLeafPreservesTarget(t *testing.T) {
	root := t.TempDir()
	state, err := Open(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(root, "external.json")
	original := []byte(`{"name":"original","count":7}`)
	if err := os.WriteFile(external, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state.Root(), "projects/ws"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(state.Root(), "projects/ws/binding.json")); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON("projects/ws/binding.json", fixture{Name: "replacement", Count: 8}); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("symlink write error = %v", err)
	}
	after, err := os.ReadFile(external)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatalf("external file changed: %s", after)
	}
	if err := os.Remove(filepath.Join(state.Root(), "projects/ws/binding.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(state.Root(), "projects/ws/events")); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON("projects/ws/events/value.json", fixture{}); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("symlink parent error = %v", err)
	}
	rootInfo, err := os.Lstat(state.Root())
	if err != nil || rootInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("root changed: %v", err)
	}
}

func TestConcurrentAtomicWritesUseUniqueTemps(t *testing.T) {
	state, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	const workers = 24
	var wait sync.WaitGroup
	errorsChannel := make(chan error, workers)
	for index := 0; index < workers; index++ {
		wait.Add(1)
		go func(value int) {
			defer wait.Done()
			errorsChannel <- state.WriteJSON("shared/value.json", fixture{Name: "candidate", Count: value})
		}(index)
	}
	wait.Wait()
	close(errorsChannel)
	for writeErr := range errorsChannel {
		if writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	var loaded fixture
	if err := state.ReadJSON("shared/value.json", &loaded); err != nil {
		t.Fatal(err)
	}
	entries, err := state.List("shared")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "value.json" {
		t.Fatalf("leftover entries = %+v", entries)
	}
}

func TestJSONLRotateAndHardTotalBound(t *testing.T) {
	state, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := json.Marshal(map[string]int{"sequence": 1})
	second, _ := json.Marshal(map[string]int{"sequence": 2})
	options := RotateOptions{MaxFileBytes: int64(len(first)) + 1, MaxTotalBytes: int64(len(first)+len(second)) + 2}
	if err := state.AppendJSONL("events/2026-12-14.jsonl", first, options); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendJSONL("events/2026-12-14.jsonl", second, options); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendJSONL("events/2026-12-14.jsonl", first, options); !errors.Is(err, ErrStoreFull) {
		t.Fatalf("total bound error = %v", err)
	}
	entries, err := state.List("events")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("rotation entries = %+v", entries)
	}
	for _, entry := range entries {
		info, statErr := os.Stat(filepath.Join(state.Root(), "events", entry.Name))
		if statErr != nil {
			t.Fatal(statErr)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("event mode = %o", info.Mode().Perm())
		}
	}
	var lines []string
	for _, entry := range entries {
		if err := state.ReadJSONL("events/"+entry.Name, func(data []byte) error {
			if strings.Contains(string(data), "\n") {
				t.Fatal("embedded line")
			}
			lines = append(lines, string(data))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %d", len(lines))
	}
}

func TestOpenRejectsSymlinkRoot(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(link); !errors.Is(err, ErrStorageRejected) {
		t.Fatalf("open symlink root error = %v", err)
	}
}
