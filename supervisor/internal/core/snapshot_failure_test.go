package core

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

type failedSnapshotBackend struct{ testBackend }

func (b *failedSnapshotBackend) Snapshot(context.Context) (json.RawMessage, error) {
	return nil, errors.New("private backend failure")
}

func TestOperatorStatusDegradesOnAnyWorkspaceSnapshotFailure(t *testing.T) {
	service := NewService(nil)
	if err := service.Register("ws1_aaaaaaaaaaaaaaaaaaaa", &testBackend{}); err != nil {
		t.Fatal(err)
	}
	if err := service.Register("ws1_bbbbbbbbbbbbbbbbbbbb", &failedSnapshotBackend{}); err != nil {
		t.Fatal(err)
	}
	encoded, err := service.Handle(context.Background(), api.Request{Method: "operator_status"})
	if err != nil {
		t.Fatal(err)
	}
	var status struct {
		State      string `json:"state"`
		Workspaces map[string]struct {
			State         string `json:"state"`
			LastErrorCode string `json:"lastErrorCode"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(encoded, &status); err != nil {
		t.Fatal(err)
	}
	if status.State != "degraded" || status.Workspaces["ws1_bbbbbbbbbbbbbbbbbbbb"].State != "degraded" || status.Workspaces["ws1_bbbbbbbbbbbbbbbbbbbb"].LastErrorCode != "workspaceSnapshotFailed" {
		t.Fatalf("failure was hidden: %s", encoded)
	}
}

type degradedSnapshotBackend struct{ testBackend }

func (b *degradedSnapshotBackend) Snapshot(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"state":"degraded","lastErrorCode":"nativeUnavailable"}`), nil
}

func TestOperatorStatusDegradesWhenValidWorkspaceSnapshotIsDegraded(t *testing.T) {
	service := NewService(nil)
	if err := service.Register("ws1_degradedworkspace0001", &degradedSnapshotBackend{}); err != nil {
		t.Fatal(err)
	}
	encoded, err := service.Handle(context.Background(), api.Request{Method: "operator_status"})
	if err != nil {
		t.Fatal(err)
	}
	var status struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(encoded, &status); err != nil {
		t.Fatal(err)
	}
	if status.State != "degraded" {
		t.Fatalf("top-level service masked degraded workspace: %s", encoded)
	}
}
