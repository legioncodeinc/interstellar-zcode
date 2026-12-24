package main

import (
	"crypto/ed25519"
	"os"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/mcp"
)

func configuredDispatcher(client *ipc.Client) (mcp.Dispatcher, error) {
	workspaceKey := os.Getenv("INTERSTELLAR_WORKSPACE_KEY")
	identityPath := os.Getenv("INTERSTELLAR_PRINCIPAL_KEY_FILE")
	identityRoot := os.Getenv("INTERSTELLAR_IDENTITIES_ROOT")
	if identityPath == "" && identityRoot == "" {
		return client, nil
	}
	if identityPath == "" && os.Getenv("ZCODE_SESSION_ID") == "" {
		// Service-only metadata remains available while no session can be selected.
		// Privileged calls still require a completed signed principal proof.
		return client, nil
	}
	var identity clientauth.IdentityFile
	var privateKey ed25519.PrivateKey
	var err error
	if identityPath != "" {
		identity, privateKey, err = clientauth.LoadIdentity(identityPath)
	} else {
		identity, privateKey, err = clientauth.LoadIdentityForSession(identityRoot, workspaceKey, os.Getenv("ZCODE_SESSION_ID"))
	}
	if err != nil {
		return nil, err
	}
	if workspaceKey != identity.WorkspaceKey {
		return nil, api.Reject("workspaceScopeRejected")
	}
	return clientauth.NewSigner(client, identity.Identity, privateKey), nil
}
