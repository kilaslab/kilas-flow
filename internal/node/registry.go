// Package node owns the server-defined workflow node catalogue.
package node

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	propertypkg "github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Definition is the complete server-owned description of a supported node.
// ExecutorID is intentionally an opaque server-only binding and is omitted
// from API responses.
type Definition struct {
	Type    string               `json:"type"`
	Version workflow.TypeVersion `json:"version"`
	// LoopEntry marks a node a back edge may close onto, so the compiler can
	// accept a bounded loop without learning a node type by name.
	LoopEntry bool `json:"loopEntry,omitempty"`
	// Transaction is workflow.NodeDefinition.Transaction.
	Transaction bool `json:"-"`
	// ReentryPoint marks a node a back edge may also close onto, though it has
	// no batch state machine: every arrival runs it again as an ordinary
	// invocation with the items the loop returned. The Wait node is one, so a
	// poll — wait, ask, and go back to the wait while the answer is not ready —
	// compiles. Every pass costs a wait, which is what keeps such a loop from
	// spinning; the runner still caps how often one execution re-enters it.
	ReentryPoint bool `json:"-"`
	// WholeBatch marks a node that must see all of its input at once, such as
	// a Code node whose body sums or groups its items. The runner then never
	// splits it into one-item calls, not even to tolerate a failure item by
	// item: a failure fails the whole call, which onError handles as usual.
	WholeBatch bool `json:"-"`
	// WholeBatchFor marks a node that is WholeBatch in some configurations
	// only, such as a send and wait: one question is asked for the whole
	// input, while the node's other operations work item by item. Read with
	// the node's stored parameters; nil is never.
	WholeBatchFor func(parameters map[string]any) bool `json:"-"`
	// ErrorAsMessage marks a node whose tolerated failures carry `error` as
	// the message alone, which is what n8n's Code node writes. Other nodes
	// carry the {message, node} object; n8n's own shape differs from node to
	// node, and the HTTP Request node, for one, writes an object.
	ErrorAsMessage bool `json:"-"`
	// FailedItemOutput says where continueRegularOutput sends an item this node
	// failed on when an error item on the first output would be wrong: the
	// name of an output that takes the item as it came in, or
	// workflow.FailedItemDropped for none. n8n's If hands such an item to its
	// false branch and its Filter discards it; an error item on the first output
	// would pass a Filter, or take an If's true branch, with none of its data.
	// Empty is the error item on the first output, which other nodes write.
	FailedItemOutput string `json:"-"`
	// FailedItemOutputFor is FailedItemOutput for a node where it depends on the
	// stored parameters, as a Switch's fallback does. Nil leaves FailedItemOutput.
	FailedItemOutputFor func(parameters map[string]any) string `json:"-"`
	// FormPage marks a node that serves a page of a hosted multi-page form
	// (n8n's Form node). A form trigger in a workflow holding one answers its
	// submission with the next page rather than an acknowledgement; marking
	// the definition keeps that decision free of node type names.
	FormPage bool `json:"-"`
	// FormPageWhen marks a node that serves such a page in some
	// configurations only — a Wait set to resume on a form with fields of
	// its own, which n8n's form trigger counts as its next page as it does a
	// Form node. Read with the node's stored parameters; nil is never.
	FormPageWhen func(parameters map[string]any) bool `json:"-"`
	// Pauses marks a node that may park its run until later: a Wait, a form
	// page, a chat reply. A fast endpoint's run is never stored while it runs,
	// so it cannot be parked, and activation refuses the two together. A send
	// and wait operation is recognised by its name and needs no mark.
	Pauses bool `json:"-"`
	// Harmless is workflow.NodeDefinition.Harmless.
	Harmless func(parameters map[string]any) bool `json:"-"`
	// AsksFirst is workflow.NodeDefinition.AsksFirst.
	AsksFirst bool `json:"-"`
	// Answers is workflow.NodeDefinition.Answers.
	Answers bool `json:"-"`

	DisplayName string          `json:"displayName"`
	Description string          `json:"description,omitempty"`
	Category    string          `json:"category"`
	Inputs      []workflow.Port `json:"inputs"`
	Outputs     []workflow.Port `json:"outputs"`
	// PortsFromParameters says that PortsFor is set: Inputs and Outputs are
	// those of a node with nothing configured. The registry writes it.
	PortsFromParameters bool                     `json:"portsFromParameters,omitempty"`
	Parameters          []PropertyDefinition     `json:"parameters"`
	SharedSettings      []PropertyDefinition     `json:"sharedSettings"`
	ExecutorID          string                   `json:"-"`
	Validate            workflow.ConfigValidator `json:"-"`
	// ValidateNew is workflow.NodeDefinition.ValidateNew.
	ValidateNew workflow.ConfigValidator `json:"-"`

	// --- Presentation ------------------------------------------------------
	//
	// Everything visual used to live in the SPA, hardcoded against KilasFlow's
	// own node types, so a node the server added arrived on the canvas as a
	// grey box with no subtitle. That is fine for a closed list written in this
	// repository and stops being fine the moment a generated pack brings a
	// hundred operations nobody will hand-write frontend entries for.

	// Group is behavioural and multi-valued: what a node *does*, as against
	// where it is filed. It is deliberately separate from Category, which is a
	// panel-grouping label — the picker used to decide whether a node could
	// start a workflow by comparing that display string, which is behaviour
	// inferred from a caption.
	Group []NodeGroup `json:"group"`
	// Icon names the glyph in each theme. See NodeIcon for the two forms.
	Icon *NodeIcon `json:"icon,omitempty"`
	// IconLight and IconDark are a node's own artwork, served by the icon
	// route. A node using a `builtin:` glyph ships none: that name resolves in
	// the editor to a component it already imports.
	IconLight *IconAsset `json:"-"`
	IconDark  *IconAsset `json:"-"`
	// IconColor is the accent the canvas draws the node with.
	IconColor string `json:"iconColor,omitempty"`
	// Subtitle is a `{{ $parameter.key }}` template the editor renders beneath
	// the node's name, so a configured node says what it will do. See
	// SubtitleRoot for why the dialect is restricted.
	Subtitle string `json:"subtitle,omitempty"`
	// DocumentationURL points at this node's reference page.
	DocumentationURL string `json:"documentationUrl,omitempty"`
	// Unavailable explains why this deployment cannot run this node, or is
	// empty when it can.
	//
	// Presentation, not policy: the node still refuses at run time, and this is
	// how the editor learns to say so first. A user must not discover after a
	// workflow is saved and activated that the deployment was never able to run
	// one of its nodes.
	//
	// It is never set by a definition — the catalogue is static and this is a
	// property of the running deployment — so the API stamps it on the way out.
	Unavailable string `json:"unavailable,omitempty"`
	// Codex carries the picker's own metadata, kept in a block of its own so
	// panel arrangement can change without disturbing the node's identity.
	Codex *NodeCodex `json:"codex,omitempty"`

	// Webhook declares that this node type binds an inbound HTTP path.
	//
	// Exactly one node type could do this before, and it was named at
	// composition — so a Telegram or WAHA trigger could be registered, placed
	// on a canvas, saved and activated, and would simply never receive a
	// request. No error, just an active workflow that is unreachable.
	Webhook *WebhookDeclaration `json:"webhook,omitempty"`
	// HostEvents declares that this node type starts runs from events the
	// host publishes through POST /api/v1/events rather than from an inbound
	// request. The declaration names where the subscriptions live — a node
	// parameter for the built-in trigger, the type's own event list for a
	// pack trigger — so activation can record them without knowing either
	// kind of trigger by name.
	HostEvents *HostEventDeclaration `json:"hostEvents,omitempty"`
	// EventCatalogue describes the host events a trigger offers in the
	// editor: one entry per event type, with the JSON schema of its payload
	// and a sample. It is served with the definition because the editor is
	// where a host's events meet the people wiring them; a trigger with no
	// catalogue still runs, it just has nothing to offer a picker.
	EventCatalogue []EventDefinition `json:"eventCatalogue,omitempty"`
	// Credentials are the credential types this node can use.
	//
	// Named by string rather than by a typed reference, which is what n8n does
	// too: it keeps the node catalogue from having to know the credential
	// catalogue exists, and it is what would otherwise invert the dependency
	// the moment a credential type wanted to reference a node.
	Credentials []CredentialRequirement `json:"credentials,omitempty"`
	// CredentialTypeParameter names a parameter whose value is one more
	// credential type this node accepts, beyond the ones Credentials lists.
	//
	// It is for a node that can sign a request with a credential of any type
	// whose authentication applies to one — the HTTP Request node's
	// "predefined credential type", n8n's escape hatch for every service
	// without a node. Listing every such type in Credentials would freeze the
	// list at the moment the definition was built, before a node pack had
	// registered its own types, and offer the editor a picker per type. The
	// editor reads the parameter instead and offers a picker for the one type
	// it names, while VisibleWhen holds.
	CredentialTypeParameter *CredentialTypeParameter `json:"credentialTypeParameter,omitempty"`
	// AcceptsCredential is the compiler's half of CredentialTypeParameter: it
	// reports whether a node configured with these parameters may attach a
	// credential of a type Credentials does not list. Nil accepts none, which
	// is every node but the few that name a type by parameter.
	AcceptsCredential func(parameters map[string]any, credentialType string) bool `json:"-"`
	// Source says where this definition came from.
	//
	// It is set by the registration path, never read from the definition: a
	// pack that could declare itself built-in would inherit the built-in
	// namespace and win every precedence contest, so the tag has to be a
	// property of *how* something was registered rather than of what it
	// claims.
	Source Source `json:"source"`
	// PortsFor computes this node's ports from its own parameters.
	//
	// A Switch has one output per rule the user wrote and a Merge has as many
	// inputs as it was told to take, so their ports are not a property of the
	// type. It is a callback for the same reason Validate is: the answer
	// depends on the node, not on the definition.
	//
	// The static Inputs and Outputs stay, and are what the editor shows for an
	// unconfigured node and what the catalogue advertises — a picker cannot ask
	// a node that does not exist yet how many ports it will have.
	//
	// The function is not serialised, so the web editor mirrors it by hand in
	// web/src/lib/workflow-editor/ports.ts (resolvedPorts). A new PortsFor must
	// be mirrored there too: nodes/ports_for_golden_test.go fails for a node
	// that resolves ports in Go and has no case in the editor, and its golden
	// is what the web suite holds the mirror to.
	PortsFor func(parameters map[string]any, version workflow.TypeVersion) (inputs, outputs []workflow.Port) `json:"-"`
	// RequiredInputsFor names the item inputs, by port name, that must have
	// received items before a node with several of them runs; see
	// workflow.NodeDefinition. Nil means any one input is enough.
	RequiredInputsFor func(parameters map[string]any, version workflow.TypeVersion) []string `json:"-"`
	// LifecycleID binds this node's activate and deactivate hooks, by the same
	// opaque server-owned identifier pattern as ExecutorID: a trigger that
	// declares a hook nobody registered fails at startup rather than at
	// activation.
	LifecycleID string `json:"-"`
	// VisibleTo scopes this node type to a set of tenants. Empty means every
	// tenant, which is what every definition did before this field existed.
	//
	// It is registration input: the registry normalises it (each ID checked,
	// sorted, de-duplicated) and keeps the result, and the operator's
	// packs.visible_to configuration can replace it after registration. A scope
	// belongs to the node TYPE, so every registered version of a type must carry
	// the same one, and a built-in can never be scoped.
	//
	// Tagged json:"-" deliberately: the catalogue is served to every tenant, and
	// which tenants a node is reserved for is not theirs to read.
	VisibleTo []string `json:"-"`
	// HomeOnly keeps a built-in that reaches the server's own machine in the
	// server's own workspace: every other tenant is without it until the
	// operator grants it by name; see home.go.
	HomeOnly bool `json:"-"`
	// Trial marks a built-in that is being tried out: it runs only on a server whose
	// operator switched it on (Registry.SwitchOn), and a HomeOnly one cannot be
	// granted to another tenant; see home.go.
	Trial bool `json:"trial,omitempty" doc:"The node is an experiment: what it does may still change, and it runs only where the server's operator switched it on"`
	// ToolFormOf names the node type this one is the agent-tool form of. A
	// tool form runs its base's executor with its base's credentials, so it
	// can never be visible where its base is not: the registry refuses one
	// registered before its base or with a different scope, refuses an
	// operator grant naming it, and rescopes it whenever its base is scoped.
	ToolFormOf string `json:"-"`
	// N8NSource records the community n8n node this definition is installed
	// from: the npm package and the node name inside it, which an n8n
	// workflow references as "<package>.<node>".
	//
	// It is what lets the n8n importer resolve a community type onto the node
	// this installation runs for it, without a hand-written mapping entry per
	// package: the sidecar records it for every node it converts, and a pack
	// declares it in its manifest when the pack covers a community package.
	// Nil for built-ins and for packs that mirror one of n8n's own nodes —
	// those are mapped by name in the adapter's table instead.
	//
	// Tagged json:"-" deliberately: it is importer plumbing, and serving it
	// would change the public node-types response for no reader yet.
	N8NSource *N8NSource `json:"-"`
}

// N8NSource identifies the community n8n node a definition was installed from.
type N8NSource struct {
	// Package is the npm package name, scoped or not ("@apify/n8n-nodes-apify").
	Package string
	// Node is the node name inside the package an n8n workflow pairs with it
	// ("apify", making the n8n type "@apify/n8n-nodes-apify.apify").
	Node string
}

// HostEventDeclaration is how a node type says it starts from host events.
//
// It is the trigger-family counterpart of WebhookDeclaration, and it holds the
// two halves a subscription needs: where the event types this node listens for
// are named, and where the event's own type sits in the item the run starts
// with. A node type that declares neither parameter nor events subscribes to
// nothing, which is the honest reading of an empty declaration rather than an
// error — the same way a webhook declaration with no path binds no route.
type HostEventDeclaration struct {
	// Parameter is the parameter key holding the event types this node
	// subscribes to, for a trigger whose subscriptions are chosen per node.
	Parameter string `json:"parameter,omitempty"`
	// Events are the event types fixed by the type itself, for a trigger
	// whose event list is part of its declaration — a pack trigger's ports.
	// Ignored when Parameter names a per-node subscription list.
	Events []string `json:"events,omitempty"`
	// EventPath is the dotted path in the trigger item naming the event, for
	// a trigger that routes an item to the port matching its event. Empty
	// means the trigger emits every event from its one output.
	EventPath string `json:"eventPath,omitempty"`
}

// EventDefinition is one host event a trigger offers: its type, the JSON
// schema of its payload, and a sample of it. Declared by a pack (the host's
// own product pack is the usual author) so the editor can offer the events
// and something to test a workflow against, rather than a bare string.
type EventDefinition struct {
	// Type is the event type exactly as it is published and subscribed to.
	Type string `json:"type"`
	// Title is the human name shown in a picker.
	Title string `json:"title,omitempty"`
	// Schema is the JSON schema of the event's payload.
	Schema json.RawMessage `json:"schema,omitempty"`
	// Sample is a full sample event document.
	Sample json.RawMessage `json:"sample,omitempty"`
}

// WebhookDeclaration is how a node type says it answers an inbound request.
//
// Modelled on n8n's IWebhookDescription. The path and method are read from
// parameter *keys the definition names*, rather than from literal keys the
// extractor knows, so a trigger whose path lives under `chatPath` still binds.
type WebhookDeclaration struct {
	// Name identifies this webhook when a node declares more than one.
	Name string `json:"name"`
	// PathParameter is the parameter key holding the path.
	PathParameter string `json:"pathParameter,omitempty"`
	// MethodParameter is the parameter key holding the HTTP method, when the
	// node lets a user choose one.
	MethodParameter string `json:"methodParameter,omitempty"`
	// Method is the fixed method for a trigger that does not offer a choice —
	// a Telegram bot always receives POST.
	Method string `json:"method,omitempty"`
	// HandshakeMethod is a second fixed method, bound beside Method, for a
	// sender that checks the endpoint with one method and delivers with
	// another: Meta verifies a callback URL with GET and posts events to it.
	// It is not part of the catalogue document, because the editor has nothing
	// to show for it: the address a person copies is the same.
	HandshakeMethod string `json:"-"`
	// StaticPath binds a node with no path parameter at all, which is what a
	// trigger whose route is entirely minted needs.
	StaticPath string `json:"staticPath,omitempty"`
	// BindWhen decides, from a node's own parameters, whether it binds a
	// route at all. Nil always binds, which is what every webhook trigger
	// did before this existed.
	//
	// It is for a trigger whose public endpoint is an opt-in: a Chat Trigger
	// that is not public is tested from the editor's canvas and must answer
	// nothing on the internet, so a document that leaves it private
	// publishes no URL rather than one that answers 404 by hand. It is not
	// part of the catalogue document because it is a Go function, like
	// PortsFor; the editor reads the same parameter itself.
	BindWhen func(parameters map[string]any) bool `json:"-"`
	// StreamNodes names, from the whole document, the IDs of the nodes whose
	// streamed text a streaming answer of this trigger shows; every other
	// node's text stays inside the run. Nil leaves the stream to what the
	// trigger's own parameters say (an API endpoint's streamNodes option),
	// and an empty list streams nothing, so the answer arrives whole at the
	// end.
	//
	// It is for a trigger whose stream is a conversation: a public chat
	// shows its agents' replies as they are written, never the text a
	// classifier, an extractor or an output parser's repair attempt
	// generates on the way. Resolved once, where the document is, so the
	// boundary filters on node IDs and needs to know no node type. Not part
	// of the catalogue document because it is a Go function, like BindWhen.
	StreamNodes func(document workflow.Document) []string `json:"-"`
	// Endpoint marks a trigger served as a tenant API endpoint — at
	// /endpoints/<handle>/<version>/<path> with its path matched as a pattern —
	// rather than at an opaque /webhook/<route>. It is not part of the
	// catalogue document: the editor reads the node's own parameters.
	Endpoint *EndpointDeclaration `json:"-"`
}

// EndpointDeclaration says how an API endpoint's path pattern is read from its
// node's parameters. The method comes from MethodParameter like any webhook.
type EndpointDeclaration struct {
	// Pattern parses the node's version and path into the pattern it is
	// served on. It is the same function the node's validator uses, so a
	// pattern the editor accepted is the one the router serves.
	Pattern func(parameters map[string]any) (apiroute.Pattern, error)
}

// Source says where a registry entry came from.
type Source string

const (
	// SourceBuiltin is a node compiled into this binary.
	SourceBuiltin Source = "builtin"
	// SourcePack is a node from a generated or installed node pack.
	SourcePack Source = "pack"
	// SourceSidecar is a node whose implementation runs outside this process.
	SourceSidecar Source = "sidecar"
)

// BuiltinPrefix is the namespace only built-in registration may claim.
//
// A pack registering into it could shadow — or be mistaken for — a node this
// project ships, which is a supply-chain problem rather than a naming one.
const BuiltinPrefix = "kilasflow."

// CredentialRequirement is one credential type a node can use.
type CredentialRequirement struct {
	// Type is the credential type ID.
	Type string `json:"type"`
	// Required marks a credential the node cannot run without.
	Required bool `json:"required,omitempty"`
	// VisibleWhen shows this requirement only for some parameter values, so a
	// node offering several auth modes asks for the credential the chosen mode
	// actually needs.
	VisibleWhen []propertypkg.VisibilityCondition `json:"visibleWhen,omitempty"`
	// OnlyWhenFixed asks for the credential only while every parameter
	// VisibleWhen reads is a fixed value. An expression there satisfies every
	// rule, so without this a node whose choice is computed is asked for the
	// credential of each choice. Its Validate then says what it needs instead.
	OnlyWhenFixed bool `json:"-"`
	// StandIn is a credential type that, attached in place of this one, still
	// lets the node run; see workflow.NodeDefinition.CredentialStandIns.
	StandIn string `json:"-"`
}

// CredentialTypeParameter is a parameter naming a credential type the node
// accepts; see Definition.CredentialTypeParameter.
type CredentialTypeParameter struct {
	// Parameter is the key of the parameter whose value is the type ID.
	Parameter string `json:"parameter"`
	// VisibleWhen limits when the parameter's type is offered, by the same
	// rule a CredentialRequirement's VisibleWhen follows.
	VisibleWhen []propertypkg.VisibilityCondition `json:"visibleWhen,omitempty"`
}

// NodeGroup is a behavioural classification. The set is closed: a definition
// declaring anything else is refused at registration, so a typo cannot quietly
// produce a node the picker files nowhere.
type NodeGroup string

const (
	// GroupTrigger starts a workflow.
	GroupTrigger NodeGroup = "trigger"
	// GroupInput brings data in.
	GroupInput NodeGroup = "input"
	// GroupOutput sends data out.
	GroupOutput NodeGroup = "output"
	// GroupTransform reshapes data without leaving the instance.
	GroupTransform NodeGroup = "transform"
	// GroupSchedule runs on a timer.
	GroupSchedule NodeGroup = "schedule"
	// GroupOrganization annotates the canvas and never executes.
	GroupOrganization NodeGroup = "organization"
)

// KnownGroups is the closed set, in a stable order for documentation.
func KnownGroups() []NodeGroup {
	return []NodeGroup{
		GroupTrigger, GroupInput, GroupOutput,
		GroupTransform, GroupSchedule, GroupOrganization,
	}
}

// BuiltinIconPrefix marks an icon the client already ships.
//
// Icons take two forms, discriminated by prefix. `builtin:<name>` names a glyph
// the SPA already imports, which keeps first-party nodes shipping no new bytes;
// anything else is a path the server answers with the node's own artwork, which
// is what a generated pack needs to bring its own. Choosing only one form would
// either force an asset pipeline for glyphs that already exist as components,
// or leave a generated pack with no way to ship artwork at all.
const BuiltinIconPrefix = "builtin:"

// NodeIcon names a node's glyph per theme. Both variants are optional; a node
// that sets only Light uses it in both.
type NodeIcon struct {
	Light string `json:"light,omitempty"`
	Dark  string `json:"dark,omitempty"`
}

// SubtitleRoot is the only root a subtitle template may use.
//
// A subtitle is rendered by the editor against parameters that have not been
// saved, so the server cannot evaluate it and it cannot read run-time data. It
// is a template over the node's own parameters and nothing else — restricting
// it here is what stops it becoming a second expression dialect with its own
// grammar and its own surprises.
const SubtitleRoot = "$parameter"

// NodeCodex is the picker's metadata: how a node is filed and found.
type NodeCodex struct {
	// Categories are the top-level sections a node appears under.
	Categories []string `json:"categories,omitempty"`
	// Subcategories group within a category, keyed by category name.
	Subcategories map[string][]string `json:"subcategories,omitempty"`
	// Aliases are extra search terms, so a node is found by the name its users
	// call it rather than only the one it is registered under.
	Aliases []string `json:"aliases,omitempty"`
}

// Registry is the single process-local catalogue of node definitions. It is
// assembled at startup and is read-only once the server begins handling work.
type Registry struct {
	definitions map[definitionKey]Definition
	// versions lists the registered versions of each type, newest first, so
	// picking one does not walk the whole catalogue.
	versions map[string][]workflow.TypeVersion
	// compiled holds the workflow.NodeDefinition of each definition a compile
	// has asked for, by definitionKey; see Lookup.
	compiled sync.Map
	// scopes indexes the tenants each scoped node type is visible to. It is
	// created on the first write, so a registry that scopes nothing — the
	// default — carries no map, and the lookup path pays one length check.
	scopes map[string]map[string]struct{}
	// availability is the built-in allow and deny state (availability.go). Nil
	// when no rule and no per-tenant source is configured, which is the default.
	availability *availability
	// home is the server's own workspace and homeOnly the types that are its
	// alone; see home.go.
	home     string
	homeOnly map[string]struct{}
	// trials are the types that are being tried out, and whether this server's
	// operator switched each on.
	trials map[string]bool
}

type definitionKey struct {
	nodeType string
	version  workflow.TypeVersion
}

var _ workflow.TypeCatalog = (*Registry)(nil)

// NewRegistry creates an empty registry. Callers register all built-ins during
// composition before sharing it with API, compiler, and runtime services.
func NewRegistry() *Registry {
	return &Registry{
		definitions: make(map[definitionKey]Definition),
		versions:    make(map[string][]workflow.TypeVersion),
	}
}

// Register adds one immutable node definition. A type/version pair can never
// be replaced at runtime, which keeps compiled graphs and client metadata
// deterministic for the life of a process.
// Register adds a built-in definition.
//
// Built-ins register first and always win a collision, which is what makes the
// catalogue independent of load order — a catalogue that depended on it would
// change when a directory listing did.
func (registry *Registry) Register(definition Definition) error {
	return registry.register(definition, SourceBuiltin)
}

// RegisterFrom adds a definition from a pack or a sidecar.
//
// A separate entry point rather than a field on the definition: the source is a
// property of how something was registered, and a pack able to declare itself
// built-in would claim the built-in namespace and win every precedence contest.
func (registry *Registry) RegisterFrom(source Source, definition Definition) error {
	switch source {
	case SourcePack, SourceSidecar:
	case SourceBuiltin:
		return fmt.Errorf("only built-in registration may claim source %q", SourceBuiltin)
	default:
		return fmt.Errorf("node source %q is not supported", source)
	}
	return registry.register(definition, source)
}

func (registry *Registry) register(definition Definition, source Source) error {
	if registry == nil {
		return fmt.Errorf("node registry is required")
	}
	// Set here, never read from the definition.
	definition.Source = source
	definition.PortsFromParameters = definition.PortsFor != nil
	// The picker's search terms come from the catalogue's own table, whatever
	// registered the definition; see catalogueAliases.
	definition = withCatalogueAliases(definition)
	definition = withOldResults(definition)

	if source != SourceBuiltin && strings.HasPrefix(definition.Type, BuiltinPrefix) {
		return fmt.Errorf("node type %q claims the reserved %q namespace, which only built-in nodes may use", definition.Type, BuiltinPrefix)
	}
	if err := validateDefinition(definition); err != nil {
		return err
	}
	for _, icon := range []*IconAsset{definition.IconLight, definition.IconDark} {
		if err := ValidateIcon(icon); err != nil {
			return fmt.Errorf("node definition %q: %w", definition.Type, err)
		}
	}
	tenants, err := normaliseTenants(definition.VisibleTo)
	if err != nil {
		return fmt.Errorf("node definition %q: visibleTo: %w", definition.Type, err)
	}
	// The engine names some built-ins (the sub-workflow and error triggers), so
	// hiding one from a tenant would break that tenant's runs from the inside.
	if source == SourceBuiltin && len(tenants) > 0 {
		return fmt.Errorf("node definition %q is built in and cannot be scoped to tenants: built-in nodes are visible to every tenant", definition.Type)
	}
	definition.VisibleTo = tenants
	key := definitionKey{nodeType: definition.Type, version: definition.Version}
	if existing, exists := registry.definitions[key]; exists {
		// Refused rather than silently replaced, and naming both sources: a
		// pack quietly shadowing a built-in is a supply-chain problem, and
		// "last wins" would make the catalogue depend on load order.
		return fmt.Errorf("node type %q version %s is already registered by a %s node; the %s registration was refused",
			definition.Type, definition.Version, existing.Source, source)
	}
	if err := registry.checkScopeAgrees(definition.Type, definition.Version, tenants); err != nil {
		return err
	}
	if err := registry.checkToolFormScope(definition.Type, definition.ToolFormOf, tenants); err != nil {
		return err
	}
	registry.definitions[key] = cloneDefinition(definition)
	versions := append(registry.versions[definition.Type], definition.Version)
	slices.SortFunc(versions, func(left, right workflow.TypeVersion) int { return right.Compare(left) })
	registry.versions[definition.Type] = versions
	registry.indexScope(definition.Type, tenants)
	if read := readTexts(definition); read != nil {
		workflow.NoteTextReader(definition.Type, definition.Version, func(parameters map[string]any) bool {
			_, holdsText := read(parameters)
			return holdsText
		})
	}
	if definition.HomeOnly {
		if registry.homeOnly == nil {
			registry.homeOnly = map[string]struct{}{}
		}
		registry.homeOnly[definition.Type] = struct{}{}
	}
	if definition.Trial {
		if registry.trials == nil {
			registry.trials = map[string]bool{}
		}
		if _, known := registry.trials[definition.Type]; !known {
			registry.trials[definition.Type] = false
		}
	}
	return nil
}

// Get returns presentation and editor metadata for one exact node version.
func (registry *Registry) Get(nodeType string, version workflow.TypeVersion) (Definition, bool) {
	if registry == nil {
		return Definition{}, false
	}
	definition, found := registry.definitions[definitionKey{nodeType: nodeType, version: version}]
	return cloneDefinition(definition), found
}

// LifecycleIDs lists every webhook lifecycle a registered node declares, so
// composition can prove each one is bound before the server starts.
//
// Discovering a missing binding at the first activation would mean a workflow
// that saves, activates, and silently never registers with its remote service —
// which is the exact failure this ticket exists to remove, reintroduced one
// level up.
func (registry *Registry) LifecycleIDs() []string {
	if registry == nil {
		return nil
	}
	seen := map[string]struct{}{}
	ids := make([]string, 0)
	for _, definition := range registry.definitions {
		if definition.LifecycleID == "" {
			continue
		}
		if _, already := seen[definition.LifecycleID]; already {
			continue
		}
		seen[definition.LifecycleID] = struct{}{}
		ids = append(ids, definition.LifecycleID)
	}
	sort.Strings(ids)
	return ids
}

// Resolve picks the definition a document's requested version should run
// against.
//
// The rule is: the highest registered version that is less than or equal to the
// one asked for; and when nothing is asked for, the highest registered version
// there is. It fails when every registered version is higher than the request.
//
// That is how n8n treats an older workflow against a newer node, and the
// direction matters. Resolving upward would silently run a workflow written for
// version 2 against version 3's parameter shape, which is a behaviour change
// disguised as a lookup. Resolving downward can only ever give a workflow the
// shape it was written for or an older one, and failing outright when even the
// oldest registered version is newer says plainly that this installation cannot
// run this workflow rather than guessing.
//
// It is also what lets an import preserve n8n's own typeVersion. A node
// imported as Set 3.4 keeps that version in the document even while only
// version 1 is registered, so it resolves to 1 today and lands on the right
// shape the moment a 3.4 is registered — without rewriting the document.
func (registry *Registry) Resolve(nodeType string, version workflow.TypeVersion) (Definition, bool) {
	key, found := registry.choose(nodeType, version)
	if !found {
		return Definition{}, false
	}
	return cloneDefinition(registry.definitions[key]), true
}

// choose is the rule Resolve and Lookup share: the newest registered version
// that is not newer than the one asked for, or the newest of all for a document
// that names none.
func (registry *Registry) choose(nodeType string, version workflow.TypeVersion) (definitionKey, bool) {
	if registry == nil {
		return definitionKey{}, false
	}
	for _, candidate := range registry.versions[nodeType] {
		if version.IsZero() || candidate.Compare(version) <= 0 {
			return definitionKey{nodeType: nodeType, version: candidate}, true
		}
	}
	return definitionKey{}, false
}

// List returns every definition in stable type/version order.
func (registry *Registry) List() []Definition {
	if registry == nil {
		return []Definition{}
	}
	definitions := make([]Definition, 0, len(registry.definitions))
	for _, definition := range registry.definitions {
		definitions = append(definitions, cloneDefinition(definition))
	}
	sort.Slice(definitions, func(left, right int) bool {
		if definitions[left].Type != definitions[right].Type {
			return definitions[left].Type < definitions[right].Type
		}
		return definitions[left].Version.Compare(definitions[right].Version) < 0
	})
	return definitions
}

// Lookup implements workflow.Catalog for graph compilation.
//
// Every caller asking for one definition gets the same answer, slices and
// callbacks included, so nobody may write into it. A compiled workflow is kept
// between runs with one of these in each of its steps, and a copy per step was
// most of what a server with many active workflows held in memory. The answer
// is built once and never dropped: a registered definition is not replaced, and
// the one thing that changes later, which tenants see it, is not in here.
func (registry *Registry) Lookup(nodeType string, version workflow.TypeVersion) (workflow.NodeDefinition, bool) {
	key, found := registry.choose(nodeType, version)
	if !found {
		return workflow.NodeDefinition{}, false
	}
	if known, built := registry.compiled.Load(key); built {
		return *known.(*workflow.NodeDefinition), true
	}
	built := compileDefinition(registry.definitions[key])
	// Two compiles may build it at once; both go on with the one kept.
	kept, _ := registry.compiled.LoadOrStore(key, &built)
	return *kept.(*workflow.NodeDefinition), true
}

// compileDefinition is what the compiler and the engine need of a definition.
// Its callbacks read the definition they are given and never change it.
func compileDefinition(definition Definition) workflow.NodeDefinition {
	return workflow.NodeDefinition{
		Type:             definition.Type,
		Version:          definition.Version,
		LoopEntry:        definition.LoopEntry,
		Transaction:      definition.Transaction,
		ReentryPoint:     definition.ReentryPoint,
		WholeBatch:       definition.WholeBatch,
		WholeBatchFor:    definition.WholeBatchFor,
		ErrorAsMessage:   definition.ErrorAsMessage,
		FailedItemOutput: definition.FailedItemOutput,
		Pauses:           definition.Pauses,
		Harmless:         definition.Harmless,
		AsksFirst:        definition.AsksFirst,
		Answers:          definition.Answers,
		AttachmentRoot:   attachmentRoot(definition),
		// Clipped, so appending to a shared list copies it.
		Inputs:             slices.Clip(slices.Clone(definition.Inputs)),
		Outputs:            slices.Clip(slices.Clone(definition.Outputs)),
		RequiredParameters: slices.Clip(requiredParameters(definition.Parameters)),
		// The compiler asks this per node, so a parameter hidden by that node's
		// own configuration is not demanded of it.
		RequiredFor: func(parameters map[string]any, typeVersion workflow.TypeVersion) []string {
			return visibleRequiredParameters(definition.Parameters, parameters, typeVersion.String())
		},
		// What counts as left empty is one rule, shared with the editor's
		// live check (property.RequiredValueMissing).
		ParameterMissing:    parameterMissing(definition.Parameters),
		ReadTexts:           readTexts(definition),
		UnreadTexts:         unreadTexts(definition),
		PortsFor:            definition.PortsFor,
		RequiredInputsFor:   definition.RequiredInputsFor,
		FailedItemOutputFor: definition.FailedItemOutputFor,
		RequiredCredentials: requiredCredentials(definition),
		// A requirement shown only for some parameter values — the credential
		// of one Authentication choice — is asked of a node only when its
		// configuration shows it.
		RequiredCredentialsFor: func(parameters map[string]any, typeVersion workflow.TypeVersion) []string {
			return visibleRequiredCredentials(definition, parameters, typeVersion.String())
		},
		CredentialStandIns:   credentialStandIns(definition),
		CredentialTypes:      declaredCredentials(definition),
		AcceptsCredential:    definition.AcceptsCredential,
		ExecutorID:           definition.ExecutorID,
		Validate:             definition.Validate,
		ValidateNew:          definition.ValidateNew,
		WebhookPathParameter: webhookPathParameter(definition),
		ParameterLabel: func(parameters map[string]any, typeVersion workflow.TypeVersion, path []any) string {
			return propertypkg.ParameterLabel(definition.Parameters, parameters, typeVersion.String(), path)
		},
	}
}

// attachmentRoot reports a trigger whose inputs all take attachments, which
// the compiler counts as a root; see workflow.NodeDefinition.AttachmentRoot.
//
// A trigger that declares no static inputs at all qualifies too. Its ports are
// what PortsFor makes of its parameters, and a Chat Trigger that loads earlier
// messages from a memory takes one there: read from the static list alone, the
// mark was missing exactly when that input appeared, and the workflow lost the
// only node it could start from. A trigger with no inputs is a root whatever
// the mark says (see workflow's isRoot), so the mark changes nothing for it
// until its configuration gives it an attachment input.
func attachmentRoot(definition Definition) bool {
	if !slices.Contains(definition.Group, GroupTrigger) {
		return false
	}
	for _, port := range definition.Inputs {
		if port.Kind == workflow.ConnectionMain {
			return false
		}
	}
	return true
}

// requiredCredentials lists the credential types a node cannot run without.
func requiredCredentials(definition Definition) []string {
	required := make([]string, 0, len(definition.Credentials))
	for _, declared := range definition.Credentials {
		if declared.Required {
			required = append(required, declared.Type)
		}
	}
	if len(required) == 0 {
		return nil
	}
	return required
}

// credentialStandIns is the StandIn of each credential that names one.
func credentialStandIns(definition Definition) map[string]string {
	var standIns map[string]string
	for _, declared := range definition.Credentials {
		if declared.StandIn == "" {
			continue
		}
		if standIns == nil {
			standIns = map[string]string{}
		}
		standIns[declared.Type] = declared.StandIn
	}
	return standIns
}

// visibleRequiredCredentials lists the required credential types whose
// visibility rule a node's parameters satisfy, read with the parameters'
// declared defaults filled in, as a parameter's rule is.
func visibleRequiredCredentials(definition Definition, parameters map[string]any, typeVersion string) []string {
	parameters = propertypkg.WithDefaults(definition.Parameters, settledChoices(parameters))
	required := make([]string, 0, len(definition.Credentials))
	for _, declared := range definition.Credentials {
		if !declared.Required {
			continue
		}
		if !propertypkg.VisibleProperty(propertypkg.PropertyDefinition{VisibleWhen: declared.VisibleWhen}, parameters, typeVersion) {
			continue
		}
		if declared.OnlyWhenFixed && slices.ContainsFunc(declared.VisibleWhen, func(condition propertypkg.VisibilityCondition) bool {
			return propertypkg.ExpressionMarker(parameters[condition.Key])
		}) {
			continue
		}
		required = append(required, declared.Type)
	}
	if len(required) == 0 {
		return nil
	}
	return required
}

// settledChoices copies parameters the way a node reads a choice: a string is
// trimmed, and one left empty is absent, so the declared default stands in for
// it. Without this an Authentication stored as "" would match neither of a
// node's credential rules, and the node would compile needing no credential
// though it runs with its default one.
func settledChoices(parameters map[string]any) map[string]any {
	settled := make(map[string]any, len(parameters))
	for key, value := range parameters {
		if text, isText := value.(string); isText {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			value = text
		}
		settled[key] = value
	}
	return settled
}

// declaredCredentials lists every credential type a node declares, whatever
// its visibility condition: a requirement hidden by the node's current mode is
// still a type the node knows how to use, and the compiler refuses only a type
// the node never declared at all.
func declaredCredentials(definition Definition) []string {
	if len(definition.Credentials) == 0 {
		return nil
	}
	declared := make([]string, 0, len(definition.Credentials))
	for _, requirement := range definition.Credentials {
		declared = append(declared, requirement.Type)
	}
	return declared
}

func webhookPathParameter(definition Definition) string {
	if definition.Webhook == nil {
		return ""
	}
	return definition.Webhook.PathParameter
}

// HasType implements workflow.TypeCatalog, allowing the compiler to report an
// unknown node version separately from an unknown node type.
func (registry *Registry) HasType(nodeType string) bool {
	return registry != nil && len(registry.versions[nodeType]) > 0
}

// ResolveN8NType finds the definition this installation runs for a community
// n8n node type: the one whose recorded source package and node name pair up
// with the "<package>.<node>" string an n8n workflow references. The highest
// registered version of the matching type wins, mirroring Resolve.
//
// It is the importer's half of community-node resolution (FEAT-mq412g): an
// installed package makes the import runnable without a mapping entry, and a
// missing one is what the placeholder's "install this package" reason names.
// A type this registry has but the caller's tenant may not see is filtered by
// the TenantView wrapper, not here — the registry itself is tenant-blind.
func (registry *Registry) ResolveN8NType(packageName, nodeName string) (Definition, bool) {
	if registry == nil {
		return Definition{}, false
	}
	packageName, nodeName = strings.TrimSpace(packageName), strings.TrimSpace(nodeName)
	if packageName == "" || nodeName == "" {
		return Definition{}, false
	}
	var best Definition
	var chosen bool
	for key, candidate := range registry.definitions {
		if candidate.N8NSource == nil || candidate.N8NSource.Package != packageName || candidate.N8NSource.Node != nodeName {
			continue
		}
		if chosen && best.Version.Compare(key.version) >= 0 {
			continue
		}
		best, chosen = candidate, true
	}
	if !chosen {
		return Definition{}, false
	}
	return cloneDefinition(best), true
}

// N8NIdentity names the community n8n node type ("<package>.<node>") the given
// registered node type was installed from, so an export can write the type the
// workflow came with instead of this server's own. Empty when the type is not
// from a community package at all.
func (registry *Registry) N8NIdentity(nodeType string) (string, string, bool) {
	definition, found := registry.Resolve(nodeType, workflow.TypeVersion{})
	if !found || definition.N8NSource == nil {
		return "", "", false
	}
	return definition.N8NSource.Package, definition.N8NSource.Node, true
}

func validateDefinition(definition Definition) error {
	if definition.Type == "" || definition.Version.IsZero() {
		return fmt.Errorf("node definition type and positive version are required")
	}
	if definition.DisplayName == "" || definition.Category == "" {
		return fmt.Errorf("node definition %q requires display name and category", definition.Type)
	}
	if len(definition.Group) == 0 {
		return fmt.Errorf("node definition %q must declare at least one group", definition.Type)
	}
	for _, group := range definition.Group {
		if !knownGroup(group) {
			return fmt.Errorf("node definition %q declares unknown group %q", definition.Type, group)
		}
	}
	if err := validateSubtitle(definition.Type, definition.Subtitle); err != nil {
		return err
	}
	// The editor makes a link of it, and a javascript: one would run as whoever
	// follows it.
	if address := definition.DocumentationURL; address != "" {
		if parsed, err := url.Parse(address); err != nil || !slices.Contains([]string{"", "http", "https"}, parsed.Scheme) {
			return fmt.Errorf("node definition %q has a documentation URL that is no http or https address", definition.Type)
		}
	}
	if definition.ExecutorID == "" {
		return fmt.Errorf("node definition %q requires executor binding", definition.Type)
	}
	if err := validatePorts(definition.Type, "input", definition.Inputs); err != nil {
		return err
	}
	if err := validatePorts(definition.Type, "output", definition.Outputs); err != nil {
		return err
	}
	if err := validateProperties(definition.Type, "parameter", definition.Parameters); err != nil {
		return err
	}
	if err := validateProperties(definition.Type, "shared setting", definition.SharedSettings); err != nil {
		return err
	}
	return validateGroupsDoNotCollide(definition)
}

// validateGroupsDoNotCollide refuses a key declared in both groups.
//
// validateProperties runs once per group with its own `seen` map, so a node
// declaring `timeoutSeconds` as both a parameter and a shared setting passed
// every check while showing the user two boxes with the same meaning, two
// labels and two different defaults. The two values do not even meet at run
// time — a parameter lands in node.Parameters and a setting in node.Settings,
// so one bounded a statement and the other the whole node, and whichever the
// author edited was the one that did nothing.
//
// Only the top level is compared. A collection's inner field named `value` and
// an outer property named `value` live in different objects and never meet,
// which is the same reason the per-group map is not shared across the
// recursion.
func validateGroupsDoNotCollide(definition Definition) error {
	settings := make(map[string]struct{}, len(definition.SharedSettings))
	for _, setting := range definition.SharedSettings {
		settings[setting.Key] = struct{}{}
	}
	for _, parameter := range definition.Parameters {
		if _, exists := settings[parameter.Key]; exists {
			return fmt.Errorf("node definition %q declares %q as both a parameter and a shared setting; one of them has to be renamed",
				definition.Type, parameter.Key)
		}
	}
	return nil
}

func validatePorts(nodeType, direction string, ports []workflow.Port) error {
	seen := make(map[string]struct{}, len(ports))
	for _, port := range ports {
		if port.Name == "" || !workflow.KnownConnectionKind(port.Kind) {
			return fmt.Errorf("node definition %q has invalid %s port", nodeType, direction)
		}
		if _, exists := seen[port.Name]; exists {
			return fmt.Errorf("node definition %q has duplicate %s port %q", nodeType, direction, port.Name)
		}
		seen[port.Name] = struct{}{}
	}
	return nil
}

// validateProperties checks one level and recurses into nested carriers.
//
// The `seen` map is per level, not shared across the recursion: a collection
// whose inner field is named `value` must not collide with an outer property
// also named `value`, because they live in different objects and never meet.
func validateProperties(nodeType, group string, properties []PropertyDefinition) error {
	seen := make(map[string]struct{}, len(properties))
	for _, declared := range properties {
		if declared.Key == "" || declared.Label == "" || !knownPropertyKind(declared.Kind) {
			return fmt.Errorf("node definition %q has invalid %s metadata", nodeType, group)
		}
		if _, exists := seen[declared.Key]; exists {
			return fmt.Errorf("node definition %q has duplicate %s %q", nodeType, group, declared.Key)
		}
		seen[declared.Key] = struct{}{}

		if err := propertypkg.ValidateLoader(declared.LoadOptions); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateVisibility(declared.DisplayOptions); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateAssignments(declared.Assignments); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateModes(declared.Kind, declared.Modes); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateMapper(declared.Kind, declared.Mapper); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateEditor(declared.Kind, declared.TypeOptions); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateOperations(declared.Kind, declared.TypeOptions); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateFieldNames(declared.Kind, declared.TypeOptions); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := propertypkg.ValidateRepeatedNames(declared.Kind, declared.TypeOptions); err != nil {
			return fmt.Errorf("node definition %q %s %q: %w", nodeType, group, declared.Key, err)
		}
		if err := validateProperties(nodeType, group+"."+declared.Key, declared.Fields); err != nil {
			return err
		}
		groupKeys := make(map[string]struct{}, len(declared.Groups))
		for _, nested := range declared.Groups {
			if nested.Key == "" || nested.Label == "" {
				return fmt.Errorf("node definition %q %s %q has an unnamed group", nodeType, group, declared.Key)
			}
			if _, exists := groupKeys[nested.Key]; exists {
				return fmt.Errorf("node definition %q %s %q has duplicate group %q", nodeType, group, declared.Key, nested.Key)
			}
			groupKeys[nested.Key] = struct{}{}
			if err := validateProperties(nodeType, group+"."+declared.Key+"."+nested.Key, nested.Fields); err != nil {
				return err
			}
		}
	}
	return nil
}

// requiredParameters lists the parameters a document must actually carry.
//
// A property that declares a default is not among them: the default is the
// server's answer for an absent value, so demanding the key as well would
// reject a perfectly valid hand-authored or imported document over a field the
// server already knows how to fill in.
// requiredParameters lists the properties a node cannot run without.
//
// A default normally satisfies a requirement — the node has a usable value
// without the user typing one. Two kinds break that reasoning:
//
// A `notice` holds no value at all. It must never be required, never written
// into a node's stored parameters, and never round-trip into the document,
// where it would fail validation on the next save.
//
// And under MultipleValues the default describes one *element*, so it says
// nothing about whether the list has any elements. A required list with an
// element default is still unsatisfied until the user adds one.
func requiredParameters(properties []PropertyDefinition) []string {
	return visibleRequiredParameters(properties, nil, "")
}

// visibleRequiredParameters lists the properties a node must have *given its
// configuration*.
//
// A hidden property is not required. A node shaped like a real n8n node — where
// chatId is required only when resource is message — would otherwise be
// unactivatable in every other configuration, which is what blocks every
// declarative node pack.
//
// Passing nil parameters evaluates visibility against an empty configuration,
// which is what the static list means: what a fresh node requires.
func visibleRequiredParameters(properties []PropertyDefinition, parameters map[string]any, typeVersion string) []string {
	required := make([]string, 0, len(properties))
	// A rule reading a sibling the node never stored has to see that sibling's
	// declared default, or a field the user is looking at counts as hidden.
	parameters = propertypkg.WithDefaults(properties, parameters)
	for _, declared := range properties {
		if declared.Kind == PropertyNotice {
			continue
		}
		if !declared.Required {
			continue
		}
		if !propertypkg.VisibleProperty(declared, parameters, typeVersion) {
			continue
		}
		repeated := declared.TypeOptions != nil && declared.TypeOptions.MultipleValues
		if declared.Default == nil || repeated {
			required = append(required, declared.Key)
		}
	}
	return required
}

// parameterMissing answers, for one of a definition's parameters, whether a
// stored value leaves it unfilled. A key the definition does not declare is
// missing only when absent, which is all the compiler could say before.
func parameterMissing(properties []PropertyDefinition) func(key string, value any) bool {
	byKey := make(map[string]PropertyDefinition, len(properties))
	for _, declared := range properties {
		byKey[declared.Key] = declared
	}
	return func(key string, value any) bool {
		declared, found := byKey[key]
		if !found {
			return value == nil
		}
		return propertypkg.RequiredValueMissing(declared, value)
	}
}

// missingRequiredParameters lists the parameters a node's configuration asks
// for and leaves unfilled: what the compiler refuses it for. It is the
// composition Lookup hands the compiler (RequiredFor, then ParameterMissing),
// spelled out so the shared fixture can pin it whole.
func missingRequiredParameters(properties []PropertyDefinition, parameters map[string]any, typeVersion string) []string {
	missing := parameterMissing(properties)
	var unfilled []string
	for _, key := range visibleRequiredParameters(properties, parameters, typeVersion) {
		if missing(key, parameters[key]) {
			unfilled = append(unfilled, key)
		}
	}
	return unfilled
}

// cloneDefinition deep-copies everything a caller could mutate.
//
// The registry hands out copies, so a new slice or map that skips this
// reintroduces aliasing between every caller and the registry's own storage —
// silently, and only visible once something mutates what it was given.
func cloneDefinition(definition Definition) Definition {
	definition.Inputs = append([]workflow.Port(nil), definition.Inputs...)
	definition.Outputs = append([]workflow.Port(nil), definition.Outputs...)
	definition.Parameters = cloneProperties(definition.Parameters)
	definition.SharedSettings = cloneProperties(definition.SharedSettings)
	definition.Group = append([]NodeGroup(nil), definition.Group...)
	definition.VisibleTo = append([]string(nil), definition.VisibleTo...)
	definition.Credentials = append([]CredentialRequirement(nil), definition.Credentials...)
	for index := range definition.Credentials {
		definition.Credentials[index].VisibleWhen =
			append([]propertypkg.VisibilityCondition(nil), definition.Credentials[index].VisibleWhen...)
	}
	if definition.CredentialTypeParameter != nil {
		parameter := *definition.CredentialTypeParameter
		parameter.VisibleWhen = append([]propertypkg.VisibilityCondition(nil), parameter.VisibleWhen...)
		definition.CredentialTypeParameter = &parameter
	}
	if definition.Icon != nil {
		icon := *definition.Icon
		definition.Icon = &icon
	}
	definition.IconLight = cloneAsset(definition.IconLight)
	definition.IconDark = cloneAsset(definition.IconDark)
	if definition.Codex != nil {
		codex := NodeCodex{
			Categories: append([]string(nil), definition.Codex.Categories...),
			Aliases:    append([]string(nil), definition.Codex.Aliases...),
		}
		if definition.Codex.Subcategories != nil {
			codex.Subcategories = make(map[string][]string, len(definition.Codex.Subcategories))
			for key, values := range definition.Codex.Subcategories {
				codex.Subcategories[key] = append([]string(nil), values...)
			}
		}
		definition.Codex = &codex
	}
	if definition.HostEvents != nil {
		declaration := *definition.HostEvents
		declaration.Events = append([]string(nil), definition.HostEvents.Events...)
		definition.HostEvents = &declaration
	}
	if definition.EventCatalogue != nil {
		catalogue := make([]EventDefinition, len(definition.EventCatalogue))
		for index, event := range definition.EventCatalogue {
			event.Schema = append(json.RawMessage(nil), event.Schema...)
			event.Sample = append(json.RawMessage(nil), event.Sample...)
			catalogue[index] = event
		}
		definition.EventCatalogue = catalogue
	}
	if definition.N8NSource != nil {
		source := *definition.N8NSource
		definition.N8NSource = &source
	}
	return definition
}

// cloneProperties deep-copies a property tree, nested carriers included.
//
// A nested field that skips this aliases the registry's own storage at depth,
// which is the same bug as before but harder to see: a caller mutating an inner
// collection field would change what every other caller reads.
func cloneLoader(loader *propertypkg.OptionsLoader) *propertypkg.OptionsLoader {
	if loader == nil {
		return nil
	}
	copied := *loader
	copied.DependsOn = append([]string(nil), loader.DependsOn...)
	return &copied
}

func cloneProperties(properties []PropertyDefinition) []PropertyDefinition {
	cloned := make([]PropertyDefinition, len(properties))
	for index, declared := range properties {
		cloned[index] = declared
		cloned[index].Default = cloneValue(declared.Default)
		cloned[index].Initial = cloneValue(declared.Initial)
		cloned[index].Options = append([]PropertyOption(nil), declared.Options...)
		for optionIndex := range cloned[index].Options {
			option := &cloned[index].Options[optionIndex]
			option.VisibleWhen = append([]VisibilityCondition(nil), option.VisibleWhen...)
		}
		cloned[index].VisibleWhen = append([]VisibilityCondition(nil), declared.VisibleWhen...)
		for visibilityIndex := range cloned[index].VisibleWhen {
			cloned[index].VisibleWhen[visibilityIndex].Equals = cloneValue(cloned[index].VisibleWhen[visibilityIndex].Equals)
		}
		cloned[index].Fields = cloneProperties(declared.Fields)
		// Deep, not a slice copy: an assignment's Value can be a map, and a
		// caller mutating one it was handed would reach into the registry's own
		// storage.
		if declared.Assignments != nil {
			assignments := make([]propertypkg.Assignment, len(declared.Assignments))
			for assignmentIndex, assignment := range declared.Assignments {
				assignment.Value = cloneValue(assignment.Value)
				assignments[assignmentIndex] = assignment
			}
			cloned[index].Assignments = assignments
		}
		if declared.LoadOptions != nil {
			cloned[index].LoadOptions = cloneLoader(declared.LoadOptions)
		}
		// A locator's modes carry loaders of their own, so the same deep copy
		// applies: a caller mutating a mode it was handed would otherwise reach
		// into the registry's own storage.
		if declared.Mapper != nil {
			mapper := *declared.Mapper
			mapper.Schema = cloneLoader(declared.Mapper.Schema)
			cloned[index].Mapper = &mapper
		}
		if declared.Modes != nil {
			modes := make([]propertypkg.PropertyMode, len(declared.Modes))
			for modeIndex, mode := range declared.Modes {
				mode.LoadOptions = cloneLoader(mode.LoadOptions)
				modes[modeIndex] = mode
			}
			cloned[index].Modes = modes
		}
		if declared.TypeOptions != nil {
			options := *declared.TypeOptions
			if declared.TypeOptions.MinValue != nil {
				value := *declared.TypeOptions.MinValue
				options.MinValue = &value
			}
			if declared.TypeOptions.MaxValue != nil {
				value := *declared.TypeOptions.MaxValue
				options.MaxValue = &value
			}
			if declared.TypeOptions.NumberPrecision != nil {
				value := *declared.TypeOptions.NumberPrecision
				options.NumberPrecision = &value
			}
			if declared.TypeOptions.Operations != nil {
				options.Operations = append([]string(nil), declared.TypeOptions.Operations...)
			}
			cloned[index].TypeOptions = &options
		}
		if declared.Groups != nil {
			groups := make([]PropertyGroup, len(declared.Groups))
			for groupIndex, group := range declared.Groups {
				groups[groupIndex] = PropertyGroup{
					Key: group.Key, Label: group.Label, Fields: cloneProperties(group.Fields),
				}
			}
			cloned[index].Groups = groups
		}
	}
	return cloned
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, item := range typed {
			cloned[key] = cloneValue(item)
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneValue(item)
		}
		return cloned
	default:
		return value
	}
}

func knownGroup(group NodeGroup) bool {
	for _, known := range KnownGroups() {
		if group == known {
			return true
		}
	}
	return false
}

// validateSubtitle refuses a template that reads anything but the node's own
// parameters.
//
// The editor renders a subtitle against parameters the user has not saved, so
// it cannot reach run-time data even in principle. Enforcing that here means a
// definition cannot ship a subtitle the editor will silently fail to render,
// and keeps the dialect from growing into a second expression language.
func validateSubtitle(nodeType, subtitle string) error {
	if strings.TrimSpace(subtitle) == "" {
		return nil
	}
	rest := subtitle
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			return nil
		}
		remainder := rest[start+2:]
		end := strings.Index(remainder, "}}")
		if end < 0 {
			return fmt.Errorf("node definition %q has a subtitle with an unclosed {{", nodeType)
		}
		body := strings.TrimSpace(remainder[:end])
		if !strings.HasPrefix(body, SubtitleRoot+".") {
			return fmt.Errorf("node definition %q subtitle may only read %s.<key>, got %q", nodeType, SubtitleRoot, body)
		}
		if strings.TrimSpace(strings.TrimPrefix(body, SubtitleRoot+".")) == "" {
			return fmt.Errorf("node definition %q subtitle names no parameter", nodeType)
		}
		rest = remainder[end+2:]
	}
}

// The property language lives in its own leaf package so a credential type can
// describe its fields with it too, without either catalogue depending on the
// other. These aliases keep every existing call site — and every generated
// client field name — exactly as it was.
type (
	PropertyKind       = propertypkg.Kind
	PropertyOption     = propertypkg.PropertyOption
	PropertyDefinition = propertypkg.PropertyDefinition
	PropertyGroup      = propertypkg.PropertyGroup
	TypeOptions        = propertypkg.TypeOptions
	// Editor and EditorLanguage are a string field's code-editor request.
	Editor         = propertypkg.Editor
	EditorLanguage = propertypkg.EditorLanguage
	// FieldNames is how many names of fields a string field holds.
	FieldNames          = propertypkg.FieldNames
	VisibilityCondition = propertypkg.VisibilityCondition
	// Visibility is the full display rule — show and hide groups, several
	// accepted values per key.
	Visibility = propertypkg.Visibility
	// Condition is one clause of a Visibility rule.
	Condition = propertypkg.Condition
	// Assignment is one row of an assignmentCollection.
	Assignment = propertypkg.Assignment
	// AssignmentType is the declared type of an assignment's value.
	AssignmentType = propertypkg.AssignmentType
	// PropertyMode is one way a resourceLocator may name its resource.
	PropertyMode = propertypkg.PropertyMode
	// OptionsLoader declares where a property's selectable values come from.
	OptionsLoader = propertypkg.OptionsLoader
	// ResourceMapperDeclaration describes a resourceMapper's schema source.
	ResourceMapperDeclaration = propertypkg.ResourceMapperDeclaration
	// MapperField is one column a resourceMapper may write.
	MapperField = propertypkg.MapperField
)

const (
	PropertyString          = propertypkg.KindString
	PropertyNumber          = propertypkg.KindNumber
	PropertyBoolean         = propertypkg.KindBoolean
	PropertyOptions         = propertypkg.KindOptions
	PropertyMultiOptions    = propertypkg.KindMultiOptions
	PropertyCollection      = propertypkg.KindCollection
	PropertyFixedCollection = propertypkg.KindFixedCollection
	PropertyNotice          = propertypkg.KindNotice
	PropertyJSON            = propertypkg.KindJSON
	PropertyDateTime        = propertypkg.KindDateTime
	PropertyKeyValue        = propertypkg.KindKeyValue
	PropertyConditions      = propertypkg.KindConditions
	PropertyAssignments     = propertypkg.KindAssignmentCollection
	PropertyResourceLocator = propertypkg.KindResourceLocator
	PropertyResourceMapper  = propertypkg.KindResourceMapper
)

// The editors a string field may ask for through its TypeOptions.
const (
	EditorCode               = propertypkg.EditorCode
	EditorColor              = propertypkg.EditorColor
	EditorJSONSchema         = propertypkg.EditorJSONSchema
	EditorLanguageJavaScript = propertypkg.EditorLanguageJavaScript
	EditorLanguageGo         = propertypkg.EditorLanguageGo
	EditorLanguagePython     = propertypkg.EditorLanguagePython
	EditorLanguageJSON       = propertypkg.EditorLanguageJSON
)

// What a string field that holds names of fields asks for.
const (
	FieldNamesOne  = propertypkg.FieldNamesOne
	FieldNamesList = propertypkg.FieldNamesList
)

// KnownPropertyKinds is the closed set, in a stable order.
func KnownPropertyKinds() []PropertyKind { return propertypkg.KnownKinds() }

func knownPropertyKind(kind PropertyKind) bool { return propertypkg.Known(kind) }
