package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// WebhookBinding is one routable inbound endpoint.
//
// Bindings exist only for active workflows, so routing never has to ask
// whether a workflow is active — an unroutable workflow simply has no row.
type WebhookBinding struct {
	TenantID          string
	WorkflowID        string
	WorkflowVersionID string
	NodeID            string
	NodeType          string
	Method            string
	// Route is the opaque segment the public URL carries.
	Route string
	// Path is the author's label — what the n8n template called this endpoint.
	Path string
	// Parameters is the trigger node's configuration, carried so the HTTP
	// boundary can authenticate and choose a response mode without recompiling
	// the document on every request.
	Parameters map[string]any
	// Captured is what the trigger's registration kept from its service's
	// answer, opened. Only Resolve fills it: a delivery is where a captured
	// value is read, as the secret its signature is checked with.
	Captured map[string]string
	// Endpoint is set when the binding is an API endpoint, served under its
	// tenant's handle rather than at /webhook/<route>.
	Endpoint *EndpointRoute
	// ListenID is set when the workflow is not active and its trigger waits for
	// one request all the same: see WebhookListen. The request is kept under it,
	// and no run starts.
	ListenID uint
	// Staging is set on an endpoint of a workflow's staging side.
	Staging bool
}

// EndpointRoute is where an API endpoint answers within its tenant's API.
type EndpointRoute struct {
	// Version is the version segment, empty for none.
	Version string
	// Pattern is the canonical path pattern, version included: /v1/users/:id.
	Pattern string
	// Key is Pattern with parameter names erased: /v1/users/:. It is unique
	// per tenant and method.
	Key string
}

// WebhookTrigger describes one webhook node found in a document. The workflow
// package stays free of node-type knowledge, so the caller supplies these.
type WebhookTrigger struct {
	NodeID     string
	NodeType   string
	Method     string
	Path       string
	Parameters map[string]any
	// Endpoint is set for an API endpoint trigger.
	Endpoint *EndpointRoute
}

// WebhookExtractor pulls the routable triggers out of a document. Injecting it
// keeps the repository free of node-type knowledge while still letting binding
// sync happen inside the activation transaction.
type WebhookExtractor func(workflow.Document) []WebhookTrigger

// WebhookRepository resolves inbound requests to their binding.
type WebhookRepository interface {
	Resolve(ctx context.Context, method, route string) (WebhookBinding, error)
	// ResolveRoute returns every binding answering on one route, across
	// methods, which is what a request that names a route but not the method
	// it will use — a CORS preflight — needs to be answered.
	ResolveRoute(ctx context.Context, route string) ([]WebhookBinding, error)
	// ClaimDelivery dedupes a retried delivery. It returns the execution that
	// owns the identifier and whether this caller won the claim. The tenant is
	// the one that owns the route, and every row it writes and reads is
	// scoped by it.
	ClaimDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error)
	// RecordDeliveryExecution attaches the queued execution to that claim.
	RecordDeliveryExecution(ctx context.Context, tenantID, route, deliveryID, executionID string) error
	// ReleaseDelivery drops a claim whose execution could not be queued, so
	// the sender's retry runs instead of being answered as a duplicate of
	// nothing.
	ReleaseDelivery(ctx context.Context, tenantID, route, deliveryID string) error
}

var _ WebhookRepository = (*GORMWorkflowStore)(nil)

// Resolve finds the active binding for one inbound request, by method and route.
//
// It is the deliberate unscoped binding lookup: it takes no tenant, and the
// binding it returns carries the tenant that every downstream operation is then
// scoped by. That is a decision rather than an omission, and it holds because:
//
//  1. An inbound webhook has no session and its URL carries no tenant, and the
//     public URL format must not change, so the lookup cannot take one.
//  2. The route in a binding comes only from mintWebhookRoute, which draws it
//     from webhook_routes. (The webhook_route_backfill migration gave rows an
//     older build left with none a route from the same table.)
//  3. webhook_routes is unique on the route and on (tenant, workflow, node), so
//     one route names exactly one node of one tenant.
//  4. uidx_webhook_bindings_route is unique on (method, route), so one request
//     leaves at most one row.
//  5. The path label is not an identity. Migration 000011 made it non-unique
//     and two tenants routinely hold the same one, so it is never a lookup key:
//     a row with no route is unroutable, not routable by its label.
//
// What the schema does not enforce is that a binding's route belongs to its own
// node. Bindings have no foreign key to webhook_routes, and they cannot be
// unique on the route alone because one node binds several methods on one
// route. That is why ResolveRoute, which can return several rows, checks that
// they agree on one owner.
func (store *GORMWorkflowStore) Resolve(ctx context.Context, method, route string) (WebhookBinding, error) {
	// An empty route names nothing. It is also what the column holds on a row
	// that has no route, so without this a lookup for nothing would answer with
	// one.
	if route == "" || !storableRoute(route) {
		return WebhookBinding{}, mapNotFound(gorm.ErrRecordNotFound, "webhook binding")
	}
	var model webhookBindingModel
	if err := store.db.WithContext(ctx).
		Where("method = ? AND route = ?", method, route).
		First(&model).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return WebhookBinding{}, fmt.Errorf("resolve webhook: %w: %w", ErrUnavailable, err)
		}
		return WebhookBinding{}, mapNotFound(err, "webhook binding")
	}
	binding, err := bindingFromModel(model)
	if err != nil {
		return WebhookBinding{}, err
	}
	// State that is there and cannot be opened fails the lookup rather than
	// leaving the values out. A trigger verified by a captured secret would
	// read no secret, and a trigger with no secret accepts every delivery.
	captured, err := store.lifecycleState(ctx, model.TenantID, model.Route)
	if err != nil {
		return WebhookBinding{}, err
	}
	binding.Captured = captured
	return binding, nil
}

// ResolveRoute returns every binding for one route, across methods.
//
// A route is the routing identity, so a caller that names one — a CORS
// preflight does, before it knows which method the request will use — needs
// the bindings on it rather than the single row Resolve picks by method. One
// node bound on several methods shares one route, so a route can carry more
// than one method's binding; a caller that already knows the method calls
// Resolve, which is the narrower lookup.
//
// Like Resolve it is unscoped by tenant, for the reasons given there, and it
// matches the route alone: a row with no route is not found, and a path label
// never is. It is also the one lookup that can return several rows, so it
// checks what the schema cannot — that they belong to a single tenant,
// workflow and node — and refuses a route that does not as not found. Callers
// already answer every error the same way, so the refusal costs nothing and
// keeps a preflight from advertising the methods of two different owners.
//
// The order is by method so a caller can build a stable answer — an Allow
// header — from the slice without sorting it again.
func (store *GORMWorkflowStore) ResolveRoute(ctx context.Context, route string) ([]WebhookBinding, error) {
	// Defence in depth. Nothing is bound on an empty route, and a lookup for
	// nothing must never answer with something.
	if route == "" || !storableRoute(route) {
		return nil, mapNotFound(gorm.ErrRecordNotFound, "webhook binding")
	}
	var models []webhookBindingModel
	if err := store.db.WithContext(ctx).
		Where("route = ?", route).
		Order("method ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("resolve webhook route: %w: %w", ErrUnavailable, err)
	}
	if len(models) == 0 {
		return nil, mapNotFound(gorm.ErrRecordNotFound, "webhook binding")
	}
	for _, model := range models[1:] {
		if model.TenantID != models[0].TenantID || model.WorkflowID != models[0].WorkflowID || model.NodeID != models[0].NodeID {
			return nil, fmt.Errorf("webhook route is bound to more than one node and is not routable: %w", ErrNotFound)
		}
	}
	bindings := make([]WebhookBinding, 0, len(models))
	for _, model := range models {
		binding, err := bindingFromModel(model)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// bindingFromModel materialises one stored row.
//
// Every reader goes through here so they cannot disagree about what a row
// means. The parameters in particular: a listing that dropped them would
// silently disable every trigger that auto-registers itself on activation,
// WAHA included, because the lifecycle decides from the listed routes.
func bindingFromModel(model webhookBindingModel) (WebhookBinding, error) {
	parameters := map[string]any{}
	if len(model.Parameters) > 0 {
		if err := json.Unmarshal(model.Parameters, &parameters); err != nil {
			return WebhookBinding{}, fmt.Errorf("decode webhook parameters: %w", err)
		}
	}
	// The route is reported as stored. A row with no route used to be given its
	// path here, which would have handed every caller a label to use as an
	// address; the row is now unroutable and the migration that backfills routes
	// leaves none of them.
	binding := WebhookBinding{
		TenantID: model.TenantID, WorkflowID: model.WorkflowID, WorkflowVersionID: model.WorkflowVersionID,
		NodeID: model.NodeID, NodeType: model.NodeType, Method: model.Method,
		Route: model.Route, Path: model.Path, Parameters: parameters, Staging: model.Staging,
	}
	if model.APIKey != "" {
		binding.Endpoint = &EndpointRoute{Version: model.APIVersion, Pattern: model.APIPattern, Key: model.APIKey}
	}
	return binding, nil
}

// ErrWebhookPathClaimed reports that an activation was refused because an
// endpoint it needs is already answering.
//
// It is a sentinel so the HTTP boundary can tell "the graph is wrong" from
// "the endpoint is taken" and answer 409 with a message instead of a generic
// 500. The caller's document is valid; somebody else simply holds the route.
var ErrWebhookPathClaimed = errors.New("webhook endpoint already claimed")

// WebhookConflictError names the endpoint that could not be claimed and the
// workflow already answering on it.
//
// It wraps ErrWebhookPathClaimed, so errors.Is finds the sentinel while
// errors.As recovers the identifiers a message and a link need.
type WebhookConflictError struct {
	// Path is the label the refused document gave the endpoint.
	Path string
	// Method and Route are the binding that was refused. The route is the
	// identity that actually collided; the path is what the author called it.
	Method string
	Route  string
	// WorkflowID is the workflow already bound to that method and route. It is
	// empty when the row disappeared before it could be named, which is honest
	// — inventing a workflow would be worse than naming none.
	WorkflowID string
}

func (e *WebhookConflictError) Error() string {
	if e.WorkflowID == "" {
		return fmt.Sprintf("webhook %s %q is already claimed by another workflow", e.Method, e.Path)
	}
	return fmt.Sprintf("webhook %s %q is already claimed by workflow %s", e.Method, e.Path, e.WorkflowID)
}

// Unwrap is what makes errors.Is(err, ErrWebhookPathClaimed) work.
func (e *WebhookConflictError) Unwrap() error { return ErrWebhookPathClaimed }

// EndpointConflictError reports that an API endpoint could not be activated
// because another workflow of the same tenant already answers the same method
// on a pattern that matches the same requests.
//
// It wraps ErrWebhookPathClaimed, so the HTTP boundary answers it with the 409
// it already gives a webhook conflict.
type EndpointConflictError struct {
	Method  string
	Pattern string
	// WorkflowID is the workflow already answering. Empty when the row
	// disappeared before it could be named, and always empty for an overlap.
	WorkflowID string
	// Overlap is set when the pattern would be chosen over one another
	// workflow serves for some request, and the activation was made under
	// WithoutEndpointOverlap.
	Overlap bool
}

func (e *EndpointConflictError) Error() string {
	if e.Overlap {
		return fmt.Sprintf("endpoint %s %s would take requests another workflow already serves", e.Method, e.Pattern)
	}
	if e.WorkflowID == "" {
		return fmt.Sprintf("endpoint %s %s is already served by another workflow", e.Method, e.Pattern)
	}
	return fmt.Sprintf("endpoint %s %s is already served by workflow %s", e.Method, e.Pattern, e.WorkflowID)
}

// Unwrap is what makes errors.Is(err, ErrWebhookPathClaimed) work.
func (e *EndpointConflictError) Unwrap() error { return ErrWebhookPathClaimed }

// endpointOwner names the workflow of one tenant already serving a method on
// an endpoint key, in production or on staging.
func endpointOwner(tx *gorm.DB, tenantID, method, key string, staging bool) (string, bool) {
	var owner webhookBindingModel
	if err := tx.Where("tenant_id = ? AND method = ? AND api_key = ? AND staging = ?", tenantID, method, key, staging).
		First(&owner).Error; err != nil {
		return "", false
	}
	workflowID, _ := workflow.ProductionID(owner.WorkflowID)
	return workflowID, true
}

// syncWebhookBindings replaces a workflow's bindings inside the caller's
// transaction.
//
// Doing this in the same transaction as activation is what keeps routing
// consistent: there is no window in which a workflow is active but unroutable,
// or routable but inactive.
func syncWebhookBindings(tx *gorm.DB, tenantID, workflowID, versionID string, triggers []WebhookTrigger) error {
	_, staging := workflow.ProductionID(workflowID)
	guard, err := newEndpointOverlapGuard(tx, tenantID, workflowID)
	if err != nil {
		return err
	}
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Delete(&webhookBindingModel{}).Error; err != nil {
		return fmt.Errorf("clear webhook bindings: %w", err)
	}
	now := time.Now().UTC()
	for _, trigger := range triggers {
		if trigger.Path == "" || trigger.Method == "" {
			continue
		}
		parameters, err := json.Marshal(trigger.Parameters)
		if err != nil {
			return fmt.Errorf("encode webhook parameters: %w", err)
		}
		route, err := mintWebhookRoute(tx, tenantID, workflowID, trigger.NodeID)
		if err != nil {
			return err
		}
		binding := webhookBindingModel{
			TenantID: tenantID, WorkflowID: workflowID, WorkflowVersionID: versionID,
			NodeID: trigger.NodeID, NodeType: trigger.NodeType,
			Method: trigger.Method, Route: route, Path: trigger.Path, Parameters: parameters, CreatedAt: now,
			Staging: staging,
		}
		if trigger.Endpoint != nil {
			if trigger.Endpoint.Key == "" || trigger.Endpoint.Pattern == "" {
				return fmt.Errorf("record webhook binding for node %q: an endpoint needs a pattern and a key", trigger.NodeID)
			}
			binding.APIVersion = trigger.Endpoint.Version
			binding.APIPattern = trigger.Endpoint.Pattern
			binding.APIKey = trigger.Endpoint.Key
			if err := guard.check(trigger.Method, trigger.Endpoint); err != nil {
				return err
			}
			// Checked before the insert rather than read off the unique
			// violation: the index on (method, route) can refuse the same
			// insert, and the two conflicts need different messages. The index
			// is still what guarantees it when two activations race.
			if owner, taken := endpointOwner(tx, tenantID, trigger.Method, trigger.Endpoint.Key, staging); taken {
				return &EndpointConflictError{Method: trigger.Method, Pattern: trigger.Endpoint.Pattern, WorkflowID: owner}
			}
		}
		if err := insertBinding(tx, &binding); err != nil {
			if trigger.Endpoint != nil && isRouteCollision(err) {
				if owner, taken := endpointOwner(tx, tenantID, trigger.Method, trigger.Endpoint.Key, staging); taken {
					return &EndpointConflictError{Method: trigger.Method, Pattern: trigger.Endpoint.Pattern, WorkflowID: owner}
				}
			}
			// The path is not unique, so the only index that can refuse this
			// row is the global one on the minted route: another workflow is
			// already answering on it. That is a genuine conflict — the
			// endpoint is taken — so it is reported as one, naming the
			// workflow that holds it.
			if isRouteCollision(err) {
				return &WebhookConflictError{
					Path: trigger.Path, Route: route, Method: trigger.Method,
					WorkflowID: bindingOwner(tx, trigger.Method, route),
				}
			}
			return fmt.Errorf("record webhook binding for node %q: %w", trigger.NodeID, err)
		}
	}
	return nil
}

// insertBinding writes one binding behind a savepoint.
//
// The savepoint is what makes the failure above reportable. PostgreSQL aborts
// the enclosing transaction after a failed statement, so a plain insert would
// leave the lookup that names the conflicting workflow unable to run and the
// caller with a conflict it could not describe; rolling back to the savepoint
// returns the transaction to a usable state. Nothing is salvaged by it — the
// caller rolls the whole activation back either way — only reported.
func insertBinding(tx *gorm.DB, binding *webhookBindingModel) error {
	return tx.Transaction(func(inner *gorm.DB) error {
		return inner.Create(binding).Error
	})
}

// bindingOwner names the workflow already bound to one method and route.
//
// It is empty when the row is gone, which is honest: the conflict is real
// whatever named it, and inventing a workflow would be worse than naming none.
func bindingOwner(tx *gorm.DB, method, route string) string {
	var owner webhookBindingModel
	if err := tx.Where("method = ? AND route = ?", method, route).First(&owner).Error; err != nil {
		return ""
	}
	return owner.WorkflowID
}

// removeWebhookBindings drops every binding a workflow owns.
func removeWebhookBindings(tx *gorm.DB, tenantID, workflowID string) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Delete(&webhookBindingModel{}).Error; err != nil {
		return fmt.Errorf("remove webhook bindings: %w", err)
	}
	return nil
}

// webhookRouteBytes is how much entropy a minted route carries. Sixteen bytes
// is far beyond guessable, and an unguessable route is a meaningful defence for
// an endpoint that is very often unauthenticated.
const webhookRouteBytes = 16

// mintWebhookRoute returns the opaque route for one trigger node, creating it
// on first activation and reusing it forever after.
//
// Reuse is the whole point. A route minted per activation would change the
// public URL every time a workflow was deactivated and reactivated, which
// breaks every sender already configured against it.
func mintWebhookRoute(tx *gorm.DB, tenantID, workflowID, nodeID string) (string, error) {
	var existing webhookRouteModel
	err := tx.Where("tenant_id = ? AND workflow_id = ? AND node_id = ?", tenantID, workflowID, nodeID).
		First(&existing).Error
	if err == nil {
		return existing.Route, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", fmt.Errorf("read webhook route: %w", err)
	}

	raw := make([]byte, webhookRouteBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mint webhook route: %w", err)
	}
	minted := webhookRouteModel{
		TenantID: tenantID, WorkflowID: workflowID, NodeID: nodeID,
		Route: hex.EncodeToString(raw), CreatedAt: time.Now().UTC(),
	}
	if err := tx.Create(&minted).Error; err != nil {
		return "", fmt.Errorf("record webhook route: %w", err)
	}
	return minted.Route, nil
}

// isRouteCollision reports whether a refused binding insert was refused by the
// unique index on the minted route.
//
// Both drivers translate a unique violation into gorm.ErrDuplicatedKey, so the
// test is on that sentinel rather than on the message text, which differs by
// dialect and by whether a table prefix rewrote the table name. The path label
// is deliberately not unique; the indexes that can refuse the insert are the
// one on the minted route and, for an API endpoint, the one on (tenant,
// method, endpoint key), which syncWebhookBindings tells apart by looking the
// endpoint up first. A failure inside mintWebhookRoute is not passed through
// here: a route that cannot be minted is a fault, not a conflict.
func isRouteCollision(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey)
}

// WebhookRoutes lists the public routes a workflow's triggers answer on, so an
// import can tell the user what to paste into the sending system.
//
// Without this the user has an activated workflow and no way to learn its
// address, which is the same failure as not importing it at all.
func (store *GORMWorkflowStore) WebhookRoutes(ctx context.Context, tenant TenantScope, workflowID string) ([]WebhookBinding, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []webhookBindingModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ?", tenant.ID, workflowID).
		Order("node_id ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list webhook routes: %w", err)
	}
	bindings := make([]WebhookBinding, 0, len(models))
	for _, model := range models {
		binding, err := bindingFromModel(model)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// WebhookRoutesOfType lists the active bindings of one trigger type, of every
// tenant. It is for the server's own start: a trigger that works from within
// the process has to be started again, and there is no tenant to ask as. Each
// binding carries the tenant that everything after is scoped by.
func (store *GORMWorkflowStore) WebhookRoutesOfType(ctx context.Context, nodeType string) ([]WebhookBinding, error) {
	var models []webhookBindingModel
	if err := store.db.WithContext(ctx).
		Where("node_type = ?", nodeType).
		Order("tenant_id ASC, workflow_id ASC, node_id ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list webhook routes of %s: %w", nodeType, err)
	}
	bindings := make([]WebhookBinding, 0, len(models))
	for _, model := range models {
		binding, err := bindingFromModel(model)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// DefaultDeliveryWindow is how long a delivery identifier is remembered.
//
// It has to outlast the sender's whole retry sequence or the last retry misses
// and runs the workflow a second time. WAHA retries fifteen times at two-second
// intervals — thirty seconds — and five minutes leaves room for a sender that
// backs off rather than retrying at a fixed rate.
const DefaultDeliveryWindow = 5 * time.Minute

// pendingDelivery marks a claim whose execution was never queued.
const pendingDelivery = "pending:"

// PendingDelivery is what a claim holds between being taken and its execution
// being queued: the ID the execution will have. QueueClaimed takes the mark
// off in the transaction that stores the execution, so a claim that still has
// it belongs to a delivery that never ran. A server that dies in between
// leaves one behind, and the sender's retry queues it under the same ID, which
// no two requests can do.
func PendingDelivery(executionID string) string { return pendingDelivery + executionID }

// deferredDelivery marks a claim whose sender was told to come back.
const deferredDelivery = "deferred:"

// DeferredDelivery is what the claim of a signed request holds when an API
// endpoint knew it for a repeat by its Idempotency-Key, and could not answer it
// yet. The same bytes sent again may still have the answer, once, and are
// otherwise a duplicate of the execution like any other.
func DeferredDelivery(executionID string) string { return deferredDelivery + executionID }

// DeliveryExecution reads a claim's owner: the execution's ID, and whether it
// is still to be queued.
func DeliveryExecution(owner string) (executionID string, pending bool) {
	if executionID, deferred := strings.CutPrefix(owner, deferredDelivery); deferred {
		return executionID, false
	}
	return strings.CutPrefix(owner, pendingDelivery)
}

// QueuedClaim names the claims an execution is queued under: a webhook
// delivery's, a published event's, a consumed message's, or the Idempotency-Key
// of an API endpoint's request, which a signed request has beside its
// delivery's. The zero value names none.
type QueuedClaim struct {
	Route, DeliveryID string
	EventID           string
	// Window is how long the claim stands from the moment its run is queued.
	Window time.Duration
	// AnswerKey is a key of GORMEndpointAnswerStore, and AnswerWindow its
	// Window.
	AnswerKey    string
	AnswerWindow time.Duration
	// Lease is set for a message that a consuming trigger received. Its run is
	// queued only while the lease holds, and its claim, if it has one, is taken
	// in that same transaction and not before it (see ConsumerLease).
	Lease ConsumerLease
	// Repeat says that the broker may have sent the message before: a claim
	// that is found then answers with ErrAlreadyQueued. Without it another
	// message has the same name, and this one is queued without a claim.
	Repeat bool
}

// ErrClaimLost reports that a delivery's claim no longer waits for the
// execution being queued: another request settled it, or it expired and was
// taken anew. Nothing was queued, and the claim has to be read again.
var ErrClaimLost = errors.New("the delivery's claim is no longer this run's to settle")

// settle points the claims at the execution that tx is storing.
func (claim QueuedClaim) settle(tx *gorm.DB, tenantID, workflowID, executionID string) error {
	if claim.Lease != (ConsumerLease{}) {
		// Taken already, by take.
		return nil
	}
	if claim.Route != "" && claim.DeliveryID != "" {
		if err := settleClaim(tx.Model(&webhookDeliveryModel{}).
			Where("tenant_id = ? AND route = ? AND delivery_id = ?", tenantID, claim.Route, claim.DeliveryID), executionID, claim.Window); err != nil {
			return err
		}
	}
	if claim.EventID != "" {
		if err := settleClaim(tx.Model(&hostEventDeliveryModel{}).
			Where("tenant_id = ? AND event_id = ? AND workflow_id = ?", tenantID, claim.EventID, workflowID), executionID, claim.Window); err != nil {
			return err
		}
	}
	if claim.AnswerKey != "" {
		return settleClaim(tx.Model(&endpointAnswerModel{}).
			Where("tenant_id = ? AND key_hash = ?", tenantID, claim.AnswerKey), executionID, claim.AnswerWindow)
	}
	return nil
}

// settleClaim takes the mark off the one claim query finds, and has it stand
// for window from now.
func settleClaim(query *gorm.DB, executionID string, window time.Duration) error {
	if window <= 0 {
		window = DefaultDeliveryWindow
	}
	settled := query.Where("execution_id = ?", PendingDelivery(executionID)).
		Updates(map[string]any{"execution_id": executionID, "expires_at": time.Now().UTC().Add(window)})
	if settled.Error != nil {
		return fmt.Errorf("point the delivery's claim at its run: %w", settled.Error)
	}
	if settled.RowsAffected == 0 {
		return ErrClaimLost
	}
	return nil
}

// ClaimDelivery records one logical delivery and reports whether this request
// is the first to arrive with that identifier.
//
// The record is written *before* the execution is queued, and by an insert that
// fails on conflict rather than a read followed by a write: two retries landing
// concurrently would both pass a read-then-write and both queue a run.
//
// A claim that loses returns the execution the winner queued, so the duplicate
// can be answered with the same outcome instead of running the workflow again.
//
// Every row it writes, clears and reads carries the tenant that owns the route,
// so the purge can delete a tenant's claims by tenant and no caller can reach
// another tenant's claim by naming route and delivery id alone. The dedupe key
// itself stays (route, delivery_id): a route is globally unique and is what a
// sender addresses, so the tenant is not part of what a retry collides on.
//
// The one consequence is a legacy path label two tenants happen to share
// (000011 made path non-unique). The loser's insert violates the unique index,
// its tenant-filtered read finds no row it owns, and ClaimDelivery returns an
// error — so the webhook handler runs the delivery rather than answering with
// the other tenant's execution. Dedupe fails open on that label and never
// crosses tenants, which is the safe half of the trade.
func (store *GORMWorkflowStore) ClaimDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error) {
	claim, claimed, err := store.ClaimDeliveryRecord(ctx, tenantID, route, deliveryID, executionID, window)
	return claim.ExecutionID, claimed, err
}

// DeliveryClaim is one delivery claim as ClaimDeliveryRecord took or found
// it: the execution it names and when it expires.
type DeliveryClaim struct {
	ExecutionID string
	ExpiresAt   time.Time
}

// ClaimDeliveryRecord is ClaimDelivery that also answers the claim's expiry,
// from the same statements: the one it wrote when it won, the one it found
// when it lost. A chat derives from it when its session's last message
// renewed the claim (see RenewDelivery). A delivery with no identifier has no
// claim and answers a zero expiry.
func (store *GORMWorkflowStore) ClaimDeliveryRecord(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (DeliveryClaim, bool, error) {
	if route == "" || deliveryID == "" {
		// Nothing to dedupe on. A delivery with no identifier is never
		// collapsed with another, because the only alternative — hashing the
		// body — would treat two genuinely identical messages as one.
		return DeliveryClaim{}, true, nil
	}
	if tenantID == "" {
		return DeliveryClaim{}, false, ErrTenantRequired
	}
	if window <= 0 {
		window = DefaultDeliveryWindow
	}
	now := time.Now().UTC()

	// An expired claim is not a duplicate. Clearing it first keeps the unique
	// index from rejecting a legitimate later delivery with the same
	// identifier.
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND route = ? AND delivery_id = ? AND expires_at < ?", tenantID, route, deliveryID, now).
		Delete(&webhookDeliveryModel{}).Error; err != nil {
		return DeliveryClaim{}, false, fmt.Errorf("clear expired delivery: %w", err)
	}

	claim := webhookDeliveryModel{
		TenantID: tenantID,
		Route:    route, DeliveryID: deliveryID, ExecutionID: executionID,
		ExpiresAt: now.Add(window), CreatedAt: now,
	}
	if err := store.db.WithContext(ctx).Create(&claim).Error; err == nil {
		return DeliveryClaim{ExecutionID: executionID, ExpiresAt: claim.ExpiresAt}, true, nil
	}

	var existing webhookDeliveryModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND route = ? AND delivery_id = ?", tenantID, route, deliveryID).
		First(&existing).Error; err != nil {
		return DeliveryClaim{}, false, fmt.Errorf("read existing delivery: %w", err)
	}
	return DeliveryClaim{ExecutionID: existing.ExecutionID, ExpiresAt: existing.ExpiresAt.UTC()}, false, nil
}

// DeliveryClaimed reports whether a delivery has a claim that has not expired. It
// takes none.
func (store *GORMWorkflowStore) DeliveryClaimed(ctx context.Context, tenantID, route, deliveryID string) (bool, error) {
	if tenantID == "" {
		return false, ErrTenantRequired
	}
	var claims int64
	if err := store.db.WithContext(ctx).Model(&webhookDeliveryModel{}).
		Where("tenant_id = ? AND route = ? AND delivery_id = ? AND expires_at >= ?", tenantID, route, deliveryID, time.Now().UTC()).
		Count(&claims).Error; err != nil {
		return false, fmt.Errorf("look for a delivery's claim: %w", err)
	}
	return claims > 0, nil
}

// RecordDeliveryExecution attaches the queued execution to a claim taken before
// that execution existed.
//
// The update is scoped by the tenant as well as by route and delivery id, so a
// caller that names another tenant's claim writes nothing and reports success:
// there is no row of its own to update, which is the same no-op an unknown
// claim already is.
func (store *GORMWorkflowStore) RecordDeliveryExecution(ctx context.Context, tenantID, route, deliveryID, executionID string) error {
	if route == "" || deliveryID == "" || executionID == "" {
		return nil
	}
	if tenantID == "" {
		return ErrTenantRequired
	}
	return store.db.WithContext(ctx).Model(&webhookDeliveryModel{}).
		Where("tenant_id = ? AND route = ? AND delivery_id = ?", tenantID, route, deliveryID).
		Update("execution_id", executionID).Error
}

// RenewDelivery points a claim at an execution and keeps it for window from
// now, scoped by tenant like RecordDeliveryExecution. A chat remembers a
// session's run under such a claim and renews it with every message, so a
// conversation is remembered as long as its last message's wait may last,
// not as long as its first one's; and since every message renews it with the
// same window, the claim's expiry less that window is when the session's last
// message arrived (unless ExtendDelivery has since stretched it over a long
// wait, which the chat accounts for).
//
// A claim it finds no row of (expired and cleared, purged, or another
// tenant's) is reported as ErrNotFound rather than as a renewal that did not
// happen: the chat logs that its session will start anew.
func (store *GORMWorkflowStore) RenewDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) error {
	if route == "" || deliveryID == "" || executionID == "" {
		return nil
	}
	if tenantID == "" {
		return ErrTenantRequired
	}
	if window <= 0 {
		window = DefaultDeliveryWindow
	}
	result := store.db.WithContext(ctx).Model(&webhookDeliveryModel{}).
		Where("tenant_id = ? AND route = ? AND delivery_id = ?", tenantID, route, deliveryID).
		Updates(map[string]any{"execution_id": executionID, "expires_at": time.Now().UTC().Add(window)})
	if result.Error != nil {
		return fmt.Errorf("renew delivery: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("renew delivery: %w", ErrNotFound)
	}
	return nil
}

// ExtendDelivery keeps a claim that still names executionID until at least
// until, scoped by tenant. It never shortens a claim and never touches one a
// later message has pointed at another run, so it reports nothing when it
// finds no such row. A chat uses it when its run pauses on a wait that outlasts
// the window its last message renewed the claim for.
func (store *GORMWorkflowStore) ExtendDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, until time.Time) error {
	if route == "" || deliveryID == "" || executionID == "" {
		return nil
	}
	if tenantID == "" {
		return ErrTenantRequired
	}
	return store.db.WithContext(ctx).Model(&webhookDeliveryModel{}).
		Where("tenant_id = ? AND route = ? AND delivery_id = ? AND execution_id = ? AND expires_at < ?",
			tenantID, route, deliveryID, executionID, until.UTC()).
		Update("expires_at", until.UTC()).Error
}

// ReleaseDelivery drops a claim that never got an execution. It deletes only
// a row still without one, scoped by tenant, so it cannot undo a claim another
// request has since completed or reach another tenant's row.
func (store *GORMWorkflowStore) ReleaseDelivery(ctx context.Context, tenantID, route, deliveryID string) error {
	if route == "" || deliveryID == "" {
		return nil
	}
	if tenantID == "" {
		return ErrTenantRequired
	}
	return store.db.WithContext(ctx).
		Where("tenant_id = ? AND route = ? AND delivery_id = ? AND execution_id = ?", tenantID, route, deliveryID, "").
		Delete(&webhookDeliveryModel{}).Error
}

// TakeOverDelivery hands a claim whose execution was never queued to another
// execution, and reports whether it did. The one it was taken from cannot be
// queued under the claim any more: that is answered with ErrClaimLost.
func (store *GORMWorkflowStore) TakeOverDelivery(ctx context.Context, tenantID, route, deliveryID, fromExecutionID, executionID string) (bool, error) {
	if tenantID == "" {
		return false, ErrTenantRequired
	}
	taken := store.db.WithContext(ctx).Model(&webhookDeliveryModel{}).
		Where("tenant_id = ? AND route = ? AND delivery_id = ? AND execution_id = ?", tenantID, route, deliveryID, PendingDelivery(fromExecutionID)).
		Update("execution_id", PendingDelivery(executionID))
	if taken.Error != nil {
		return false, fmt.Errorf("take over a delivery's claim: %w", taken.Error)
	}
	return taken.RowsAffected > 0, nil
}

// PruneExpiredDeliveries deletes delivery claims that expired before now, at
// most batch rows per statement, and returns how many went. A claim is only
// cleared by its own identifier arriving again, and most never do, so without
// this the table would keep every delivery it ever saw.
//
// A trigger's lease is there for less than a minute, and every server counts on it,
// so it goes by the database's clock, as LeaseTriggers does, and not by now.
func (store *GORMWorkflowStore) PruneExpiredDeliveries(ctx context.Context, now time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	cutoff := now.UTC()
	leaseCutoff, err := leaseTime(store.db.WithContext(ctx))
	if err != nil {
		return 0, fmt.Errorf("delete expired deliveries: %w", err)
	}
	const expired = "expires_at < ? AND (delivery_id <> ? OR expires_at < ?)"
	return sweepRows(ctx, store.db, batch, "expired deliveries",
		func(tx *gorm.DB, limit int) (ids []uint, err error) {
			err = tx.Model(&webhookDeliveryModel{}).
				Where(expired, cutoff, pollerLease, leaseCutoff).
				Order("expires_at ASC, id ASC").
				Limit(limit).
				Pluck("id", &ids).Error
			return ids, err
		},
		func(tx *gorm.DB, ids []uint) *gorm.DB {
			return tx.Where("id IN ?", ids).Where(expired, cutoff, pollerLease, leaseCutoff).Delete(&webhookDeliveryModel{})
		})
}

// EnsureWebhookRoutes mints the public routes for a workflow's webhook triggers
// without activating it, and returns them.
//
// An import saves a draft, so no binding exists yet and there would be nothing
// to tell the user. Minting here is safe because a route is keyed by
// (tenant, workflow, node) and reused forever: activation finds the same one
// rather than replacing it, so the URL reported at import is the URL the
// endpoint eventually answers on.
func (store *GORMWorkflowStore) EnsureWebhookRoutes(ctx context.Context, tenant TenantScope, workflowID string, document workflow.Document) ([]WebhookBinding, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	if store.webhooks == nil {
		return nil, nil
	}
	triggers := store.webhooks(document)
	bindings := make([]WebhookBinding, 0, len(triggers))
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, trigger := range triggers {
			if trigger.Path == "" || trigger.Method == "" {
				continue
			}
			route, err := mintWebhookRoute(tx, tenant.ID, workflowID, trigger.NodeID)
			if err != nil {
				return err
			}
			bindings = append(bindings, WebhookBinding{
				TenantID: tenant.ID, WorkflowID: workflowID, NodeID: trigger.NodeID,
				Method: trigger.Method, Route: route, Path: trigger.Path, Endpoint: trigger.Endpoint,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return bindings, nil
}

// WebhookRouteReader lists a workflow's public routes. It is the slice of the
// store a lifecycle hook needs, so the coordinator does not take the whole
// workflow repository to read three fields.
type WebhookRouteReader interface {
	WebhookRoutes(ctx context.Context, tenant TenantScope, workflowID string) ([]WebhookBinding, error)
}

// WebhookRouteMinter is the optional half of the workflow repository that can
// mint public routes ahead of activation. It is separate from
// WorkflowRepository so a store assembled without a webhook extractor is still
// a complete workflow repository.
type WebhookRouteMinter interface {
	EnsureWebhookRoutes(ctx context.Context, tenant TenantScope, workflowID string, document workflow.Document) ([]WebhookBinding, error)
}

// storableRoute reports whether a route could be stored at all. PostgreSQL
// refuses a query over a NUL or broken UTF-8, and that refusal is about the
// address a stranger typed, not about the database being away.
func storableRoute(route string) bool {
	return utf8.ValidString(route) && !strings.ContainsRune(route, 0)
}
