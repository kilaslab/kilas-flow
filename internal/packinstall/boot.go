package packinstall

import (
	"context"
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
)

// scopeError is a packs.visible_to entry the registry refuses. It is told apart
// from a pack that does not load because the fix is in the configuration.
type scopeError struct{ err error }

func (e *scopeError) Error() string { return "apply packs.visible_to: " + e.err.Error() }
func (e *scopeError) Unwrap() error { return e.err }

// boot loads the nodes a server with exactly these packs would serve, with the
// server's own loader into registries nothing else uses, and answers the
// credential types that server would know.
//
// What it cannot see is what needs the running deployment: the JavaScript
// sidecar's packages, which run() registers after the packs.
func boot(ctx context.Context, packs []nodepack.PackDir, visibleTo map[string][]string) (*credentials.Registry, error) {
	// A copy: the process-wide registry is the real one, and a type registered
	// by the first question would make the second one a duplicate.
	types := credentials.NewRegistry()
	for _, credentialType := range credentials.Default().List() {
		if err := types.Register(credentialType); err != nil {
			return nil, fmt.Errorf("copy the credential types: %w", err)
		}
	}
	registry := node.NewRegistry()
	if err := shippedcatalogue.RegisterWithPacks(ctx, registry, types, packs); err != nil {
		return nil, err
	}
	if err := registry.ApplyVisibility(visibleTo); err != nil {
		return nil, &scopeError{err: err}
	}

	return types, nil
}

// isScopeError reports whether err is about packs.visible_to alone.
func isScopeError(err error) bool {
	var scope *scopeError

	return errors.As(err, &scope)
}
