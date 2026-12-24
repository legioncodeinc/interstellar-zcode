package main

import (
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
)

func TestMissingSessionSelectorAllowsServiceOnlyDispatcher(t *testing.T) {
	t.Setenv("INTERSTELLAR_WORKSPACE_KEY", "ws1_0123456789abcdef0123")
	t.Setenv("INTERSTELLAR_PRINCIPAL_KEY_FILE", "")
	t.Setenv("INTERSTELLAR_IDENTITIES_ROOT", t.TempDir())
	t.Setenv("ZCODE_SESSION_ID", "")
	client := &ipc.Client{Root: t.TempDir(), Generation: 1}
	dispatcher, err := configuredDispatcher(client)
	if err != nil {
		t.Fatalf("missing selector aborted service startup: %v", err)
	}
	if dispatcher != client {
		t.Fatal("missing selector incorrectly installed privileged signing")
	}
}
