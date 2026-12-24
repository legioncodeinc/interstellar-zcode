package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestProductionHostFactoryRequiresPackageApproval(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "zcode")
	_, err := hostFactory(executable)(context.Background(), workspace.Binding{WorkspaceKey: "ws1_0123456789abcdef0123", Workspace: workspace.Workspace{WorkspacePath: filepath.Dir(executable), WorkspaceKey: "host"}, ConnectionGeneration: 1})
	var nativeErr *nativeprotocol.Error
	if !errors.As(err, &nativeErr) || nativeErr.Code != nativeprotocol.CodeInvalidInput {
		t.Fatalf("missing package approval error = %v", err)
	}
}
