package repository

import (
	"context"
	"errors"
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
// the other workflow may be another customer's, and the session cannot open
// it. An activation made under WithoutEndpointOverlap is refused when any of
// its endpoints would be chosen over another workflow's for some request: a
// literal route over that workflow's parameter route would take the requests
// meant for it. A parameter route under another workflow's literal routes
// takes nothing from it, because the literal still wins, so it is allowed.
//
// The rule is first come, first served, so a session could claim a whole path
// length with a route of nothing but parameters (/:a/:b) and leave every other
// session nothing more specific to activate. Such a route is refused to a
// session outright: it has to start with a fixed segment of its own.
//
// An endpoint the workflow already served is kept, so a session publishing a
// workflow the tenant activated beside its own overlapping routes keeps what
// the tenant set up.

// ErrEndpointUnanchored refuses an embed session an endpoint whose path is all
// parameters.
var ErrEndpointUnanchored = errors.New("an endpoint whose path is all parameters needs the tenant's own key")

// EndpointUnanchoredError names the endpoint ErrEndpointUnanchored refused.
type EndpointUnanchoredError struct {
	Method  string
	Pattern string
}

func (e *EndpointUnanchoredError) Error() string {
	return fmt.Sprintf("endpoint %s %s: %v", e.Method, e.Pattern, ErrEndpointUnanchored)
}

// Unwrap is what makes errors.Is(err, ErrEndpointUnanchored) work.
func (e *EndpointUnanchoredError) Unwrap() error { return ErrEndpointUnanchored }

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
	if err := tx.Where("tenant_id = ? AND workflow_id <> ? AND api_key <> '' AND staging = ?", tenantID, workflowID, false).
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

// check refuses an endpoint the router would choose, for some request, over
// one another workflow serves on the same method, and an endpoint whose path
// is all parameters. The refusal names no workflow: the caller may not open
// it, so it should not learn its id either. Two endpoints of the same shape
// are left to the named conflict that follows, which the HTTP boundary does
// not name to a confined caller.
func (guard *endpointOverlapGuard) check(method string, route *EndpointRoute) error {
	if guard == nil || guard.kept[[2]string{method, route.Key}] {
		return nil
	}
	mine, err := apiroute.ParseDisplay(route.Version, route.Pattern)
	if err != nil {
		return fmt.Errorf("read endpoint pattern %q: %w", route.Pattern, err)
	}
	if mine.Unanchored() {
		return &EndpointUnanchoredError{Method: method, Pattern: route.Pattern}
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
		if apiroute.Overlaps(mine, theirs) && apiroute.MoreSpecific(mine, theirs) {
			return &EndpointConflictError{Method: method, Pattern: route.Pattern, Overlap: true}
		}
	}
	return nil
}
