package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// NodeTypes exposes the server-owned node catalogue to API clients.
type NodeTypes struct {
	registry *node.Registry
	tenants  TenantResolver
	options  *loadoptions.Resolver
	// credentials builds a tenant-scoped resolver, so a request naming another
	// tenant's credential resolves to nothing rather than to a secret.
	credentials func(repository.TenantScope) loadoptions.CredentialResolver
	// availability reports which nodes this deployment cannot run, keyed by
	// node type. Nil means everything registered can run.
	availability func() map[string]string
}

// WithOptionLoading enables the load-options endpoint.
func (handler *NodeTypes) WithOptionLoading(
	tenants TenantResolver,
	resolver *loadoptions.Resolver,
	credentials func(repository.TenantScope) loadoptions.CredentialResolver,
) *NodeTypes {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	handler.tenants = tenants
	handler.options = resolver
	handler.credentials = credentials
	return handler
}

// NodeTypesOutput is a stable, metadata-only node catalogue. Executor bindings
// are private to the registry and omitted by Definition's JSON representation.
type NodeTypesOutput struct {
	// The catalogue is assembled per caller, so it is cacheable in the browser
	// that asked for it and nowhere between here and there.
	CacheControl string `header:"Cache-Control"`
	Body         []node.Definition
}

// NewNodeTypes constructs the node catalogue handler.
func NewNodeTypes(registry *node.Registry) *NodeTypes {
	return &NodeTypes{registry: registry, tenants: defaultTenantResolver{}}
}

// ExpressionGrammarOutput is the expression surface the editor validates
// against.
//
// It is served rather than duplicated in the client. The editor kept its own
// hardcoded list of roots and its own error message, so every root added on the
// server was rejected in the editor until somebody remembered to edit one
// specific Svelte file.
type ExpressionGrammarOutput struct {
	Body ExpressionGrammar
}

// ExpressionGrammar names everything an expression may use.
type ExpressionGrammar struct {
	// Roots are the values an expression may start from. `$(` is the prefix of
	// the `$('Node Name')` form, which takes a quoted argument rather than
	// being a plain name.
	Roots []string `json:"roots"`
	// Functions is the closed callable allowlist. Anything not here is a parse
	// error, so an expression cannot reach the host, the filesystem, the
	// network, or another tenant's data.
	Functions []string `json:"functions"`
}

// Register wires node metadata operations onto the API group.
func (handler *NodeTypes) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-expression-grammar",
		Method:      http.MethodGet,
		Path:        "/expression-grammar",
		Summary:     "Describe the expression grammar",
		Description: "Returns the roots and functions an expression may use, so the editor validates against the server rather than a copy that drifts from it.",
		Tags:        []string{"Nodes"},
	}, handler.Grammar)
	huma.Register(api, huma.Operation{
		OperationID: "get-node-icon",
		Method:      http.MethodGet,
		Path:        "/node-types/{type}/icon",
		Summary:     "Serve a node's icon",
		Description: "Returns the artwork a node ships. Only a registered node type that declares a served icon answers; everything else is 404. A node type the caller's tenant cannot see answers 404 exactly as an unregistered one does.",
		Tags:        []string{"Nodes"},
	}, handler.Icon)
	huma.Register(api, huma.Operation{
		OperationID: "load-node-property-options",
		Method:      http.MethodPost,
		Path:        "/node-types/{type}/load-options",
		Summary:     "Load a property's selectable values",
		Description: "Resolves the options for a property whose valid values live on the customer's own service. The loader is taken from the registered definition, never from the request. A node type the caller's tenant cannot see answers 404 exactly as an unregistered one does.",
		Tags:        []string{"Nodes"},
	}, handler.LoadOptions)
	huma.Register(api, huma.Operation{
		OperationID: "load-node-property-schema",
		Method:      http.MethodPost,
		Path:        "/node-types/{type}/load-schema",
		Summary:     "Load a resource mapper's columns",
		Description: "Resolves the column list a resource mapper maps onto, with each column's type, required flag and match eligibility. A sibling of load-options rather than a widening of it: an option is {label, value} and a column is not. A node type the caller's tenant cannot see answers 404 exactly as an unregistered one does.",
		Tags:        []string{"Nodes"},
	}, handler.LoadSchema)
	huma.Register(api, huma.Operation{
		OperationID: "list-node-types",
		Method:      http.MethodGet,
		Path:        "/node-types",
		Summary:     "List supported node types",
		Description: "Returns the server-defined, versioned node catalogue used by the workflow editor and compiler, narrowed to the caller's tenant. A node type scoped to other tenants is absent, exactly as if it were not registered; an embed session sees what its own tenant sees, narrowed further to the node types its host declared at mint (`allow.nodeTypes`), if any.",
		Tags:        []string{"Nodes"},
	}, handler.List)
}

// List returns definitions in the registry's stable type/version order,
// narrowed to what the caller's tenant may use.
func (handler *NodeTypes) List(ctx context.Context, _ *struct{}) (*NodeTypesOutput, error) {
	if handler.registry == nil {
		return nil, huma.Error503ServiceUnavailable("node catalogue unavailable")
	}
	// The catalogue is per tenant now, so it can no longer be served with the
	// same body to everyone: a node type scoped to other tenants is absent,
	// exactly as if it were not registered at all.
	definitions := handler.registry.ListFor(handler.tenants.Resolve(ctx).ID)
	// An embed session whose host declared node types sees only those, so
	// the picker never offers a node a save would then refuse.
	// Nor does it offer any session a node of the server's own workspace, which
	// no grant gives one.
	if session, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		allowed := definitions[:0:0]
		for _, definition := range definitions {
			if !definition.HomeOnly && nodes.EmbedAllowsNodeType(session.Confinement, definition.Type) {
				allowed = append(allowed, definition)
			}
		}
		definitions = allowed
	}
	if handler.availability != nil {
		// Stamped here rather than stored on the definition: the catalogue is
		// static and assembled once at startup, while whether a node can run is
		// a property of this deployment right now.
		unavailable := handler.availability()
		for index := range definitions {
			if reason, blocked := unavailable[definitions[index].Type]; blocked {
				definitions[index].Unavailable = reason
			}
		}
	}
	// Cacheable in the browser that asked for it and nowhere between here and
	// there: the body depends on who is asking.
	return &NodeTypesOutput{CacheControl: "private, no-cache", Body: definitions}, nil
}

// WithAvailability reports which nodes this deployment cannot run.
//
// A function rather than a map, because the answer can change while the process
// is up — a compiler sidecar that comes back, a credential store that is
// configured after boot — and a snapshot taken at composition would go stale
// in exactly the direction that misleads.
func (handler *NodeTypes) WithAvailability(report func() map[string]string) *NodeTypes {
	handler.availability = report
	return handler
}

// Grammar returns the expression surface the server actually accepts.
func (handler *NodeTypes) Grammar(context.Context, *struct{}) (*ExpressionGrammarOutput, error) {
	return &ExpressionGrammarOutput{Body: ExpressionGrammar{
		Roots:     expression.Roots(),
		Functions: expression.FunctionNames(),
	}}, nil
}

// loadOptionsInput is a partially configured node straight from a browser.
//
// It is untrusted input in the strongest sense: the type, the property and
// every parameter value are attacker-controlled, and the server then makes an
// outbound request shaped by them. Three rules follow, and they are enforced
// below rather than assumed — validate against the registry and take the loader
// from the registered definition, never from the request; treat every parameter
// value as data to be escaped; and resolve the credential by ID under the
// caller's tenant.
type loadOptionsInput struct {
	Type string `path:"type"`
	Body struct {
		Version  string `json:"version,omitempty" doc:"Node type version. Omit for the registered default."`
		Property string `json:"property" doc:"The property whose options to load, by its key. A property inside a collection or a fixed collection's group is accepted by its own key; a top-level property of the same key wins, and among nested ones the first declared does."`
		// Mode names which of a resource locator's modes is asking. A locator
		// carries a loader per mode rather than one for the property, because
		// "from list" searches and "by ID" does not.
		Mode string `json:"mode,omitempty" doc:"For a resource locator, the mode whose list to load."`
		// Parameters is the node as currently configured in the editor.
		Parameters map[string]any `json:"parameters,omitempty"`
		// CredentialID names a credential in the caller's own tenant. Inline
		// credential fields are never accepted.
		CredentialID string `json:"credentialId,omitempty"`
		// WorkflowID bounds an internal lookup for an embed session.
		WorkflowID string `json:"workflowId,omitempty"`
	}
}

// LoadOptionsResource is a resolved option list.
type LoadOptionsResource struct {
	Options []loadoptions.Option `json:"options"`
	Reason  string               `json:"reason,omitempty" doc:"Why the list is empty, when it is empty for a reason the user can act on."`
}

type loadOptionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         LoadOptionsResource
}

// LoadOptions resolves a property's selectable values.
func (handler *NodeTypes) LoadOptions(ctx context.Context, input *loadOptionsInput) (*loadOptionsOutput, error) {
	if handler.registry == nil || handler.options == nil {
		return nil, huma.Error503ServiceUnavailable("the node catalogue is unavailable")
	}

	declared, err := handler.declaredProperty(ctx, input)
	if err != nil {
		return nil, err
	}

	loader := declared.LoadOptions
	if declared.Kind == node.PropertyResourceLocator {
		// From the declared mode, never from the request: the request says
		// *which* mode is asking, and the server decides what that mode may
		// load.
		loader = nil
		for _, mode := range declared.Modes {
			if mode.Name == input.Body.Mode {
				loader = mode.LoadOptions
				break
			}
		}
		if loader == nil {
			return nil, huma.Error422UnprocessableEntity("that resource locator has no list for the mode you asked for")
		}
	}
	if loader == nil {
		return nil, huma.Error422UnprocessableEntity("that property's options are fixed and do not need loading")
	}

	for _, key := range loader.DependsOn {
		// A dependency holding an expression cannot be resolved: there is no
		// item to evaluate it against, because there is no execution. Refusing
		// beats guessing — a guessed value produces a wrong list, and
		// evaluating against an empty item produces a confidently wrong one.
		if dependencyIsExpression(input.Body.Parameters[key]) {
			return &loadOptionsOutput{
				CacheControl: "no-store",
				Body: LoadOptionsResource{
					Options: []loadoptions.Option{},
					Reason:  fmt.Sprintf("%s depends on an expression, which cannot be resolved while editing", input.Body.Property),
				},
			}, nil
		}
	}
	scope, err := handler.scopeFor(ctx, input, loader.DependsOn)
	if err != nil {
		return nil, err
	}
	tenant := handler.tenants.Resolve(ctx)

	result, err := handler.options.Load(ctx, *loader, scope, input.Body.CredentialID, handler.credentials(tenant))
	if err != nil {
		return nil, huma.Error502BadGateway(err.Error())
	}
	if result.Options == nil {
		result.Options = []loadoptions.Option{}
	}
	// So the browser does not refetch on every focus, except for a list of this
	// server's own tables and workflows, which may have grown since.
	cacheControl := "private, max-age=30"
	if loader.Source == property.LoaderInternal && loader.CredentialType == "" {
		cacheControl = "no-store"
	}
	return &loadOptionsOutput{
		CacheControl: cacheControl,
		Body:         LoadOptionsResource{Options: result.Options, Reason: result.Reason},
	}, nil
}

// declaredProperty resolves the property a request names, from the registered
// definition and never from the request, under the caller's own view of the
// catalogue: a type the tenant may not see is treated as unregistered.
func (handler *NodeTypes) declaredProperty(ctx context.Context, input *loadOptionsInput) (*node.PropertyDefinition, error) {
	version := workflow.TypeVersion{}
	if input.Body.Version != "" {
		parsed, err := workflow.ParseTypeVersion(input.Body.Version)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("the node type version is not a decimal number")
		}
		version = parsed
	}
	definition, found := handler.registry.ResolveFor(handler.tenants.Resolve(ctx).ID, input.Type, version)
	if !found {
		return nil, huma.Error404NotFound("that node type is not registered")
	}
	if found := findProperty(definition.Parameters, input.Body.Property); found != nil {
		return found, nil
	}
	return nil, huma.Error404NotFound("that node type has no such property")
}

// findProperty finds a property by key: among the node's own parameters first,
// then inside its collections and the groups of its fixed collections.
//
// A setting n8n stores under an Options collection — Columns to Watch is one —
// is a property of its own with a loader of its own, and the editor asks for it
// by its own key. A top-level parameter of the same key wins, so naming a nested
// property can never reach for a loader a top-level one already owns.
func findProperty(properties []node.PropertyDefinition, key string) *node.PropertyDefinition {
	for index := range properties {
		if properties[index].Key == key {
			return &properties[index]
		}
	}
	for index := range properties {
		if found := findProperty(properties[index].Fields, key); found != nil {
			return found
		}
		for group := range properties[index].Groups {
			if found := findProperty(properties[index].Groups[group].Fields, key); found != nil {
				return found
			}
		}
	}
	return nil
}

// scopeFor builds the tenancy and dependency scope both loaders run under.
//
// One function for both endpoints, deliberately. An internal loader constructs
// no request, so nothing the egress policy defends applies to it, and the embed
// middleware allows the whole /node-types/ subtree on read scope without ever
// reading a body — this is the only check between an embedded editor and
// everything a loader can see across the tenant. Two copies of it is how two
// gates drift apart.
func (handler *NodeTypes) scopeFor(ctx context.Context, input *loadOptionsInput, dependsOn []string) (loadoptions.Scope, error) {
	dependencies := make(map[string]string, len(dependsOn))
	for _, key := range dependsOn {
		value, present := input.Body.Parameters[key]
		if !present || value == nil || dependencyIsExpression(value) {
			continue
		}
		dependencies[key] = locatorDependency(value)
	}
	scope := loadoptions.Scope{TenantID: handler.tenants.Resolve(ctx).ID, Dependencies: dependencies}
	session, embedded := middleware.EmbedSessionFrom(ctx)
	if !embedded {
		// A scoped key bound to one workflow is held to that workflow the way
		// a session is: the routing gate refuses it GET /workflows and GET
		// /datastores so it cannot learn sibling ids, and a loader that took
		// the narrowing from the body would hand it both lists anyway. The
		// key's own automation already chose which credentials its workflow
		// uses (see confinedDocumentProblem), so only the workflow is pinned.
		if bound, confined := boundWorkflow(ctx); confined {
			if input.Body.WorkflowID != "" && input.Body.WorkflowID != bound {
				return loadoptions.Scope{}, huma.Error403Forbidden(fmt.Sprintf(
					"this key is bound to workflow %s and cannot load options for %s", bound, input.Body.WorkflowID))
			}
			scope.WorkflowID = bound
			return scope, nil
		}
		scope.WorkflowID = input.Body.WorkflowID
		return scope, nil
	}
	// An empty WorkflowID reads as "unrestricted" to every loader, so a session
	// bound to something else (a data table, a folder) must never carry one in.
	// The route gate already refuses those sessions this endpoint.
	if session.WorkflowID == "" {
		return loadoptions.Scope{}, huma.Error403Forbidden("this embed session is not bound to a workflow and cannot load options")
	}
	// Refused rather than silently narrowed. A request naming another workflow
	// is either a mistake or a probe, and answering it with this session's own
	// list would tell the caller nothing about which one it got — which is the
	// reading that turns a bug into a slow leak.
	if input.Body.WorkflowID != "" && input.Body.WorkflowID != session.WorkflowID {
		return loadoptions.Scope{}, huma.Error403Forbidden(fmt.Sprintf(
			"this embed session is scoped to workflow %s and cannot load options for %s",
			session.WorkflowID, input.Body.WorkflowID))
	}
	scope.WorkflowID = session.WorkflowID
	// What the session's document may reference is what its pickers may offer.
	// Only for a session that may save one: a read-only session has nothing to
	// pick, and what its host granted the document is not a directory for it.
	if session.Allows(embed.ScopeWrite) {
		confinement := session.Confinement
		scope.Confinement = &confinement
	}

	// And the credential has to be one this session may read with. A schema
	// read is performed on behalf of whoever holds the editor, so "this session
	// may read" and "this session may read *with that credential*" are two
	// different permissions and only the second one bounds the blast radius.
	//
	// The bound is the session's own confinement — minted from the revision the
	// workflow's owner published — and not a fresh read of the workflow's
	// latest draft. Reading the draft here made the two gates disagree: a guest
	// could attach a credential to an unsaved draft and drive the internal
	// loaders with a secret the published revision never referenced, while the
	// save and run of that same draft were refused.
	if strings.TrimSpace(input.Body.CredentialID) == "" {
		return scope, nil
	}
	if !session.Confinement.AllowsCredential(strings.TrimSpace(input.Body.CredentialID)) {
		return loadoptions.Scope{}, huma.Error403Forbidden(fmt.Sprintf(
			"workflow %s does not use that credential, so this embed session may not read with it", session.WorkflowID))
	}
	return scope, nil
}

// dependencyIsExpression reports whether a dependency's value is only known
// when a run evaluates it: an expression marker, or a resource locator whose
// own value is one (how a By ID locator holds `{{ $workflow.id }}`). Either way
// a loader asked about it would be handed the marker's JSON in place of a value.
func dependencyIsExpression(value any) bool {
	if property.ExpressionMarker(value) {
		return true
	}
	if locator, ok := property.ReadLocator(value); ok {
		return property.ExpressionMarker(locator.Value)
	}
	return false
}

// locatorDependency renders a dependency value for a loader's path.
//
// A resource locator is a dependency as often as it is a target — a Table
// locator depends on the Schema one — and the stored form is an object. Sending
// it through fmt.Sprint would put `map[__rl:true mode:list value:public]` into
// the endpoint path, which is a lookup that quietly returns nothing.
func locatorDependency(value any) string {
	if locator, ok := property.ReadLocator(value); ok {
		return fmt.Sprint(locator.Value)
	}
	switch value.(type) {
	case map[string]any, []any:
		// A structure — an Options collection a loader reads one setting of — is
		// sent as JSON. Printed with Sprint it would be `map[a:1]`, which nothing
		// can read back.
		if encoded, err := json.Marshal(value); err == nil {
			return string(encoded)
		}
	}
	return fmt.Sprint(value)
}

// MapperColumn is one column a resource mapper may write.
type MapperColumn struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Type        string `json:"type,omitempty" doc:"string, number, boolean, dateTime, object or array. An unrecognised type renders as text with a warning rather than disappearing from the form."`
	Required    bool   `json:"required,omitempty"`
	// CanBeUsedToMatch marks a column that identifies a row.
	CanBeUsedToMatch bool `json:"canBeUsedToMatch,omitempty"`
	DefaultMatch     bool `json:"defaultMatch,omitempty"`
	// ReadOnly marks a column the database fills in. It may be matched on and
	// never written.
	ReadOnly bool                      `json:"readOnly,omitempty"`
	Options  []property.PropertyOption `json:"options,omitempty"`
}

// LoadSchemaResource is a resolved column list.
type LoadSchemaResource struct {
	Fields []MapperColumn `json:"fields"`
	Reason string         `json:"reason,omitempty" doc:"Why the list is empty, when it is empty for a reason the user can act on."`
}

type loadSchemaOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         LoadSchemaResource
}

// LoadSchema resolves a resource mapper's columns.
//
// It reuses load-options' request body, registry validation and embed bound
// deliberately: two endpoints that answer for the same node with two gates is
// how two gates drift apart.
func (handler *NodeTypes) LoadSchema(ctx context.Context, input *loadOptionsInput) (*loadSchemaOutput, error) {
	if handler.registry == nil || handler.options == nil {
		return nil, huma.Error503ServiceUnavailable("the node catalogue is unavailable")
	}
	declared, err := handler.declaredProperty(ctx, input)
	if err != nil {
		return nil, err
	}
	if declared.Kind != node.PropertyResourceMapper || declared.Mapper == nil || declared.Mapper.Schema == nil {
		return nil, huma.Error422UnprocessableEntity("that property is not a resource mapper and has no column list")
	}

	for _, key := range declared.Mapper.Schema.DependsOn {
		// As in LoadOptions: an expression has no item to evaluate against
		// while editing, and a guessed value lists the wrong columns.
		if dependencyIsExpression(input.Body.Parameters[key]) {
			return &loadSchemaOutput{
				CacheControl: "no-store",
				Body: LoadSchemaResource{
					Fields: []MapperColumn{},
					Reason: fmt.Sprintf("%s depends on an expression, which cannot be resolved while editing", input.Body.Property),
				},
			}, nil
		}
	}

	scope, err := handler.scopeFor(ctx, input, declared.Mapper.Schema.DependsOn)
	if err != nil {
		return nil, err
	}
	schema, err := handler.options.LoadSchema(ctx, *declared.Mapper.Schema, scope,
		input.Body.CredentialID, handler.credentials(handler.tenants.Resolve(ctx)))
	if err != nil {
		return nil, huma.Error502BadGateway(err.Error())
	}
	fields := make([]MapperColumn, 0, len(schema.Fields))
	for _, field := range schema.Fields {
		fields = append(fields, MapperColumn{
			ID: field.ID, DisplayName: field.DisplayName, Type: field.Type,
			Required: field.Required, CanBeUsedToMatch: field.CanBeUsedToMatch,
			DefaultMatch: field.DefaultMatch, ReadOnly: field.ReadOnly, Options: field.Options,
		})
	}
	return &loadSchemaOutput{
		// Uncached, unlike an option list: a mapping validated against a stale
		// column set would refuse a column that exists or accept one that no
		// longer does.
		CacheControl: "no-store",
		Body:         LoadSchemaResource{Fields: fields, Reason: schema.Reason},
	}, nil
}

// nodeIconInput identifies the artwork to serve.
type nodeIconInput struct {
	Type    string `path:"type"`
	Version string `query:"version" doc:"Node type version. Omit for the registered default."`
	Theme   string `query:"theme" enum:"light,dark" doc:"Which variant to serve. A node shipping one variant serves it for both."`
}

// nodeIconOutput carries the bytes and the headers that keep them inert.
type nodeIconOutput struct {
	ContentType  string `header:"Content-Type"`
	NoSniff      string `header:"X-Content-Type-Options"`
	CSP          string `header:"Content-Security-Policy"`
	CacheControl string `header:"Cache-Control"`
	Body         []byte
}

// Icon serves a node's own artwork.
//
// SVG is an active document format — it can carry script, event handlers and
// external references — and this editor is embedded in customer pages, so a
// stored XSS here is a cross-tenant problem rather than a cosmetic one. Three
// layers defend it and all three are wanted: the bytes are checked when a node
// registers, so hostile artwork fails to load rather than being rendered safely
// forever; the response is served inert by these headers; and the editor renders
// through `<img src>`, which gives the browser's own image sandbox.
func (handler *NodeTypes) Icon(ctx context.Context, input *nodeIconInput) (*nodeIconOutput, error) {
	if handler.registry == nil {
		return nil, huma.Error503ServiceUnavailable("the node catalogue is unavailable")
	}
	version := workflow.TypeVersion{}
	if input.Version != "" {
		parsed, err := workflow.ParseTypeVersion(input.Version)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("the node type version is not a decimal number")
		}
		version = parsed
	}
	// A type the caller's tenant may not see answers exactly as an
	// unregistered one does: the difference would tell any caller which node
	// types this deployment runs for somebody else.
	definition, found := handler.registry.ResolveFor(handler.tenants.Resolve(ctx).ID, input.Type, version)
	if !found {
		return nil, huma.Error404NotFound("that node type is not registered")
	}
	icon := definition.IconFor(input.Theme)
	if icon == nil {
		// A node using a builtin glyph ships no bytes; that name resolves in
		// the editor to a component it already imports.
		return nil, huma.Error404NotFound("that node type ships no icon")
	}

	cacheControl := "public, max-age=86400, immutable"
	if handler.registry.Scoped(input.Type) {
		// A scoped type's artwork is served to some tenants only, so it must
		// not sit in a shared cache for a day. No pack can reach this through
		// its manifest today — a directory pack carries no icon assets and the
		// shipped packs use builtin glyphs — so this is only reachable from a
		// registration made in code, which is exactly how a deployment ships
		// its own nodes.
		cacheControl = "private, max-age=86400, immutable"
	}
	return &nodeIconOutput{
		ContentType: icon.MediaType,
		NoSniff:     "nosniff",
		// Nothing loads, nothing executes, and the document is sandboxed even
		// if a browser is persuaded to treat it as a page.
		CSP: "default-src 'none'; style-src 'unsafe-inline'; sandbox",
		// Immutable per type and version: a node's artwork does not change
		// without its version changing.
		CacheControl: cacheControl,
		Body:         icon.Bytes,
	}, nil
}
