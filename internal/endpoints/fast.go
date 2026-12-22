package endpoints

import (
	"context"
	"time"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// fastRouteTime is how old the routes a fast endpoint is found by may be
	// before they are read again: activating, changing or deactivating one
	// takes effect within twice that.
	fastRouteTime = time.Second
	// fastRouteHandles bounds the handles remembered; past it all start over.
	fastRouteHandles = 1000
)

// fastRoutes remembers the endpoints of the handles that have a fast one, so
// that finding it costs no query. Any other endpoint is looked up for every
// request, as before: which one answers is decided by the table either way, and
// a table that finds a durable endpoint is only passed over.
type fastRoutes struct{ *freshcache.Cache[[]route] }

func newFastRoutes() fastRoutes {
	return fastRoutes{freshcache.New[[]route](fastRouteTime, fastRouteHandles)}
}

// matchFast finds the fast endpoint that answers, from memory.
func (router *Router) matchFast(ctx context.Context, handle, method, path string) (Match, bool) {
	routes, found := router.fast.Peek(ctx, handle, func(ctx context.Context) ([]route, error) {
		tenantID, err := router.store.TenantForEndpointHandle(ctx, handle)
		if err != nil {
			return nil, err
		}
		return router.routesOf(ctx, tenantID)
	})
	if !found {
		return Match{}, false
	}
	parts, ok := apiroute.SplitPath(path)
	if !ok {
		return Match{}, false
	}
	match, err := choose(routes, method, parts)
	if err != nil || !workflow.EndpointRunsFast(match.Binding.Parameters) {
		return Match{}, false
	}
	return match, true
}
