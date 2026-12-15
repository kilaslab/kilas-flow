package repository

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
)

// Two workflows of one tenant may serve API endpoints that match some of the
// same requests — GET /users/me beside GET /users/:id — and the router sends
// each request to the more specific one. Between workflows the tenant itself
// activates, that is a design choice, so it is allowed by default.
//
// It is not one an embed session may make. Its holder is the host's customer,
// the other workflow may be another customer's, and the session cannot open it:
// a literal route over that workflow's parameter route would take the requests
// meant for it, and a parameter route under its literal routes would answer
// the paths it left unserved. An activation made under WithoutEndpointOverlap
// is refused when any of its endpoints overlaps, on the same method, one that
// another workflow serves, unless the workflow already served that endpoint:
// publishing a new revision of a workflow the tenant activated beside its own
// overlapping routes keeps what the tenant set up.

type endpointOverlapKey struct{}

// WithoutEndpointOverlap holds the activations made under ctx to endpoints no
// other workflow of the tenant answers any of the same requests on.
func WithoutEndpointOverlap(ctx context.Context) context.Context {
	return context.WithValue(ctx, endpointOverlapKey{}, true)
}

func endpointOverlapRefused(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	refused, _ := ctx.Value(endpointOverlapKey{}).(bool)
	return refused
}

// endpointOverlapGuard holds the tenant's other endpoints, read once per
// binding sync however many endpoint triggers the workflow has.
type endpointOverlapGuard struct {
	others []webhookBindingModel
	// kept is the method and key of every endpoint the workflow served before
	// this sync, which it may go on serving.
	kept map[[2]string]bool
}

// newEndpointOverlapGuard returns nil when the activation may overlap, which
// is every caller that did not ask for WithoutEndpointOverlap. It must be built
// before the workflow's own bindings are cleared, so it can read which
// endpoints the workflow already serves.
func newEndpointOverlapGuard(tx *gorm.DB, tenantID, workflowID string) (*endpointOverlapGuard, error) {
	if !endpointOverlapRefused(tx.Statement.Context) {
		return nil, nil
	}
	var others []webhookBindingModel
	if err := tx.Where("tenant_id = ? AND workflow_id <> ? AND api_key <> ''", tenantID, workflowID).
		Find(&others).Error; err != nil {
		return nil, fmt.Errorf("read the tenant's endpoints: %w", err)
	}
	var serving []webhookBindingModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND api_key <> ''", tenantID, workflowID).
		Find(&serving).Error; err != nil {
		return nil, fmt.Errorf("read the workflow's endpoints: %w", err)
	}
	kept := make(map[[2]string]bool, len(serving))
	for _, binding := range serving {
		kept[[2]string{binding.Method, binding.APIKey}] = true
	}
	return &endpointOverlapGuard{others: others, kept: kept}, nil
}

// check refuses an endpoint that overlaps, on the same method, one another
// workflow serves. The refusal names no workflow: the caller may not open it,
// so it should not learn its id either.
func (guard *endpointOverlapGuard) check(method string, route *EndpointRoute) error {
	if guard == nil || guard.kept[[2]string{method, route.Key}] {
		return nil
	}
	mine, err := apiroute.ParseDisplay(route.Version, route.Pattern)
	if err != nil {
		return fmt.Errorf("read endpoint pattern %q: %w", route.Pattern, err)
	}
	for _, other := range guard.others {
		if other.Method != method {
			continue
		}
		theirs, err := apiroute.ParseDisplay(other.APIVersion, other.APIPattern)
		if err != nil {
			// A stored row that no longer parses routes nothing (the router
			// skips it too), so there is nothing of it to take over.
			continue
		}
		if apiroute.Overlaps(mine, theirs) {
			return &EndpointConflictError{Method: method, Pattern: route.Pattern, Overlap: true}
		}
	}
	return nil
}
