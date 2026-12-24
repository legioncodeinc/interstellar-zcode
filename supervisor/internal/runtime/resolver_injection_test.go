package runtime

import (
	"context"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type resolverRecordingHost struct {
	*fakeHost
	resolver nativeprotocol.ModelResolver
}

func (host *resolverRecordingHost) SetModelResolver(resolver nativeprotocol.ModelResolver) {
	host.resolver = resolver
}

func TestHostForInjectsCurrentWorkspaceModelResolver(t *testing.T) {
	fixture := newRuntimeFixture(t)
	backend := fixture.backends["a"]
	wrapped := &resolverRecordingHost{fakeHost: fixture.hosts["a"]}
	backend.host = nil // Require a fresh native connection for the injection check.
	backend.hostFactory = func(context.Context, workspace.Binding) (Host, error) { return wrapped, nil }
	actor, err := backend.workspace()
	if err != nil {
		t.Fatal(err)
	}
	host, err := backend.hostFor(fixture.ctx, actor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if host != Host(wrapped) {
		t.Fatal("host factory result was not returned")
	}
	if wrapped.resolver != backend.resolver {
		t.Fatalf("resolver mismatch: attached=%t backend=%t", wrapped.resolver != nil, backend.resolver != nil)
	}
	if backend.model != fixture.model {
		t.Fatal("resolver selection was substituted during injection")
	}
}
