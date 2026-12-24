package runtime

import (
	"context"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
)

// HostInventory returns the current host model inventory on every resolution.
type HostInventory interface {
	AvailableModels(context.Context) ([]nativeprotocol.ModelSelection, error)
}

// ModelResolver pins resolution to the originally configured model.
type ModelResolver struct {
	original  nativeprotocol.ModelSelection
	inventory HostInventory
}

func NewModelResolver(original nativeprotocol.ModelSelection, inventory HostInventory) *ModelResolver {
	return &ModelResolver{original: original, inventory: inventory}
}

func (resolver *ModelResolver) ResolveModel(ctx context.Context, selection nativeprotocol.ModelSelection) error {
	if resolver == nil || resolver.inventory == nil {
		return api.RejectDetail(nativeprotocol.CodeModelUnavailable, "inventory or original selection missing")
	}
	if selection != resolver.original {
		return api.RejectDetail(nativeprotocol.CodeModelUnavailable, "selection differs from original")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	available, err := resolver.inventory.AvailableModels(ctx)
	if err != nil {
		return api.RejectDetail(nativeprotocol.CodeModelUnavailable, "inventory read failed")
	}
	for _, candidate := range available {
		if candidate == resolver.original {
			return nil
		}
	}
	return api.RejectDetail(nativeprotocol.CodeModelUnavailable, "selection missing from current inventory")
}

var _ nativeprotocol.ModelResolver = (*ModelResolver)(nil)
