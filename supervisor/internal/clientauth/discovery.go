package clientauth

import (
	"os"
	"path/filepath"

	"crypto/ed25519"
	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

// LoadIdentityForSession selects a namespace candidate only. The signed proof
// still has to establish this exact workspace, session, role, and generation.
func LoadIdentityForSession(root, workspaceKey, sessionID string) (IdentityFile, ed25519.PrivateKey, error) {
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) > 128 {
		return IdentityFile{}, nil, api.Reject("principalProofRequired")
	}
	var selected IdentityFile
	var selectedKey ed25519.PrivateKey
	found := false
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		identity, key, err := LoadIdentity(filepath.Join(root, entry.Name(), "identity.json"))
		if err != nil {
			return IdentityFile{}, nil, err
		}
		if workspaceKey != "" && identity.WorkspaceKey != workspaceKey || identity.SessionID != sessionID {
			continue
		}
		if found {
			return IdentityFile{}, nil, api.Reject("principalProofRejected")
		}
		selected, selectedKey, found = identity, key, true
	}
	if !found {
		return IdentityFile{}, nil, api.Reject("principalProofRequired")
	}
	return selected, selectedKey, nil
}
