package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Catalog supplies node metadata to the compiler. The later node registry
// implements this interface; workflow itself never depends on that package.
type Catalog interface {
	Lookup(nodeType string, version TypeVersion) (NodeDefinition, bool)
}

// TypeCatalog is an optional extension that lets a registry report an unknown
// version separately from a wholly unknown node type.
type TypeCatalog interface {
	Catalog
	HasType(nodeType string) bool
}

// NodeDefinition is the compiler-facing portion of registered node metadata.
type NodeDefinition struct {
	// Pauses marks a node that may park its run; see validateFastEndpoints.
	Pauses bool
	// Harmless reports whether running a node so configured again, or losing
	// that it ran, changes nothing outside its run. Nil is a node that may do
	// anything, which is what one nobody looked at is.
	Harmless func(parameters map[string]any) bool
	// AsksFirst marks a node that finds out only while it runs whether it is
	// about to have an effect, and calls engine.Request.Effects before it does.
	AsksFirst bool
	// Answers marks a node that answers the caller while the run goes on.
	Answers bool
	Type    string
	Version TypeVersion
	Inputs  []Port
	Outputs []Port
	// RequiredParameters is the static list, kept for a catalogue that does not
	// supply the callback below.
	RequiredParameters []string
	// RequiredFor computes which parameters a *particular* node must have.
	//
	// Required-ness stopped being a static property of the definition the
	// moment visibility became conditional: a node shaped like a real n8n node
	// — where chatId is required only when resource is message — would
	// otherwise be unactivatable in every other configuration. The shape
	// follows Validate, which is a callback for the same reason.
	RequiredFor func(parameters map[string]any, typeVersion TypeVersion) []string
	// ParameterMissing reports whether a stored value leaves one of the
	// required parameters unfilled: blank text, a locator with nothing chosen,
	// an empty list. Nil means only an absent or null value is missing.
	ParameterMissing func(key string, value any) bool
	// ReadTexts reads a text in an on/off or a number setting as the value it says,
	// in a copy, and reports whether there was one. Nil reads none; see ReadTexts
	// of this package.
	ReadTexts func(parameters map[string]any) (map[string]any, bool)
	// UnreadTexts says, for each text in such a setting that is no such value, where
	// it is and what the setting takes.
	UnreadTexts func(parameters map[string]any) []UnreadText
	// PortsFor computes a node's ports from its own configuration.
	//
	// Some nodes' ports are not a property of the type. A Switch has one output
	// per rule the user wrote, and a Merge has as many inputs as it was told to
	// take — declaring a fixed maximum instead would show dead ports on the
	// canvas and refuse to import a workflow with one rule more than the
	// maximum. When set, the result replaces Inputs and Outputs for *this*
	// node, before any connection is resolved against them.
	PortsFor func(parameters map[string]any, typeVersion TypeVersion) (inputs, outputs []Port)
	// RequiredInputsFor names the item inputs a node with several of them
	// cannot run without, by port name.
	//
	// The runner reads it, not the compiler: it decides whether a node some of
	// whose inputs received nothing runs on the others. Nil, or an empty list,
	// is the default — any one input that received items is enough. A fixed
	// rule ignores its arguments; Merge's depends on its mode. It is a
	// callback for the same reason PortsFor is.
	RequiredInputsFor func(parameters map[string]any, typeVersion TypeVersion) []string
	// RequiredCredentials are the credential types the node cannot run without.
	//
	// It is checked here rather than in each node's Validate because a
	// generated pack has no Validate and cannot have one — that is the point of
	// a pack being data. Without this, a node whose whole request is built from
	// a credential compiles, activates, and fails at its first outbound call
	// with an error about a URL rather than about a missing credential.
	RequiredCredentials []string
	// RequiredCredentialsFor narrows RequiredCredentials to the ones a node's
	// own configuration asks for, when a requirement is shown only for some
	// parameter values: a node with an Authentication choice needs the
	// credential of the mode it is set to, not one of every mode. Nil means
	// RequiredCredentials applies as it stands.
	RequiredCredentialsFor func(parameters map[string]any, typeVersion TypeVersion) []string
	// CredentialStandIns names, for a required type, the one that meets the
	// requirement in its place. A node that gains a second way to sign in may
	// find the setting for it in a saved workflow that has always run with the
	// first, and that workflow goes on as it was.
	CredentialStandIns map[string]string
	// CredentialTypes are every credential type the node declares, required or
	// optional. A node may attach nothing else: the runtime resolves whatever
	// is attached and checks it only against the key it sits under, so an
	// undeclared type — an OpenAI key on an HTTP Request node — would sign a
	// request whose URL the editor chose. RequiredCredentials count as declared
	// whether or not they are repeated here.
	CredentialTypes []string
	// AcceptsCredential admits a type CredentialTypes does not list, for a
	// node that names the type it signs with in its own parameters — the HTTP
	// Request node's predefined credential type. It is asked with the node's
	// parameters, so an attachment is accepted only while the node is
	// configured to use exactly that type. Nil admits nothing more.
	AcceptsCredential func(parameters map[string]any, credentialType string) bool
	ExecutorID        string
	Validate          ConfigValidator
	// ValidateNew checks what a version must satisfy to be let in and what a
	// version already in is not held to: Compile and CompileUnpinned run it
	// after Validate, CompileAdmitted does not. It is where a refusal goes that
	// did not exist when some active workflow was activated, and that the node
	// can still run without.
	ValidateNew ConfigValidator
	// ParameterLabel names a place in a node's stored parameters the way the
	// editor labels it — `Fields to Set → x` for the stored path
	// `assignments`, `assignments`, 0, `value` — or "" when it cannot. The
	// compiler does not read it: it is carried so an error about a parameter,
	// at run time or from a dry run, names the field the author sees. Nil
	// names nothing, and the stored path is used.
	ParameterLabel func(parameters map[string]any, typeVersion TypeVersion, path []any) string
	// Withheld names the parameter that keeps the tenant this catalogue was
	// narrowed to from running a node so configured, and says why; both are ""
	// when nothing does. It is how a node the tenant may use is refused in the
	// one configuration it may not: a Sort with a JavaScript comparator, where
	// scripts are off. Nil withholds nothing.
	Withheld func(parameters map[string]any, typeVersion TypeVersion) (key, reason string)
	// WebhookPathParameter is the parameter key holding this trigger's route
	// label, when it declares an inbound webhook.
	//
	// The compiler does not read it. It is here because the n8n adapter has to
	// know that a node it is importing needs a label — n8n mints its own route
	// and carries none — and asking the catalogue is what keeps that from
	// becoming a list of trigger type names in the adapter.
	WebhookPathParameter string
	// LoopEntry marks a node a back edge may legally close onto.
	//
	// It is a property of the definition rather than a node type the compiler
	// knows by name, so a pack-supplied loop node gets the same treatment
	// without the compiler learning a string. A general cycle stays rejected:
	// only an edge whose target is one of these is allowed to point backwards.
	LoopEntry bool
	// Transaction marks a loop entry whose loop runs once, and is saved in its
	// database as a whole or not at all (TransactionSteps).
	Transaction bool
	// ReentryPoint marks a node a back edge may close onto without being a
	// loop entry: it runs again on every arrival, with no state between passes
	// (see node.Definition). A cycle through one is a poll, not a general
	// cycle, so it is accepted like a declared loop.
	ReentryPoint bool
	// WholeBatch marks a node the runner must never split into one-item
	// calls; see node.Definition.
	WholeBatch bool
	// WholeBatchFor is WholeBatch for a node that is so in some configurations
	// only; see node.Definition.
	WholeBatchFor func(parameters map[string]any) bool
	// ErrorAsMessage marks a node whose tolerated failures carry `error` as
	// the message alone; see node.Definition.
	ErrorAsMessage bool
	// FailedItemOutput says where continueRegularOutput sends an item the node
	// failed on; see node.Definition.
	FailedItemOutput string
	// FailedItemOutputFor is FailedItemOutput by the node's parameters.
	FailedItemOutputFor func(parameters map[string]any) string
	// AttachmentRoot marks a trigger whose only inputs take attachments: an
	// MCP Server Trigger takes tools and is still where its runs start. The
	// root rule below reads "no inputs" as "a trigger", which such a node
	// would otherwise fail, leaving its workflow with no root at all.
	AttachmentRoot bool
}

// UnreadText is a text in an on/off or a number setting that counts as not set.
type UnreadText struct {
	Path []any
	// Takes is what the setting takes: "true or false", or "a number".
	Takes string
}

// ConfigValidator validates a node's server-owned configuration during
// compilation, before an execution record can be created.
type ConfigValidator func(Node) error

// Port is a typed input or output exposed by a node definition.
type Port struct {
	// Name is the port's stable identifier, used in a connection endpoint.
	Name string `json:"name"`
	// Kind is the channel this port speaks.
	Kind ConnectionKind `json:"kind"`
	// DisplayName is what the editor labels the port with. Empty falls back to
	// Name, so a port that needs no separate label declares none.
	DisplayName string `json:"displayName,omitempty"`
	// Required marks a port that must be connected for the workflow to run. An
	// agent with no language model cannot do anything, and saying so at compile
	// time beats failing on the first item.
	Required bool `json:"required,omitempty"`
	// MaxConnections bounds how many edges a port accepts. Zero means
	// unbounded, which is what a tool slot needs; one is what a language model
	// slot needs, and without it the compiler would accept three models on one
	// agent.
	MaxConnections int `json:"maxConnections,omitempty"`
	// AllowedNodeTypes, when non-empty, restricts which node types may connect
	// here. Enforced at compile time rather than only in the editor, so an
	// imported document cannot bypass it.
	AllowedNodeTypes []string `json:"allowedNodeTypes,omitempty"`
}

// IR is the internal, validated graph passed to the execution engine. Runtime
// code must execute this representation rather than JSON documents.
type IR struct {
	WorkflowID string
	Name       string
	Nodes      []IRNode
	Edges      []IREdge
	Settings   map[string]any
}

// IRNode is a validated, copied node. It intentionally does not embed Node so
// a later mutation of canonical JSON cannot change a compiled execution plan.
type IRNode struct {
	ID          string
	Name        string
	Type        string
	TypeVersion TypeVersion
	Position    Position
	Parameters  map[string]any
	Credentials map[string]string
	Settings    map[string]any
	// Disabled is the author's switch. The runtime never invokes such a node;
	// it passes its first item input through, and a disabled trigger is never
	// started.
	Disabled bool
	// Pinned is the node's pinned output, from the document's pinData, or nil
	// when none is pinned. The runtime never invokes a pinned node either: it
	// feeds these items as the node's output, which is what n8n's P key
	// promises — the data the author recorded replays instead of the call.
	Pinned     []Item
	Definition NodeDefinition
}

// IREdge is a validated graph edge. SourceOutputIndex resolves a user-facing
// labelled output, such as IF's false port, to item-output semantics.
type IREdge struct {
	ID                string
	Kind              ConnectionKind
	Source            Endpoint
	SourceOutputIndex int
	Target            Endpoint
}

// ErrorCode is stable for REST problem responses and editor field mapping.
type ErrorCode string

const (
	ErrorInvalidTopology  ErrorCode = "workflow.invalid_topology"
	ErrorUnknownNode      ErrorCode = "node.unknown_type"
	ErrorUnknownVersion   ErrorCode = "node.unknown_version"
	ErrorNodeNotAvailable ErrorCode = "node.not_available" // a registered type scoped to other tenants, or a script the tenant may not run; see RestrictedCatalog and NodeDefinition.Withheld
	ErrorUnknownPort      ErrorCode = "port.unknown"
	ErrorIncompatiblePort ErrorCode = "port.incompatible"
	// Named separately from ErrorUnknownPort on purpose: "this port is full",
	// "this port must be connected" and "this port does not exist" are
	// different problems for a user to fix, and one code for all three tells
	// them nothing.
	ErrorPortFull       ErrorCode = "port.full"
	ErrorPortRequired   ErrorCode = "port.required"
	ErrorPortNotAllowed ErrorCode = "port.node_not_allowed"
	ErrorRequiredConfig ErrorCode = "config.required"
	ErrorInvalidConfig  ErrorCode = "config.invalid"
)

// ValidationError identifies one invalid executable concern without leaking
// persistence or implementation details.
type ValidationError struct {
	Code         ErrorCode `json:"code"`
	Path         string    `json:"path"`
	NodeID       string    `json:"nodeId,omitempty"`
	ConnectionID string    `json:"connectionId,omitempty"`
	Message      string    `json:"message"`
}

// ValidationErrors is returned when a draft is structurally readable but not
// executable. Issues are sorted deterministically before it is returned.
type ValidationErrors struct {
	Issues []ValidationError `json:"errors"`
}

func (errors *ValidationErrors) Error() string {
	if len(errors.Issues) == 0 {
		return "workflow validation failed"
	}
	return errors.Issues[0].Message
}

func (errors *ValidationErrors) add(issue ValidationError) {
	errors.Issues = append(errors.Issues, issue)
}

func (errors *ValidationErrors) sort() {
	sort.Slice(errors.Issues, func(i, j int) bool {
		left, right := errors.Issues[i], errors.Issues[j]
		if left.Path != right.Path {
			return left.Path < right.Path
		}
		if left.Code != right.Code {
			return left.Code < right.Code
		}
		return left.Message < right.Message
	})
}

// CompileUnpinned compiles the document as a run that ignores pinned data
// executes it: every node is planned to run and none carries Pinned.
//
// Pinned data is a development aid. Only a manual run replays it; a webhook,
// schedule, poll, host event or sub-workflow run executes the node for real,
// as n8n's production executions do. So such a run, and the activation that
// makes one possible, compile with this: a pinned node gets no exemption from
// the checks a node that runs must pass, and a pin can never stand in for a
// real call in production.
func CompileUnpinned(document Document, catalog Catalog) (IR, error) {
	document.PinData = nil
	return compile(document, catalog, blankIsMissing)
}

// Compile translates a canonical document into IR and performs all registry-
// dependent validation. It never executes the document directly.
//
// It honours the document's pinData, which is what a manual run does; see
// CompileUnpinned for every other run.
//
// Compile and CompileUnpinned are the gate a version passes on its way in
// (validate, activation, a manual run): they count a required parameter left
// blank as missing. A run of a version already let in recompiles it with
// CompileAdmitted instead.
func Compile(document Document, catalog Catalog) (IR, error) {
	return compile(document, catalog, blankIsMissing)
}

// CompileAdmitted compiles a version for a run the server already let in: the
// engine's compile of every run it starts or resumes (webhook, schedule, poll,
// host event, sub-workflow, error workflow, a resumed wait, a manual run it
// dequeues) and the retry of a production run. It honours pinData exactly as
// Compile does; CompileAdmittedUnpinned is its counterpart for CompileUnpinned.
//
// It differs from Compile in two ways. It leaves out a definition's
// ValidateNew, and a required parameter is missing when it is absent or null,
// not when it is blank. Absent or null was the whole rule before blank text,
// an empty locator or an empty list counted as missing, and every version
// activated before then was checked by it. Holding such a version to the
// stricter rule at run time would stop an active workflow on its next webhook
// or schedule over a blank field on a branch that may never run, with nobody
// at the editor to read why. A blank field the node cannot run with still
// fails, as it always did: in the node's own validator, which Compile also
// runs, or in the run itself.
func CompileAdmitted(document Document, catalog Catalog) (IR, error) {
	return compile(document, catalog, absentIsMissing)
}

// CompileAdmittedUnpinned is CompileAdmitted for a run that ignores pinned
// data, as CompileUnpinned is for Compile.
func CompileAdmittedUnpinned(document Document, catalog Catalog) (IR, error) {
	document.PinData = nil
	return compile(document, catalog, absentIsMissing)
}

// StopAt is the step a partial manual run goes up to. Exclusive runs only what
// comes before it.
type StopAt struct {
	NodeID    string
	Exclusive bool
}

// CompileUpTo is Compile for a run that stops at a step. What is wrong with a
// step that run never gets to does not refuse it: the first steps of a workflow
// are tried while the ones after them are still empty, and the data they bring
// is what those are filled in with. A node type this workspace may not use
// refuses it wherever the node is.
func CompileUpTo(document Document, catalog Catalog, stop StopAt) (IR, error) {
	return compileUpTo(document, catalog, blankIsMissing, &stop)
}

// CompileAdmittedUpTo is CompileAdmitted for a run that stops at a step, as
// CompileUpTo is for Compile.
func CompileAdmittedUpTo(document Document, catalog Catalog, stop StopAt) (IR, error) {
	return compileUpTo(document, catalog, absentIsMissing, &stop)
}

// beyond drops the issues of what a run up to stop never gets to. It keeps
// everything that leads to the step, which is at least what the run executes.
func (errors *ValidationErrors) beyond(stop StopAt, document Document, ir IR) {
	sources := make(map[string][]string, len(document.Nodes))
	targets := make(map[string]string, len(document.Connections))
	for _, connection := range document.Connections {
		targets[connection.ID] = connection.Target.NodeID
		if stop.Exclusive && connection.Target.NodeID == stop.NodeID && connection.Kind != ConnectionMain {
			continue // its model and its tools are part of running it
		}
		sources[connection.Target.NodeID] = append(sources[connection.Target.NodeID], connection.Source.NodeID)
	}
	transactions := TransactionSteps(ir)
	needed := map[string]bool{}
	for queue := []string{stop.NodeID}; len(queue) > 0; {
		current := queue[0]
		queue = queue[1:]
		if needed[current] {
			continue
		}
		needed[current] = true
		queue = append(queue, sources[current]...)
		for step := range transactions[current] {
			queue = append(queue, step)
		}
	}
	kept := errors.Issues[:0]
	for _, issue := range errors.Issues {
		switch target := targets[issue.ConnectionID]; {
		case issue.Code == ErrorNodeNotAvailable:
		case target != "" && !needed[target]:
			continue
		case target != "":
		case issue.Code == ErrorUnknownNode || issue.Code == ErrorUnknownVersion:
			if !needed[issue.NodeID] {
				continue
			}
		case issue.NodeID != "" && (!needed[issue.NodeID] || stop.Exclusive && issue.NodeID == stop.NodeID):
			continue
		}
		kept = append(kept, issue)
	}
	errors.Issues = kept
}

// requiredRule is what a compile counts as a required parameter left unfilled.
type requiredRule int

const (
	// blankIsMissing asks the definition (NodeDefinition.ParameterMissing):
	// absent, null, blank text, an empty expression, an empty locator or list.
	blankIsMissing requiredRule = iota
	// absentIsMissing counts only an absent or null value; see CompileAdmitted.
	absentIsMissing
)

func compile(document Document, catalog Catalog, rule requiredRule) (IR, error) {
	return compileUpTo(document, catalog, rule, nil)
}

func compileUpTo(document Document, catalog Catalog, rule requiredRule, stop *StopAt) (IR, error) {
	if err := ValidateDraft(document); err != nil {
		return IR{}, err
	}
	document = ReadTexts(document, catalog)

	issues := &ValidationErrors{}
	if err := validateDocumentTimezone(document.Settings); err != nil {
		issues.add(ValidationError{
			Code:    ErrorInvalidConfig,
			Path:    "/settings/timezone",
			Message: err.Error(),
		})
	}
	// The save settings decide what happens to a run after it ends, so a typo
	// in one is refused here, before activation, rather than read at run time
	// as "keep everything" (see ExecutionSavingProblems).
	for _, issue := range ExecutionSavingProblems(document.Settings) {
		issues.add(issue)
	}
	if len(document.Nodes) == 0 {
		issues.add(ValidationError{
			Code:    ErrorInvalidTopology,
			Path:    "/nodes",
			Message: "workflow graph must contain at least one node",
		})
	}
	definitions := make(map[string]NodeDefinition, len(document.Nodes))
	nodes := make(map[string]Node, len(document.Nodes))
	// refused records the nodes whose type the catalogue would not resolve, so
	// the connection pass can leave their wires to the issue that explains
	// them.
	refused := make(map[string]bool, len(document.Nodes))
	// pinnedByName resolves the document's pinData once, by the node name it
	// is keyed by.
	pinnedByName := document.PinData
	ir := IR{
		WorkflowID: document.ID,
		Name:       document.Name,
		Nodes:      make([]IRNode, 0, len(document.Nodes)),
		Edges:      make([]IREdge, 0, len(document.Connections)),
		Settings:   cloneAnyMap(document.Settings),
	}
	type edgeKey struct {
		kind                   ConnectionKind
		sourceNode, sourcePort string
		targetNode, targetPort string
	}
	edgeKeys := make(map[edgeKey]struct{}, len(document.Connections))

	for index, node := range document.Nodes {
		definition, found := resolveDefinition(catalog, node)
		if !found {
			code := ErrorUnknownNode
			message := fmt.Sprintf("node type %q version %s is not registered", node.Type, node.TypeVersion)
			// Restricted is asked first: a type withheld from this tenant is not
			// visible to it, so HasType is false for it and would otherwise
			// report it as simply unregistered. The message says nothing about
			// which tenants the type is scoped to.
			if restricted, known := catalog.(RestrictedCatalog); known && restricted.Restricted(node.Type) {
				code = ErrorNodeNotAvailable
				message = fmt.Sprintf("node type %q is not available to this workspace", node.Type)
			} else if typedCatalog, known := catalog.(TypeCatalog); known && typedCatalog.HasType(node.Type) {
				code = ErrorUnknownVersion
				message = fmt.Sprintf("node type %q does not support version %s", node.Type, node.TypeVersion)
			}
			issues.add(ValidationError{
				Code: code, Path: fmt.Sprintf("/nodes/%d/type", index), NodeID: node.ID,
				Message: message,
			})
			refused[node.ID] = true
			continue
		}
		definitions[node.ID] = definition
		nodes[node.ID] = node
		pinned := pinnedItems(pinnedByName, node)
		ir.Nodes = append(ir.Nodes, IRNode{
			ID:          node.ID,
			Name:        node.Name,
			Type:        node.Type,
			TypeVersion: definition.Version,
			Position:    node.Position,
			Parameters:  cloneAnyMap(node.Parameters),
			Credentials: cloneStringMap(node.Credentials),
			Settings:    cloneAnyMap(node.Settings),
			Disabled:    node.Disabled,
			Pinned:      pinned,
			Definition:  cloneNodeDefinition(definition),
		})
		// Asked before the disabled check, as a type the tenant may not use is
		// refused on a disabled node too.
		if definition.Withheld != nil {
			if key, reason := definition.Withheld(node.Parameters, node.TypeVersion); key != "" {
				issues.add(ValidationError{
					Code: ErrorNodeNotAvailable, Path: fmt.Sprintf("/nodes/%d/parameters/%s", index, key), NodeID: node.ID,
					Message: reason,
				})
				continue
			}
		}
		// A disabled node is never invoked, so what it would need in order to
		// run is not a reason to refuse the workflow: n8n imports routinely
		// carry a switched-off Gmail or HTTP node whose credential is long
		// gone, and refusing those would make the workflow unactivatable.
		// A pinned node never runs either — its pinned items are its output —
		// so the same holds for it.
		if node.Disabled || pinned != nil {
			continue
		}
		required := definition.RequiredParameters
		if definition.RequiredFor != nil {
			// Only the parameters this node's configuration actually shows.
			required = definition.RequiredFor(node.Parameters, node.TypeVersion)
		}
		var missing []string
		for _, key := range required {
			if parameterMissing(definition, rule, key, node.Parameters[key]) {
				missing = append(missing, key)
			}
		}
		// The node's own validator often checks the same field again ("url is
		// required"). Reported beside this one, the same fact read twice; so
		// a validator sentence that only restates a missing field becomes
		// that field's issue, which keeps the validator's wording (often a
		// reason) and the field's path, and the validator issue is dropped.
		var invalid error
		if definition.Validate != nil {
			invalid = definition.Validate(node)
		}
		if invalid == nil && rule == blankIsMissing && definition.ValidateNew != nil {
			invalid = definition.ValidateNew(node)
		}
		restated := restatedRequirement(invalid, missing)
		for _, key := range missing {
			message := fmt.Sprintf("node %q: %s is required", node.ID, key)
			if key == restated {
				message = fmt.Sprintf("node %q: %v", node.ID, invalid)
			}
			issues.add(ValidationError{
				Code: ErrorRequiredConfig, Path: fmt.Sprintf("/nodes/%d/parameters/%s", index, key), NodeID: node.ID,
				Message: message,
			})
		}
		requiredCredentials := definition.RequiredCredentials
		if definition.RequiredCredentialsFor != nil {
			requiredCredentials = definition.RequiredCredentialsFor(node.Parameters, node.TypeVersion)
		}
		for _, credentialType := range requiredCredentials {
			if strings.TrimSpace(node.Credentials[credentialType]) == "" &&
				strings.TrimSpace(node.Credentials[definition.CredentialStandIns[credentialType]]) == "" {
				issues.add(ValidationError{
					Code: ErrorRequiredConfig, Path: fmt.Sprintf("/nodes/%d/credentials/%s", index, credentialType),
					NodeID:  node.ID,
					Message: fmt.Sprintf("node %q requires a %s credential", node.ID, credentialType),
				})
			}
		}
		for _, issue := range undeclaredCredentials(index, node, definition) {
			issues.add(issue)
		}
		if invalid != nil && restated == "" {
			issues.add(ValidationError{
				Code: ErrorInvalidConfig, Path: fmt.Sprintf("/nodes/%d/parameters", index), NodeID: node.ID,
				Message: fmt.Sprintf("node %q configuration is invalid: %v", node.ID, invalid),
			})
		}
		// Shared settings are static, so checking them here gives the editor an
		// error before activation rather than a failure part-way through a run.
		for _, err := range validateSharedSettings(node.Settings) {
			issues.add(ValidationError{
				Code: ErrorInvalidConfig, Path: fmt.Sprintf("/nodes/%d/settings", index), NodeID: node.ID,
				Message: fmt.Sprintf("node %q setting is invalid: %v", node.ID, err),
			})
		}
	}

	for index, connection := range document.Connections {
		edge, targetPort, fault := resolveEdge(connection, nodes, definitions)
		switch fault {
		case edgeUnknownNode:
			// A node whose type was refused already carries the issue that
			// explains it — "not available to this workspace" is the sentence
			// the author has to read. This one sorts before it (connections
			// come first) and would be read instead, sending them hunting for a
			// wiring mistake: the endpoints ARE registered, it is the tenant
			// that may not use one of them.
			if refused[connection.Source.NodeID] || refused[connection.Target.NodeID] {
				continue
			}
			issues.add(ValidationError{
				Code: ErrorInvalidTopology, Path: fmt.Sprintf("/connections/%d", index), ConnectionID: connection.ID,
				Message: "connection must reference registered source and target nodes" + missingEnds(connection, nodes),
			})
			continue
		case edgeUnknownPort:
			message, nodeID := "connection must reference declared source and target ports"+missingPorts(connection, nodes, definitions), ""
			if target, undeclared := rerankerWithoutInput(connection, nodes, definitions); undeclared {
				nodeID = target.ID
				// A store has a Reranker input only while Rerank Results is
				// on in a searching mode, so a wire left after it was turned
				// off (or set by an expression) lands on a port that is not
				// there. Say which store and what to do about it.
				message = fmt.Sprintf("node %q has no Reranker input: turn on Rerank results on %q (in Get many, Retrieve or Retrieve as tool mode) or remove the reranker connection",
					target.ID, nodeLabel(target))
			}
			issues.add(ValidationError{
				Code: ErrorUnknownPort, Path: fmt.Sprintf("/connections/%d", index), ConnectionID: connection.ID,
				NodeID: nodeID, Message: message,
			})
			continue
		case edgeIncompatibleKind:
			issues.add(ValidationError{
				Code: ErrorIncompatiblePort, Path: fmt.Sprintf("/connections/%d/kind", index), ConnectionID: connection.ID,
				Message: "connection kind must match both endpoint ports" + kindsOfPorts(connection, definitions),
			})
			continue
		case edgeNodeNotAllowed:
			issues.add(ValidationError{
				Code: ErrorPortNotAllowed, Path: fmt.Sprintf("/connections/%d", index), ConnectionID: connection.ID,
				Message: fmt.Sprintf("port %q does not accept a connection from node type %q",
					targetPort.Name, nodes[connection.Source.NodeID].Type),
			})
			continue
		}
		key := edgeKey{
			kind:       connection.Kind,
			sourceNode: connection.Source.NodeID,
			sourcePort: connection.Source.Port,
			targetNode: connection.Target.NodeID,
			targetPort: connection.Target.Port,
		}
		if _, duplicate := edgeKeys[key]; duplicate {
			issues.add(ValidationError{
				Code: ErrorInvalidTopology, Path: fmt.Sprintf("/connections/%d", index), ConnectionID: connection.ID,
				Message: "workflow graph must not contain duplicate connections",
			})
			continue
		}
		edgeKeys[key] = struct{}{}

		ir.Edges = append(ir.Edges, edge)
	}

	if stop != nil {
		issues.beyond(*stop, document, ir)
	}
	if len(issues.Issues) == 0 {
		// The disabled nodes no root reaches never run, so the graph rules
		// below — a loop, a missing input, a port's limits, a tool name —
		// leave them out.
		stranded := ir.Stranded()
		// Only whether there is a cycle matters here, so no node order is
		// given; IllegalCycles is what names them.
		if len(illegalCycles(nil, withoutStranded(ir.Edges, stranded), definitions)) > 0 {
			issues.add(ValidationError{
				Code:    ErrorInvalidTopology,
				Path:    "/connections",
				Message: "workflow graph must not contain a cycle, except a loop that closes onto a Loop Over Items node, passes through a Wait, or goes through a branch that can leave it, with no Merge on it",
			})
		}
		validateExecutableTopology(ir, stranded, issues)
		validateChatTriggerUniqueness(ir, issues)
		validateEndpointStreamNodes(ir, issues)
		validateFastEndpoints(ir, definitions, issues)
		validateTransactions(ir, definitions, issues)
		validatePortCardinality(ir, stranded, issues)
		validateAgentToolNames(ir, stranded, issues)
		if stop != nil {
			issues.beyond(*stop, document, ir)
		}
	}

	if len(issues.Issues) > 0 {
		issues.sort()
		return IR{}, issues
	}

	return ir, nil
}

// validateExecutableTopology rejects drafts that can be saved but cannot be
// run by the native graph engine. A runnable graph has one trigger-like root
// (a registered node with no declared inputs), every non-root node receives
// data on each declared input port, and every node is reachable from that
// root: a node with no inputs that begins item flow.
// producesItems reports whether a node emits on the item channel, which is
// what separates a trigger from a configuration provider.
// isAnnotation reports a node that declares no ports in either direction. Such
// a node cannot be connected to anything, so it neither begins a run nor
// belongs to one; it is drawn on the canvas and otherwise ignored.
func isAnnotation(definition NodeDefinition) bool {
	return len(definition.Inputs) == 0 && len(definition.Outputs) == 0
}

func producesItems(ports []Port) bool {
	for _, port := range ports {
		if port.Kind == ConnectionMain {
			return true
		}
	}
	return false
}

// chatTriggerNodeType is the editor chat start. The compiler, not the node's
// own Validate, refuses a second copy: Validate sees one node, and n8n's
// maxNodes: 1 is a graph rule.
const chatTriggerNodeType = "kilasflow.chatTrigger"

func validateChatTriggerUniqueness(ir IR, issues *ValidationErrors) {
	seen := 0
	for index, node := range ir.Nodes {
		if node.Type != chatTriggerNodeType {
			continue
		}
		seen++
		if seen < 2 {
			continue
		}
		issues.add(ValidationError{
			Code: ErrorInvalidTopology, Path: fmt.Sprintf("/nodes/%d", index), NodeID: node.ID,
			Message: "a workflow may contain only one When chat message received node",
		})
	}
}

func validateExecutableTopology(ir IR, stranded map[string]bool, issues *ValidationErrors) {
	incoming := make(map[string]map[string]int, len(ir.Nodes))
	attaches := make(map[string]bool)
	sendsItems := make(map[string]bool)
	for _, edge := range ir.Edges {
		if incoming[edge.Target.NodeID] == nil {
			incoming[edge.Target.NodeID] = make(map[string]int)
		}
		incoming[edge.Target.NodeID][edge.Target.Port]++
		if edge.Kind == ConnectionMain {
			sendsItems[edge.Source.NodeID] = true
		} else {
			attaches[edge.Source.NodeID] = true
		}
	}

	roots := 0
	for index, node := range ir.Nodes {
		if len(node.Definition.Inputs) == 0 {
			if len(incoming[node.ID]) > 0 {
				issues.add(ValidationError{
					Code: ErrorInvalidTopology, Path: fmt.Sprintf("/nodes/%d", index), NodeID: node.ID,
					Message: "workflow trigger must not have incoming connections",
				})
			}
		}
		// A node with no inputs is a trigger only if it starts item flow.
		// A chat model, a memory, or a tool also has no inputs, but it
		// supplies configuration to the node it attaches to rather than
		// beginning a run — counting one as a trigger would make every
		// agent graph look like it had several roots.
		if isRoot(node.Definition) {
			roots++
		}
		if len(node.Definition.Inputs) == 0 {
			continue
		}
		// A disabled node no root reaches never runs, so the input it would
		// need in order to run is not a reason to refuse the workflow.
		if stranded[node.ID] {
			continue
		}
		// A node that can be a step or an attachment, such as Embeddings, is
		// an attachment when it is wired only as one: it configures the node
		// it is connected to and takes no items.
		if attaches[node.ID] && !sendsItems[node.ID] && producesItems(node.Definition.Outputs) {
			continue
		}
		for _, port := range node.Definition.Inputs {
			// Only the item channel is required. A typed attachment port such as
			// ai_memory or ai_tool is optional by nature: an agent with no
			// memory and no tools is a perfectly valid agent.
			if port.Kind != ConnectionMain {
				continue
			}
			if incoming[node.ID][port.Name] == 0 {
				issues.add(ValidationError{
					Code: ErrorInvalidTopology, Path: fmt.Sprintf("/nodes/%d", index), NodeID: node.ID,
					Message: fmt.Sprintf("workflow node %q requires an incoming %q connection", node.ID, port.Name),
				})
			}
		}
	}

	// One trigger was never a property of workflows, only of the runtime that
	// executed them. Real n8n workflows routinely carry several — a webhook for
	// live traffic beside a schedule for a nightly catch-up, or a manual
	// trigger left in so the author can test by hand — and over half the import
	// corpus failed this rule before its node types were even considered.
	//
	// What must still hold is that there is somewhere to start and that nothing
	// is stranded, so a graph with no root is still refused and every node must
	// still be reachable from *some* root. Which root a given execution starts
	// from is the runner's business, not the compiler's.
	if roots == 0 {
		issues.add(ValidationError{
			Code: ErrorInvalidTopology, Path: "/nodes",
			Message: "workflow graph must contain at least one trigger root",
		})
		return
	}

	// An attachment provider is reached through the node it configures, not
	// from the trigger: a chat model is downstream of nothing, yet it is
	// plainly part of the graph. reachFromRoots walks attachment edges
	// backwards from reachable nodes, which is what makes an agent's model,
	// memory, and tools count as connected.
	_, reachable := reachFromRoots(ir.Nodes, ir.Edges)
	for index, node := range ir.Nodes {
		// A node with no ports at all takes part in no connection, so it can
		// never be reached and is not an orphan. An annotation is the case
		// that matters: a sticky note is documentation drawn on the canvas,
		// and requiring it to be wired to the trigger would make every
		// annotated workflow permanently unactivatable.
		if isAnnotation(node.Definition) {
			continue
		}
		// A disabled node no root reaches is one the author left beside the
		// flow, switched off: it can never run, which is exactly what n8n
		// does with it. An enabled one is still refused below.
		if stranded[node.ID] {
			continue
		}
		if _, found := reachable[node.ID]; !found {
			issues.add(ValidationError{
				Code: ErrorInvalidTopology, Path: fmt.Sprintf("/nodes/%d", index), NodeID: node.ID,
				Message: fmt.Sprintf("workflow node %q is disconnected from the trigger", node.ID),
			})
		}
	}
}

// illegalCycles finds the cycles that are not a declared loop, one for each
// group of nodes that loop among themselves (see cyclesAmong). Compile refuses
// the workflow when there is any; IllegalCycles names them to an importer.
//
// n8n's Split In Batches pattern is a cycle by construction: the loop node's
// body wires back into its input so the next batch is dispatched, and refusing
// every cycle made every workflow built on it unrepresentable. What is wanted is
// not general cycles — it is a *designated* loop node with a finite, knowable
// iteration bound, so an arbitrary back edge between two ordinary nodes stays
// rejected exactly as it was.
//
// The loop's closing edges are identified first and removed, then the remainder
// is checked for any cycle at all. Deciding edge by edge during one DFS looked
// simpler and was wrong: which edge of a cycle appears to be the back edge
// depends on where the traversal happens to start, so a graph could be accepted
// or rejected according to Go's map iteration order.
func illegalCycles(order []string, edges []IREdge, definitions map[string]NodeDefinition) [][]string {
	closing := loopClosingEdges(edges, definitions)
	remaining := make([]IREdge, 0, len(edges))
	for _, edge := range edges {
		if !closing[edge.ID] {
			remaining = append(remaining, edge)
		}
	}
	return cyclesAmong(order, remaining)
}

// loopClosingEdges finds the edges that close a declared loop: an edge whose
// target is a loop entry and whose source that entry can reach, and then the
// edges that close a poll (see pollGroups).
//
// A poll closes onto its Wait wherever its back edge is drawn: the edges into
// the Wait from inside the poll are the ones set aside, so a poll that returns
// to the HTTP call before the Wait is accepted as well as one that returns to
// the Wait itself. A poll with a node that joins several item inputs, a
// Merge, closes nothing and stays a refused cycle: the runner starts such a
// node once every branch it joins has run, which inside a loop happens once,
// so the poll would stop at the Merge on its second pass and the run would
// report success having done half its work.
//
// What is left after that may still loop through a node that routes items: an
// If, a Switch, or any node with an output that leaves the loop. Such a loop
// can end, because the condition sends its items out (see repeatGroups), so
// every edge inside it is set aside as well.
func loopClosingEdges(edges []IREdge, definitions map[string]NodeDefinition) map[string]bool {
	closing := pollClosingEdges(edges, definitions)
	remaining := withoutEdges(edges, closing)
	for _, group := range repeatGroups(remaining, definitions) {
		for _, edge := range remaining {
			if group[edge.Source.NodeID] && group[edge.Target.NodeID] {
				closing[edge.ID] = true
			}
		}
	}
	return closing
}

// pollClosingEdges finds the edges that close a loop onto a loop entry, and
// then the edges into a poll's Wait from inside its poll.
func pollClosingEdges(edges []IREdge, definitions map[string]NodeDefinition) map[string]bool {
	closing := entryClosingEdges(edges, definitions)
	remaining := withoutEdges(edges, closing)
	for _, group := range pollGroups(remaining, definitions) {
		if joinsInputs(group, definitions) {
			continue
		}
		for _, edge := range remaining {
			if group[edge.Source.NodeID] && group[edge.Target.NodeID] && definitions[edge.Target.NodeID].ReentryPoint {
				closing[edge.ID] = true
			}
		}
	}
	return closing
}

// repeatGroups returns each group of nodes that loop among themselves, given
// the edges left once every loop entry's and every poll's closing edges are
// set aside, that a run can leave: a repeat. n8n runs any loop; the common
// ones in its templates retry a model until its answer passes a check, or
// fetch the next page until there is none. Each goes back through an If or a
// Switch whose other branch leaves the loop.
//
// A group qualifies when one of its nodes has an item output none of whose
// connections lead back into the group: an If's false branch that continues
// elsewhere or is left unconnected, a Switch rule that ends the loop, but not
// an error output, which a loop leaves only by failing. Items
// routed there leave, so the loop ends when the condition says so. A group
// with no such output only ends when a node returns nothing, which is a spin,
// and stays refused. A group with a node that joins several item inputs stays
// refused for the reason a poll with one does: the runner starts such a node
// once, so the loop would stop at it on its second pass.
//
// Nothing counts batches here, so the runner caps how often each of these
// nodes may run in one execution (see RepeatGroups).
func repeatGroups(edges []IREdge, definitions map[string]NodeDefinition) []map[string]bool {
	var groups []map[string]bool
	for _, group := range loopingGroups(edges) {
		if joinsInputs(group, definitions) || !leavable(group, edges, definitions) {
			continue
		}
		groups = append(groups, group)
	}
	return groups
}

// loopingGroups returns each group of nodes that loop among themselves: a
// strongly connected group of more than one node, or one node wired to itself.
func loopingGroups(edges []IREdge) []map[string]bool {
	adjacent := make(map[string][]string)
	sequence := make([]string, 0)
	placed := map[string]bool{}
	selfLoop := map[string]bool{}
	for _, edge := range edges {
		for _, nodeID := range []string{edge.Source.NodeID, edge.Target.NodeID} {
			if !placed[nodeID] {
				placed[nodeID] = true
				sequence = append(sequence, nodeID)
			}
		}
		adjacent[edge.Source.NodeID] = append(adjacent[edge.Source.NodeID], edge.Target.NodeID)
		if edge.Source.NodeID == edge.Target.NodeID {
			selfLoop[edge.Source.NodeID] = true
		}
	}
	var groups []map[string]bool
	for _, members := range stronglyConnected(sequence, adjacent) {
		if len(members) == 1 && !selfLoop[members[0]] {
			continue
		}
		group := make(map[string]bool, len(members))
		for _, nodeID := range members {
			group[nodeID] = true
		}
		groups = append(groups, group)
	}
	return groups
}

// leavable reports whether some node of the group has an item output whose
// items do not go back into the group: unconnected, or connected only to nodes
// outside it.
func leavable(group map[string]bool, edges []IREdge, definitions map[string]NodeDefinition) bool {
	inward := map[string]map[string]bool{}
	for _, edge := range edges {
		if edge.Kind != ConnectionMain || !group[edge.Source.NodeID] || !group[edge.Target.NodeID] {
			continue
		}
		if inward[edge.Source.NodeID] == nil {
			inward[edge.Source.NodeID] = map[string]bool{}
		}
		inward[edge.Source.NodeID][edge.Source.Port] = true
	}
	for nodeID := range group {
		for _, port := range definitions[nodeID].Outputs {
			// A node's error output is no way out: a loop that leaves only
			// when a node fails ends only at the cap.
			if port.Kind == ConnectionMain && port.Name != errorPortName && !inward[nodeID][port.Name] {
				return true
			}
		}
	}
	return false
}

// entryClosingEdges finds the edges whose target is a loop entry and whose
// source that entry can reach.
func entryClosingEdges(edges []IREdge, definitions map[string]NodeDefinition) map[string]bool {
	forward := make(map[string][]string, len(edges))
	for _, edge := range edges {
		forward[edge.Source.NodeID] = append(forward[edge.Source.NodeID], edge.Target.NodeID)
	}
	closing := map[string]bool{}
	for _, edge := range edges {
		if definitions[edge.Target.NodeID].LoopEntry && reaches(forward, edge.Target.NodeID, edge.Source.NodeID) {
			closing[edge.ID] = true
		}
	}
	return closing
}

func withoutEdges(edges []IREdge, removed map[string]bool) []IREdge {
	remaining := make([]IREdge, 0, len(edges))
	for _, edge := range edges {
		if !removed[edge.ID] {
			remaining = append(remaining, edge)
		}
	}
	return remaining
}

// pollGroups returns each group of nodes that loop among themselves through a
// reentry point, given the edges left once every loop entry's closing edges
// are set aside: a poll. A Wait inside a Loop Over Items body that only
// throttles the batches is in no such group, because its loop closes onto the
// loop entry, not through the Wait.
func pollGroups(edges []IREdge, definitions map[string]NodeDefinition) []map[string]bool {
	var groups []map[string]bool
	for _, group := range loopingGroups(edges) {
		for nodeID := range group {
			if definitions[nodeID].ReentryPoint {
				groups = append(groups, group)
				break
			}
		}
	}
	return groups
}

// joinsInputs reports whether any node of the group has more than one item
// input.
func joinsInputs(group map[string]bool, definitions map[string]NodeDefinition) bool {
	for nodeID := range group {
		inputs := 0
		for _, port := range definitions[nodeID].Inputs {
			if port.Kind == ConnectionMain {
				inputs++
			}
		}
		if inputs > 1 {
			return true
		}
	}
	return false
}

// PollGroups maps each Wait a compiled workflow polls through to the nodes of
// its poll: the group of nodes that loop among themselves through it once the
// loops closing onto Loop Over Items are set aside. A Wait that only throttles
// a Loop Over Items, or is in no loop at all, is not in the map. The runner
// caps how often one execution goes round each poll, which a Loop Over Items
// needs no help with: its batches end it.
func PollGroups(ir IR) map[string]map[string]bool {
	definitions := make(map[string]NodeDefinition, len(ir.Nodes))
	for _, node := range ir.Nodes {
		definitions[node.ID] = node.Definition
	}
	polls := map[string]map[string]bool{}
	remaining := withoutEdges(ir.Edges, entryClosingEdges(ir.Edges, definitions))
	for _, group := range pollGroups(remaining, definitions) {
		for nodeID := range group {
			if definitions[nodeID].ReentryPoint {
				polls[nodeID] = group
			}
		}
	}
	return polls
}

// RepeatGroups maps each node of a repeat in a compiled workflow to the nodes
// of that repeat: a loop that is neither a Loop Over Items nor a poll through
// a Wait, which runs because a branch inside it can leave it (see
// repeatGroups). The runner caps how often each of these nodes runs in one
// execution, since no batch count or pause bounds the loop.
func RepeatGroups(ir IR) map[string]map[string]bool {
	definitions := make(map[string]NodeDefinition, len(ir.Nodes))
	for _, node := range ir.Nodes {
		definitions[node.ID] = node.Definition
	}
	repeats := map[string]map[string]bool{}
	remaining := withoutEdges(ir.Edges, pollClosingEdges(ir.Edges, definitions))
	for _, group := range repeatGroups(remaining, definitions) {
		for nodeID := range group {
			repeats[nodeID] = group
		}
	}
	return repeats
}

// LoopBodies maps each Loop Over Items node of a compiled workflow to the nodes
// that loop with it: its body, and every loop it is the body of. A poll or a
// repeat among those nodes runs inside its batches, so the runner counts the
// poll's or the repeat's passes afresh for each batch. One that only feeds the
// loop, or hangs off its done branch, is not among them, and its count keeps
// running whatever the loop does.
func LoopBodies(ir IR) map[string]map[string]bool {
	bodies := map[string]map[string]bool{}
	for _, group := range loopingGroups(ir.Edges) {
		for _, node := range ir.Nodes {
			if node.Definition.LoopEntry && group[node.ID] {
				bodies[node.ID] = group
			}
		}
	}
	return bodies
}

// reaches reports whether `to` is reachable from `from`.
func reaches(forward map[string][]string, from, to string) bool {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, next := range forward[current] {
			if next == to {
				return true
			}
			if seen[next] {
				continue
			}
			seen[next] = true
			queue = append(queue, next)
		}
	}
	return false
}

// parameterMissing reports whether a node's stored value leaves a required
// parameter unfilled: by the definition's rule when the compile counts blanks
// and the definition has one, else only when absent or null.
func parameterMissing(definition NodeDefinition, rule requiredRule, key string, value any) bool {
	if rule == blankIsMissing && definition.ParameterMissing != nil {
		return definition.ParameterMissing(key, value)
	}
	return value == nil
}

// restatedRequirement names the missing parameter a validator's error does
// nothing but report as required, or "" when it says anything else.
//
// The error must be one sentence about one field: "url is required", or the
// same with a reason after it ("toolDescription is required so the model
// knows when to call it"). A joined error, or one that goes on to another
// field, is left whole, because folding it into one field's issue would hide
// the rest of what it says.
func restatedRequirement(invalid error, missing []string) string {
	if invalid == nil || len(missing) == 0 {
		return ""
	}
	text := invalid.Error()
	if strings.Contains(text, "\n") {
		return ""
	}
	for _, key := range missing {
		rest, found := strings.CutPrefix(text, key+" is required")
		if !found {
			continue
		}
		if rest == "" || rest[0] == ' ' || rest[0] == ':' {
			return key
		}
	}
	return ""
}

func cloneNodeDefinition(definition NodeDefinition) NodeDefinition {
	definition.Inputs = append([]Port(nil), definition.Inputs...)
	definition.Outputs = append([]Port(nil), definition.Outputs...)
	definition.RequiredParameters = append([]string(nil), definition.RequiredParameters...)
	definition.RequiredCredentials = append([]string(nil), definition.RequiredCredentials...)
	definition.CredentialTypes = append([]string(nil), definition.CredentialTypes...)
	return definition
}

// undeclaredCredentials refuses every credential a node attaches under a type
// its definition does not declare.
//
// The attachment key is the credential's type as far as the runtime is
// concerned: it resolves the id, checks the stored type matches the key, and
// applies it. Nothing there asks whether the *node* uses that type, so without
// this an HTTP Request node could carry an OpenAI key and send it to any URL,
// and a node that declares no credential at all could carry one for a pack or
// a Code step to reach. Checked here because the compiler gates activation and
// every run; a draft still saves, so an imported or hand-built document that
// carries a stray key can be opened and fixed rather than lost.
//
// An empty reference is no attachment, the rule the required check above
// applies too. The issues come out in key order, so a message that names
// several reads the same on every run.
func undeclaredCredentials(index int, node Node, definition NodeDefinition) []ValidationError {
	if len(node.Credentials) == 0 {
		return nil
	}
	declared := make(map[string]struct{}, len(definition.CredentialTypes)+len(definition.RequiredCredentials))
	for _, credentialType := range definition.CredentialTypes {
		declared[credentialType] = struct{}{}
	}
	for _, credentialType := range definition.RequiredCredentials {
		declared[credentialType] = struct{}{}
	}
	accepted := make([]string, 0, len(declared))
	for credentialType := range declared {
		accepted = append(accepted, credentialType)
	}
	sort.Strings(accepted)
	offered := "it accepts no credential"
	if len(accepted) > 0 {
		offered = "it accepts " + strings.Join(accepted, ", ")
	}

	attached := make([]string, 0, len(node.Credentials))
	for credentialType, id := range node.Credentials {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if _, known := declared[credentialType]; known {
			continue
		}
		if definition.AcceptsCredential != nil && definition.AcceptsCredential(node.Parameters, credentialType) {
			continue
		}
		attached = append(attached, credentialType)
	}
	sort.Strings(attached)
	issues := make([]ValidationError, 0, len(attached))
	for _, credentialType := range attached {
		issues = append(issues, ValidationError{
			Code: ErrorInvalidConfig, Path: fmt.Sprintf("/nodes/%d/credentials/%s", index, credentialType),
			NodeID: node.ID,
			Message: fmt.Sprintf("node %q attaches a credential of type %s, which node type %s does not use (%s): remove it or attach a credential of an accepted type",
				node.ID, credentialType, node.Type, offered),
		})
	}
	return issues
}

func cloneAnyMap(source map[string]any) map[string]any {
	if source == nil {
		return nil
	}
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = cloneJSONValue(value)
	}
	return cloned
}

// pinnedItems is the pinned output one node's name carries, copied so a later
// mutation of the canonical document cannot change a compiled execution plan.
// Nil means nothing is pinned for that name; an empty, non-nil slice means
// pinned at no items, which is a pin n8n's own editor writes when it pins a
// node that has not produced data.
func pinnedItems(pinnedByName map[string][]Item, node Node) []Item {
	if len(pinnedByName) == 0 {
		return nil
	}
	items, found := pinnedByName[node.Name]
	if !found || items == nil {
		return nil
	}
	cloned := make([]Item, len(items))
	copy(cloned, items)
	return cloned
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneJSONValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneAnyMap(typed)
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneJSONValue(item)
		}
		return cloned
	default:
		return value
	}
}

// resolveDefinition is the definition Compile checks a node against: the
// catalogue's, with the ports the node's own configuration gives it.
//
// It is shared with IllegalCycles so that a cycle named to an importer is
// found on exactly the graph Compile builds.
func resolveDefinition(catalog Catalog, node Node) (NodeDefinition, bool) {
	definition, found := catalog.Lookup(node.Type, node.TypeVersion)
	if !found {
		return NodeDefinition{}, false
	}
	// A node whose ports depend on its own parameters is resolved here,
	// once, before anything reads them: the connection check, the runner's
	// output arity and the editor all have to see the same list.
	if definition.PortsFor != nil {
		inputs, outputs := definition.PortsFor(node.Parameters, node.TypeVersion)
		definition.Inputs, definition.Outputs = inputs, outputs
	}
	// A node that routes failed items to its own error branch declares a
	// port for it. The port is the runner's — an executor knows nothing
	// about error routing — so the compiler adds it here, before any
	// connection is resolved against the node's ports.
	return withErrorPort(definition, node.Settings), true
}

// edgeFault is why a connection could not become an edge of the graph.
type edgeFault int

const (
	edgeResolved edgeFault = iota
	edgeUnknownNode
	edgeUnknownPort
	edgeIncompatibleKind
	edgeNodeNotAllowed
)

// resolveEdge turns a connection into the edge Compile adds to the graph, or
// says why it cannot. The target port is returned for the message a refusal
// needs. nodes and definitions hold only the nodes the catalogue resolved.
func resolveEdge(connection Connection, nodes map[string]Node, definitions map[string]NodeDefinition) (IREdge, Port, edgeFault) {
	sourceNode, sourceFound := nodes[connection.Source.NodeID]
	targetNode, targetFound := nodes[connection.Target.NodeID]
	if !sourceFound || !targetFound {
		return IREdge{}, Port{}, edgeUnknownNode
	}
	sourcePort, sourceIndex, sourcePortFound := outputPort(definitions[sourceNode.ID], connection.Source.Port)
	targetPort, targetPortFound := inputPort(definitions[targetNode.ID], connection.Target.Port)
	if !sourcePortFound || !targetPortFound {
		return IREdge{}, Port{}, edgeUnknownPort
	}
	if connection.Kind != sourcePort.Kind || connection.Kind != targetPort.Kind {
		return IREdge{}, targetPort, edgeIncompatibleKind
	}
	// A port may name which node types it accepts. Checking it here rather
	// than only in the editor is what stops an imported document from
	// bypassing the rule.
	if !portAcceptsNodeType(targetPort, sourceNode.Type) {
		return IREdge{}, targetPort, edgeNodeNotAllowed
	}
	return IREdge{
		ID: connection.ID, Kind: connection.Kind, Source: connection.Source,
		SourceOutputIndex: sourceIndex, Target: connection.Target,
	}, targetPort, edgeResolved
}

// missingEnds names the ends of a connection no node of the document has.
func missingEnds(connection Connection, nodes map[string]Node) string {
	var missing []string
	for _, id := range []string{connection.Source.NodeID, connection.Target.NodeID} {
		if _, found := nodes[id]; !found {
			missing = append(missing, strconv.Quote(id))
		}
	}
	return ": no node has the id " + strings.Join(missing, " or ")
}

// missingPorts says which end names a port its node does not have, and which
// ports it has. Some nodes have their ports from their parameters, such as a
// Switch with one output per rule, so the document is the only place to read
// them from, and whoever writes one by hand has to be told.
func missingPorts(connection Connection, nodes map[string]Node, definitions map[string]NodeDefinition) string {
	var said strings.Builder
	say := func(end, port string, node Node, ports []Port) {
		fmt.Fprintf(&said, "; node %q has no %s %q", nodeLabel(node), end, port)
		if len(ports) == 0 {
			fmt.Fprintf(&said, ", it has no %ss", end)
			return
		}
		names := make([]string, 0, len(ports))
		for _, candidate := range ports[:min(len(ports), 12)] {
			name := strconv.Quote(candidate.Name)
			if candidate.Kind != connection.Kind {
				name += " (" + string(candidate.Kind) + ")"
			}
			names = append(names, name)
		}
		if more := len(ports) - len(names); more > 0 {
			names = append(names, fmt.Sprintf("and %d more", more))
		}
		fmt.Fprintf(&said, ", only %s", strings.Join(names, ", "))
	}
	source, target := nodes[connection.Source.NodeID], nodes[connection.Target.NodeID]
	if _, _, found := outputPort(definitions[source.ID], connection.Source.Port); !found {
		say("output", connection.Source.Port, source, definitions[source.ID].Outputs)
	}
	if _, found := inputPort(definitions[target.ID], connection.Target.Port); !found {
		say("input", connection.Target.Port, target, definitions[target.ID].Inputs)
	}
	return said.String()
}

// kindsOfPorts says what kinds the two ports of a connection are.
func kindsOfPorts(connection Connection, definitions map[string]NodeDefinition) string {
	source, _, _ := outputPort(definitions[connection.Source.NodeID], connection.Source.Port)
	target, _ := inputPort(definitions[connection.Target.NodeID], connection.Target.Port)
	return fmt.Sprintf(": it is %q, from an output of kind %q to an input of kind %q", connection.Kind, source.Kind, target.Kind)
}

// rerankerWithoutInput reports a reranker connection whose source is a
// declared reranker output but whose target node declares no such input.
func rerankerWithoutInput(connection Connection, nodes map[string]Node, definitions map[string]NodeDefinition) (Node, bool) {
	if connection.Kind != ConnectionReranker {
		return Node{}, false
	}
	source, sourceFound := nodes[connection.Source.NodeID]
	target, targetFound := nodes[connection.Target.NodeID]
	if !sourceFound || !targetFound {
		return Node{}, false
	}
	port, _, declared := outputPort(definitions[source.ID], connection.Source.Port)
	if !declared || port.Kind != ConnectionReranker {
		return Node{}, false
	}
	if _, declared := inputPort(definitions[target.ID], connection.Target.Port); declared {
		return Node{}, false
	}
	return target, true
}

// nodeLabel is a node's name, or its ID when it has none.
func nodeLabel(node Node) string {
	if strings.TrimSpace(node.Name) != "" {
		return node.Name
	}
	return node.ID
}

func inputPort(definition NodeDefinition, name string) (Port, bool) {
	for _, port := range definition.Inputs {
		if port.Name == name {
			return port, true
		}
	}
	return Port{}, false
}

func outputPort(definition NodeDefinition, name string) (Port, int, bool) {
	for index, port := range definition.Outputs {
		if port.Name == name {
			return port, index, true
		}
	}
	return Port{}, 0, false
}

// MaxRetryAttempts bounds `maxTries`.
//
// The cap exists so a typo cannot turn one failing node into thousands of calls
// against an upstream that is already failing. Eight is well past any retry
// budget that is still a retry rather than a queue.
const MaxRetryAttempts = 8

// FailedItemDropped is the FailedItemOutput of a node that lets an item it
// failed on go under continueRegularOutput, as n8n's Filter discards one.
const FailedItemDropped = "-"

// MaxLoopIterations is the instance-wide ceiling on a loop's iteration count.
//
// A per-node maximum is what a workflow author sets; this is what stops a
// mistaken or malicious workflow in a shared install from spinning regardless
// of what it asked for.
const MaxLoopIterations = 10_000

// MaxRetryWaitMilliseconds bounds `waitBetweenTries`, so a node cannot hold an
// execution slot open for the better part of an hour between attempts.
const MaxRetryWaitMilliseconds = 300_000

// validateDocumentTimezone checks the zone a workflow's schedules are read in.
//
// Refused at compile time rather than discovered when a schedule fires, because
// a bad zone name is silent otherwise: the trigger would fall back to UTC and
// run at the wrong hour every day, which is the kind of wrongness people
// attribute to anything but a typo in a settings field.
func validateDocumentTimezone(settings map[string]any) error {
	value, present := settings["timezone"]
	if !present || value == nil {
		return nil
	}
	name, ok := value.(string)
	if !ok {
		return fmt.Errorf("timezone must be an IANA zone name such as UTC or Asia/Jakarta")
	}
	if strings.TrimSpace(name) == "" {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(name), "Local") {
		return fmt.Errorf("timezone %q depends on where this server runs; name a zone such as UTC or Asia/Jakarta", name)
	}
	// n8n's "DEFAULT" is the sentinel for "whatever this instance is set to".
	// It is a real, resolvable answer rather than a typo, so it is accepted
	// here and resolved by the runtime; refusing it would leave an already
	// saved workflow unactivatable.
	if strings.EqualFold(strings.TrimSpace(name), "DEFAULT") {
		return nil
	}
	if _, err := time.LoadLocation(strings.TrimSpace(name)); err != nil {
		return fmt.Errorf("timezone %q is not a known IANA zone name", name)
	}
	return nil
}

// validateSharedSettings checks the settings every node declares.
//
// These are static values, unlike parameters that may hold expressions, so
// there is no reason to discover a bad one at run time. A non-numeric,
// negative or absurd `maxTries` is refused before the workflow can be
// activated.
func validateSharedSettings(settings map[string]any) []error {
	var problems []error
	for _, rule := range []struct {
		key      string
		min, max float64
	}{
		{"timeoutSeconds", 0, 86_400},
		{"maxTries", 1, MaxRetryAttempts},
		{"waitBetweenTries", 0, MaxRetryWaitMilliseconds},
	} {
		value, present := settings[rule.key]
		if !present || value == nil {
			continue
		}
		number, ok := settingNumber(value)
		if !ok {
			problems = append(problems, fmt.Errorf("%s must be a number", rule.key))
			continue
		}
		if number < rule.min || number > rule.max {
			problems = append(problems, fmt.Errorf("%s must be between %g and %g, got %g", rule.key, rule.min, rule.max, number))
		}
	}
	if value, present := settings["onError"]; present && value != nil {
		mode, ok := value.(string)
		if !ok {
			problems = append(problems, fmt.Errorf("onError must be one of stopWorkflow, continueRegularOutput or continueErrorOutput"))
		} else if !knownOnError(mode) {
			problems = append(problems, fmt.Errorf("onError %q is not one of stopWorkflow, continueRegularOutput or continueErrorOutput", mode))
		}
	}
	return problems
}

// The three ways a node may handle a failure, spelled as n8n spells them.
const (
	OnErrorStop            = "stopWorkflow"
	OnErrorContinueRegular = "continueRegularOutput"
	OnErrorContinueBranch  = "continueErrorOutput"
)

// errorPortName is the extra output a node that continues on a separate error
// branch declares. It is the runner that fills it; the compiler declares it so
// a connection from that port is a connection to a real port.
const errorPortName = "error"

// withErrorPort adds a node's own error output when it routes failed items to
// one.
//
// Without this a workflow with a wired error branch does not compile at all —
// the connection names a port the node does not declare — which is how 14 of
// the 100 most-viewed templates became unrunnable on import.
func withErrorPort(definition NodeDefinition, settings map[string]any) NodeDefinition {
	if mode, _ := settings["onError"].(string); mode != OnErrorContinueBranch {
		return definition
	}
	for _, port := range definition.Outputs {
		if port.Name == errorPortName {
			return definition
		}
	}
	// Copied rather than appended in place: the definition a catalogue handed
	// out may be shared, and a port added to it would follow the node type
	// rather than this node.
	outputs := make([]Port, 0, len(definition.Outputs)+1)
	outputs = append(outputs, definition.Outputs...)
	outputs = append(outputs, Port{Name: errorPortName, Kind: ConnectionMain, DisplayName: "Error"})
	definition.Outputs = outputs
	return definition
}

// knownOnError reports whether a node's onError setting names a mode.
func knownOnError(mode string) bool {
	switch mode {
	case OnErrorStop, OnErrorContinueRegular, OnErrorContinueBranch:
		return true
	default:
		return false
	}
}

// settingNumber coerces a node setting to a number. Settings arrive from JSON,
// so an integer is a float64 and a json.Number is possible.
func settingNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func portAcceptsNodeType(port Port, nodeType string) bool {
	if len(port.AllowedNodeTypes) == 0 {
		return true
	}
	for _, allowed := range port.AllowedNodeTypes {
		if allowed == nodeType {
			return true
		}
	}
	return false
}

// validatePortCardinality enforces the connection limits and requirements a
// port declares.
//
// Without it the AI Agent's slots are unenforceable: the compiler would accept
// three language models on one agent, and an agent with none — which cannot do
// anything — would compile and fail on the first item instead.
func validatePortCardinality(ir IR, stranded map[string]bool, issues *ValidationErrors) {
	incoming := make(map[string]map[string]int, len(ir.Nodes))
	for _, edge := range ir.Edges {
		if incoming[edge.Target.NodeID] == nil {
			incoming[edge.Target.NodeID] = map[string]int{}
		}
		incoming[edge.Target.NodeID][edge.Target.Port]++
	}

	for index, node := range ir.Nodes {
		if stranded[node.ID] {
			continue
		}
		for _, port := range node.Definition.Inputs {
			count := incoming[node.ID][port.Name]
			if port.Required && count == 0 {
				issues.add(ValidationError{
					Code: ErrorPortRequired, Path: fmt.Sprintf("/nodes/%d", index), NodeID: node.ID,
					Message: fmt.Sprintf("node %q requires a connection on port %q", node.ID, portLabel(port)),
				})
			}
			if port.MaxConnections > 0 && count > port.MaxConnections {
				issues.add(ValidationError{
					Code: ErrorPortFull, Path: fmt.Sprintf("/nodes/%d", index), NodeID: node.ID,
					Message: fmt.Sprintf("port %q on node %q accepts at most %d connection(s), got %d",
						portLabel(port), node.ID, port.MaxConnections, count),
				})
			}
		}
	}
}

// NormalizeToolName derives the model-facing tool name from a canvas name.
// The model API accepts letters, digits, and underscores, so anything else
// becomes an underscore rather than failing the run. OpenAI refuses the whole
// request over a name longer than 64 characters, and Gemini over one that
// starts with a digit.
//
// It lives in the graph package rather than the node one so the compiler can
// refuse a duplicate name before activation without importing the catalogue
// it validates against. nodes.NormalizeToolName is the same rule for
// runtime use; the two must stay identical.
func NormalizeToolName(name string) string {
	var builder strings.Builder
	for _, letter := range name {
		switch {
		case letter >= 'a' && letter <= 'z', letter >= 'A' && letter <= 'Z',
			letter >= '0' && letter <= '9', letter == '_':
			builder.WriteRune(letter)
		default:
			builder.WriteRune('_')
		}
	}
	if builder.Len() == 0 {
		return "http_request"
	}
	normalized := builder.String()
	if normalized[0] >= '0' && normalized[0] <= '9' {
		normalized = "_" + normalized
	}
	if len(normalized) > maxToolName {
		// Two long names that begin alike stay two names, the same on every run.
		digest := sha256.Sum256([]byte(name))
		suffix := "_" + hex.EncodeToString(digest[:4])
		normalized = normalized[:maxToolName-len(suffix)] + suffix
	}
	return normalized
}

// maxToolName is the longest name every model provider takes for a tool.
const maxToolName = 64

// validateAgentToolNames refuses two tools claiming one model-facing name on
// the same agent, naming both canvas nodes.
//
// The tool channel's naming rule is stated here because only the compiler
// sees the whole graph: a tool without an explicit `toolName` override is
// called by its canvas name normalised through NormalizeToolName, exactly
// as the runtime derives it. Waiting for the run would fail an activated
// workflow mid-execution on a graph the compiler already accepted.
func validateAgentToolNames(ir IR, stranded map[string]bool, issues *ValidationErrors) {
	byID := make(map[string]IRNode, len(ir.Nodes))
	indexByID := make(map[string]int, len(ir.Nodes))
	for index, node := range ir.Nodes {
		byID[node.ID] = node
		indexByID[node.ID] = index
	}
	claimed := make(map[string]map[string]string)
	for _, edge := range ir.Edges {
		if edge.Kind != ConnectionTool || stranded[edge.Target.NodeID] {
			continue
		}
		source, sourceFound := byID[edge.Source.NodeID]
		target, targetFound := byID[edge.Target.NodeID]
		if !sourceFound || !targetFound {
			continue
		}
		name, _ := source.Parameters["toolName"].(string)
		if strings.TrimSpace(name) == "" {
			name = NormalizeToolName(source.Name)
		} else {
			name = strings.TrimSpace(name)
		}
		agents := claimed[edge.Target.NodeID]
		if agents == nil {
			agents = map[string]string{}
			claimed[edge.Target.NodeID] = agents
		}
		if first, duplicate := agents[name]; duplicate {
			issues.add(ValidationError{
				Code: ErrorInvalidTopology, Path: fmt.Sprintf("/nodes/%d", indexByID[target.ID]), NodeID: target.ID,
				Message: fmt.Sprintf("tool name %q is used by both node %q and node %q; rename one of them",
					name, first, source.Name),
			})
			continue
		}
		agents[name] = source.Name
	}
}

// portLabel is what a user is shown: the display name where one is declared,
// the port's own name otherwise.
func portLabel(port Port) string {
	if port.DisplayName != "" {
		return port.DisplayName
	}
	return port.Name
}
