// Package nodepack is the on-disk format of a generated node pack.
//
// A pack is a JSON file, committed to the repository and embedded in the
// binary. Not generated Go: 124 operations of it would drown every future diff
// in this repository. Not an OpenAPI document parsed at server start: that
// would put a third-party file on the boot path, where a spec change becomes a
// startup failure rather than a build failure.
//
// The file is deliberately not a dump of `node.Definition` and `routing.Node`.
// It is shaped the way the thing it describes is shaped — a list of resources,
// each a list of operations, each with its request and its parameters — so one
// operation's whole story sits in one place and a review diff is local. Loading
// converts it into the two internal shapes.
//
// A pack cannot name its own executor. `Load` sets `ExecutorID` to the routing
// interpreter's, because a pack that could choose its binding could claim any
// executor the server has registered, including one with privileges no pack
// should reach.
package nodepack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/wasmpack"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Pack is one generated node type.
type Pack struct {
	Type             string               `json:"type"`
	Version          workflow.TypeVersion `json:"version"`
	DisplayName      string               `json:"displayName"`
	Description      string               `json:"description,omitempty"`
	Category         string               `json:"category"`
	Icon             string               `json:"icon,omitempty"`
	IconColor        string               `json:"iconColor,omitempty"`
	Subtitle         string               `json:"subtitle,omitempty"`
	DocumentationURL string               `json:"documentationUrl,omitempty"`
	// Aliases are other words people look this node up by, which the picker's
	// search matches beside its name: the service's other names, and what it
	// is for in the language of the people who will use it.
	Aliases []string `json:"aliases,omitempty"`
	// CredentialType is the credential this pack authenticates with.
	CredentialType string `json:"credentialType,omitempty"`
	// CredentialTypes are credential types this pack declares for itself, each
	// named `<type>.<word>` (see credentialtypes.go). Only a directory pack's
	// declarations are registered: LoadDir adds them to the deployment's
	// credential registry before installing any pack. Register, the embedded
	// path, does not — an embedded pack's types belong in the built-in list.
	CredentialTypes []CredentialType `json:"credentialTypes,omitempty"`
	// VisibleTo scopes this pack's node type to a set of tenants, by ID. An
	// absent field means every tenant, which is what every pack did before
	// this field existed; an empty list is refused, because it would read
	// either as "nobody" or as "everybody".
	//
	// The scope belongs to the node type, not to one version of it: two
	// versions of the same type must declare the same list, and the operator's
	// packs.visible_to configuration can replace it at boot.
	VisibleTo []string `json:"visibleTo,omitempty"`
	// RequestDefaults are shared by every operation.
	RequestDefaults routing.Request `json:"requestDefaults"`
	// Trigger, when set, makes this a webhook trigger node rather than an
	// action node: it declares one output per event instead of a resource and
	// operation cascade, and carries no resources at all.
	Trigger *Trigger `json:"trigger,omitempty"`
	// Parameters are the node's own properties, one per key.
	//
	// One per key because the node registry refuses duplicates, deliberately.
	// n8n keeps one property per operation and lets several share a name; here
	// a parameter used by several operations is a single property that says
	// which resources and operations show it.
	Parameters []Parameter `json:"parameters"`
	Resources  []Resource  `json:"resources,omitempty"`
	// Generator records where this file came from, so a reviewer can tell a
	// regeneration from a hand edit.
	Generator Provenance `json:"generator"`
	// SourcePackage and SourceNode, when the pack covers a community n8n
	// package, record the npm package and the node name inside it that an n8n
	// workflow references as "<package>.<node>". The importer resolves such a
	// type onto this pack without a mapping entry (FEAT-mq412g). Absent for a
	// pack that mirrors one of n8n's own nodes — those map by name in the
	// adapter's table.
	SourcePackage string `json:"sourcePackage,omitempty"`
	SourceNode    string `json:"sourceNode,omitempty"`
	// Module, when set, makes this a WebAssembly pack: the manifest names a
	// wasip1 module beside it and declares what that module may do. It is the
	// third kind of pack beside a resource pack and a trigger pack, and the
	// only one whose behaviour is code this repository did not write.
	Module *Module `json:"module,omitempty"`
}

// Provenance is how a pack file says where it came from.
type Provenance struct {
	Tool        string `json:"tool"`
	Source      string `json:"source"`
	SourceTitle string `json:"sourceTitle,omitempty"`
	// SourceVersion is the described API's version, not this tool's.
	SourceVersion string `json:"sourceVersion,omitempty"`
	// SourceDigest is the SHA-256 of the document this was generated from, so
	// "regenerate and diff" is a check anyone can run.
	SourceDigest string `json:"sourceDigest,omitempty"`
}

// Resource is one group of operations, and one value of the `resource` picker.
type Resource struct {
	Name string `json:"name"`
	// Label is what the picker shows, when that is not the name: a label can be
	// in the users' language and reworded, a name is stored in workflows.
	Label       string      `json:"label,omitempty"`
	Description string      `json:"description,omitempty"`
	Operations  []Operation `json:"operations"`
}

// Operation is one request the node can make.
type Operation struct {
	Name string `json:"name"`
	// Label is what the picker shows, as on Resource.
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	Method      string `json:"method"`
	// URL is appended to the request defaults' base URL. `{name}` placeholders
	// are filled from path parameters, one escaped segment each.
	URL string `json:"url"`
	// Sends place this operation's parameters into the request.
	Sends      []routing.Send      `json:"sends,omitempty"`
	Output     *routing.Output     `json:"output,omitempty"`
	Pagination *routing.Pagination `json:"pagination,omitempty"`
	// Wait makes the operation ask and then wait: the run's resume URL goes out
	// in the request, the run pauses once the service has accepted it, and what
	// the service posts to that URL is the node's output.
	Wait *routing.Wait `json:"wait,omitempty"`
	// Native marks an operation the server's own Go runs rather than the
	// interpreter: the pack declares only its parameters, and the
	// composition root installs the executor for exactly this node type,
	// resource and operation (routing.Executor.InstallNative). Only a pack
	// embedded in the binary may declare one; a directory pack that does is
	// refused at load, and the pack linter refuses it too.
	Native bool `json:"native,omitempty"`
}

// Parameter is one node property plus where it is shown.
type Parameter struct {
	Key         string                    `json:"key"`
	Label       string                    `json:"label"`
	Description string                    `json:"description,omitempty"`
	Kind        property.Kind             `json:"kind"`
	Required    bool                      `json:"required,omitempty"`
	Default     any                       `json:"default,omitempty"`
	Options     []property.PropertyOption `json:"options,omitempty"`
	TypeOptions *property.TypeOptions     `json:"typeOptions,omitempty"`
	// LoadOptions fills this property's values from the customer's own
	// service at edit time, instead of a static `options` list. It is what a
	// pack for a host API needs for its pickers — channels, agents, tags —
	// because those live behind the host's API and no binary can know them.
	//
	// Allowed on `options` and `multiOptions` properties; a resourceLocator
	// declares its loader on the list mode it belongs to instead, exactly as
	// the editor reads it.
	LoadOptions *property.OptionsLoader `json:"loadOptions,omitempty"`
	// Modes are a `resourceLocator`'s ways of naming its resource: a typed
	// value, or a searched list. A list mode carries the LoadOptions it is
	// filled by.
	Modes []property.PropertyMode `json:"modes,omitempty"`
	// Groups are the named row shapes of a `fixedCollection`: a table the author
	// fills in, such as a list of questions. With `typeOptions.multipleValues`
	// the value is `{"<group>": [{"<field>": …}]}`.
	Groups []ParameterGroup `json:"groups,omitempty"`
	// Fields are the members of a `collection`, the settings added one at a
	// time. Not part of the file format: only a pack compiled into the binary
	// can set them, in Go, for an operation the server's own code runs.
	Fields []property.PropertyDefinition `json:"-"`
	// Resources and Operations are the values that show this property. Both are
	// required: an operation name alone does not identify an operation, because
	// names repeat across resources.
	Resources  []string `json:"resources,omitempty"`
	Operations []string `json:"operations,omitempty"`
}

// ParameterGroup is one row shape of a fixedCollection parameter.
type ParameterGroup struct {
	Key    string           `json:"key"`
	Label  string           `json:"label"`
	Fields []ParameterField `json:"fields"`
}

// ParameterField is one column of a ParameterGroup.
//
// Its own type rather than Parameter: a cell belongs to its row, so it has no
// resources and operations of its own.
type ParameterField struct {
	Key         string                    `json:"key"`
	Label       string                    `json:"label"`
	Description string                    `json:"description,omitempty"`
	Kind        property.Kind             `json:"kind"`
	Required    bool                      `json:"required,omitempty"`
	Default     any                       `json:"default,omitempty"`
	Options     []property.PropertyOption `json:"options,omitempty"`
	TypeOptions *property.TypeOptions     `json:"typeOptions,omitempty"`
	// VisibleWhen shows the field by the values of other fields of its row.
	VisibleWhen []property.VisibilityCondition `json:"visibleWhen,omitempty"`
	// LoadOptions fills the field's picker from the customer's service, under
	// the rules a parameter's own loader is held to. See checkRowLoaders for
	// the two it has beside them.
	LoadOptions *property.OptionsLoader `json:"loadOptions,omitempty"`
}

// groups converts the declared rows, refusing what a cell cannot be.
func (parameter Parameter) groups(allowedCredentials map[string]bool) ([]property.PropertyGroup, error) {
	if len(parameter.Groups) == 0 {
		return nil, nil
	}
	if parameter.Kind != property.KindFixedCollection {
		return nil, fmt.Errorf("groups belong to a fixedCollection, not to a %s", parameter.Kind)
	}
	groups := make([]property.PropertyGroup, 0, len(parameter.Groups))
	for _, group := range parameter.Groups {
		if strings.TrimSpace(group.Key) == "" || len(group.Fields) == 0 {
			return nil, fmt.Errorf("a group needs a key and at least one field")
		}
		declared := property.PropertyGroup{Key: group.Key, Label: labelOr(group.Label, group.Key)}
		for _, field := range group.Fields {
			switch field.Kind {
			case property.KindString, property.KindNumber, property.KindBoolean, property.KindOptions,
				property.KindMultiOptions, property.KindDateTime, property.KindJSON:
			default:
				return nil, fmt.Errorf("group %q field %q: a field is a string, number, boolean, options, multiOptions, dateTime or json, not %q",
					group.Key, field.Key, field.Kind)
			}
			if err := checkPickerLoader(field.Kind, field.LoadOptions, allowedCredentials); err != nil {
				return nil, fmt.Errorf("group %q field %q: %w", group.Key, field.Key, err)
			}
			for _, condition := range field.VisibleWhen {
				if !slices.ContainsFunc(group.Fields, func(other ParameterField) bool { return other.Key == condition.Key }) {
					return nil, fmt.Errorf("group %q field %q is shown by %q, which is not a field of its row", group.Key, field.Key, condition.Key)
				}
			}
			declared.Fields = append(declared.Fields, property.PropertyDefinition{
				Key: field.Key, Label: field.Label, Description: field.Description, Kind: field.Kind,
				Required: field.Required, Default: field.Default, Options: field.Options,
				TypeOptions: field.TypeOptions, VisibleWhen: field.VisibleWhen, LoadOptions: field.LoadOptions,
			})
		}
		groups = append(groups, declared)
	}
	return groups, nil
}

// The two properties the format's cascade is built on.
const (
	ResourceKey  = "resource"
	OperationKey = "operation"
)

// Decode reads a pack file.
//
// Unknown fields are an error, for the same reason routing metadata refuses
// them: a pack written against a feature this build does not implement must
// fail at load rather than losing the field silently.
func Decode(data []byte) (*Pack, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var pack Pack
	if err := decoder.Decode(&pack); err != nil {
		return nil, fmt.Errorf("decode node pack: %w", err)
	}
	return &pack, nil
}

// Load converts a pack into the definition the editor sees and the routing
// description the interpreter executes.
func Load(pack *Pack) (node.Definition, *routing.Node, error) {
	return load(pack, defaultCredentialLookup)
}

// load is Load against the credential registry lookup resolves from, which a
// module pack's credential types are checked against: LoadDir passes the
// registry it was given, so a type a sibling directory pack declared counts.
func load(pack *Pack, lookup credentialLookup) (node.Definition, *routing.Node, error) {
	if pack == nil {
		return node.Definition{}, nil, fmt.Errorf("a node pack is required")
	}
	if strings.TrimSpace(pack.Type) == "" || strings.TrimSpace(pack.DisplayName) == "" {
		return node.Definition{}, nil, fmt.Errorf("a node pack needs a type and a display name")
	}
	if pack.Module != nil {
		return loadModule(pack, lookup)
	}
	if pack.Trigger == nil && len(pack.Resources) == 0 {
		return node.Definition{}, nil, fmt.Errorf("node pack %q declares neither resources, a trigger nor a module", pack.Type)
	}
	if pack.Trigger != nil && len(pack.Resources) > 0 {
		return node.Definition{}, nil, fmt.Errorf("node pack %q is both a trigger and an action node", pack.Type)
	}
	// Checked before the trigger/action split so a trigger pack is covered too:
	// an empty list says neither "nobody" nor "everybody" and an author who
	// means "everybody" writes nothing at all.
	if pack.VisibleTo != nil && len(pack.VisibleTo) == 0 {
		return node.Definition{}, nil, fmt.Errorf("node pack %q declares an empty visibleTo: omit the field to make the node visible to every tenant, or name at least one tenant", pack.Type)
	}

	codex, err := pack.codex()
	if err != nil {
		return node.Definition{}, nil, err
	}

	definition := node.Definition{
		Type: pack.Type, Version: pack.Version,
		DisplayName: pack.DisplayName, Description: pack.Description,
		Codex:     codex,
		Category:  pack.Category,
		Group:     []node.NodeGroup{node.GroupOutput},
		Inputs:    []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain, DisplayName: "Input"}},
		Outputs:   []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain, DisplayName: "Output"}},
		IconColor: pack.IconColor, Subtitle: pack.Subtitle,
		DocumentationURL: pack.DocumentationURL,
		// Copied, not aliased: the registry owns what it stores, and a caller
		// that mutates the Pack afterwards must not change a live scope.
		VisibleTo: append([]string(nil), pack.VisibleTo...),
		// A pack does not get to choose its executor. One that could would be
		// able to claim any binding the server has registered.
		ExecutorID: routing.ExecutorID,
	}
	// The community n8n identity, recorded on the definition for the importer
	// when the pack covers a community package.
	if strings.TrimSpace(pack.SourcePackage) != "" && strings.TrimSpace(pack.SourceNode) != "" {
		definition.N8NSource = &node.N8NSource{Package: pack.SourcePackage, Node: pack.SourceNode}
	}
	if pack.Icon != "" {
		definition.Icon = &node.NodeIcon{Light: pack.Icon}
	}
	if pack.CredentialType != "" {
		definition.Credentials = []node.CredentialRequirement{{Type: pack.CredentialType, Required: true}}
	}

	if pack.Trigger != nil {
		return loadTrigger(pack, definition)
	}

	if header := pack.RequestDefaults.IdempotencyHeader; header != "" && !headerName.MatchString(header) {
		return node.Definition{}, nil, fmt.Errorf("node pack %q: requestDefaults.idempotencyHeader %q is not a header name", pack.Type, header)
	}

	description := &routing.Node{
		Type: pack.Type, Version: pack.Version,
		Defaults: pack.RequestDefaults,
		Cascade: &routing.Cascade{
			ResourceKey: ResourceKey, OperationKey: OperationKey,
			Routes: map[string]map[string]routing.Routing{},
		},
	}

	if len(pack.Resources[0].Operations) == 0 {
		return node.Definition{}, nil, fmt.Errorf("node pack %q resource %q declares no operations", pack.Type, pack.Resources[0].Name)
	}

	resourceOptions := make([]property.PropertyOption, 0, len(pack.Resources))
	operationOptions := make([]property.PropertyOption, 0, 32)
	seenOperation := map[string]bool{}
	for _, resource := range pack.Resources {
		if strings.TrimSpace(resource.Name) == "" {
			return node.Definition{}, nil, fmt.Errorf("node pack %q has a resource with no name", pack.Type)
		}
		resourceOptions = append(resourceOptions, property.PropertyOption{Label: labelOr(resource.Label, resource.Name), Value: resource.Name})
		routes := make(map[string]routing.Routing, len(resource.Operations))
		for _, operation := range resource.Operations {
			if _, duplicate := routes[operation.Name]; duplicate {
				return node.Definition{}, nil, fmt.Errorf("node pack %q resource %q declares operation %q twice",
					pack.Type, resource.Name, operation.Name)
			}
			if operation.Wait != nil {
				if err := checkWaitParameters(operation.Wait, pack.Parameters); err != nil {
					return node.Definition{}, nil, fmt.Errorf("node pack %q resource %q operation %q: %w",
						pack.Type, resource.Name, operation.Name, err)
				}
			}
			if operation.Native {
				if operation.Method != "" || operation.URL != "" || len(operation.Sends) > 0 ||
					operation.Output != nil || operation.Pagination != nil || operation.Wait != nil {
					return node.Definition{}, nil, fmt.Errorf("node pack %q resource %q operation %q is native and declares no request",
						pack.Type, resource.Name, operation.Name)
				}
				routes[operation.Name] = routing.Routing{Native: true}
			} else {
				routes[operation.Name] = routing.Routing{
					Request: &routing.Request{Method: operation.Method, URL: operation.URL},
					Sends:   operation.Sends,
					Output:  operation.Output,
					Wait:    operation.Wait,
					Operations: func() *routing.Operations {
						if operation.Pagination == nil {
							return nil
						}
						return &routing.Operations{Pagination: operation.Pagination}
					}(),
				}
			}
			// The picker lists each operation name once. The cascade is what
			// tells two same-named operations apart, so deduplicating here
			// loses nothing but a repeated row.
			if !seenOperation[operation.Name] {
				seenOperation[operation.Name] = true
				operationOptions = append(operationOptions, property.PropertyOption{Label: labelOr(operation.Label, operation.Name), Value: operation.Name})
			}
		}
		description.Cascade.Routes[resource.Name] = routes
	}
	sort.Slice(operationOptions, func(i, j int) bool { return operationOptions[i].Value < operationOptions[j].Value })

	definition.Parameters = append(definition.Parameters,
		property.PropertyDefinition{
			Key: ResourceKey, Label: "Resource", Kind: property.KindOptions, Required: true,
			Default: pack.Resources[0].Name, Options: resourceOptions,
		},
		property.PropertyDefinition{
			Key: OperationKey, Label: "Operation", Kind: property.KindOptions, Required: true,
			Default: pack.Resources[0].Operations[0].Name, Options: operationOptions,
			// The static list is every operation in the pack, because a
			// definition holds one `operation` property where n8n holds one per
			// resource. The loader narrows it to the chosen resource, so the
			// picker shows the eight operations of Sessions rather than all
			// hundred-odd — and `dependsOn` is what discards the previous
			// resource's list when the user changes their mind.
			LoadOptions: &property.OptionsLoader{
				Source: property.LoaderInternal, Name: OperationsLoaderName(pack.Type, pack.Version),
				DependsOn: []string{ResourceKey},
			},
		},
	)
	// The credential types a loader on any parameter may name: the one this
	// pack requires, because a binding carries references for exactly that.
	loadableCredentials := map[string]bool{}
	if pack.CredentialType != "" {
		loadableCredentials[pack.CredentialType] = true
	}
	seenParameter := map[string]bool{}
	for _, parameter := range pack.Parameters {
		declared, err := parameter.definition(loadableCredentials)
		if err != nil {
			return node.Definition{}, nil, fmt.Errorf("node pack %q parameter %q: %w", pack.Type, parameter.Key, err)
		}
		if err := checkLoaderAddress(pack, parameter); err != nil {
			return node.Definition{}, nil, fmt.Errorf("node pack %q parameter %q: %w", pack.Type, parameter.Key, err)
		}
		// The registry refuses duplicate keys, and would say so about a
		// definition rather than about the pack file that produced it.
		if seenParameter[parameter.Key] {
			return node.Definition{}, nil, fmt.Errorf("node pack %q declares parameter %q twice", pack.Type, parameter.Key)
		}
		seenParameter[parameter.Key] = true
		definition.Parameters = append(definition.Parameters, declared)
	}

	if err := checkRowLoaders(definition.Parameters); err != nil {
		return node.Definition{}, nil, fmt.Errorf("node pack %q %w", pack.Type, err)
	}

	if declaresNative(pack) {
		// The interpreter hands a native operation all of the node's input at
		// once, so the runner must not split it. An operation that declares a
		// `wait` is a request like any other and is asked item by item.
		parameters, routes := definition.Parameters, description.Cascade.Routes
		definition.WholeBatchFor = func(stored map[string]any) bool {
			shown := property.WithDefaults(parameters, stored)
			resource, _ := shown[ResourceKey].(string)
			operation, _ := shown[OperationKey].(string)
			return routes[resource][operation].Native
		}
	}
	return definition, description, nil
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// checkLoaderAddress refuses a picker whose address comes from a field the
// pack's own credential type does not have, or keeps secret: it would load, and
// then list nothing.
func checkLoaderAddress(pack *Pack, parameter Parameter) error {
	loaders := []*property.OptionsLoader{parameter.LoadOptions}
	for _, mode := range parameter.Modes {
		loaders = append(loaders, mode.LoadOptions)
	}
	for _, group := range parameter.Groups {
		for _, field := range group.Fields {
			loaders = append(loaders, field.LoadOptions)
		}
	}
	for _, loader := range loaders {
		if loader == nil || loader.BaseURLCredentialField == "" {
			continue
		}
		for _, declared := range pack.CredentialTypes {
			if declared.ID == loader.CredentialType && !slices.ContainsFunc(declared.Fields, func(field CredentialField) bool {
				return field.Key == loader.BaseURLCredentialField && !field.Secret
			}) {
				return fmt.Errorf("baseUrlCredentialField %q is not a readable field of %s", loader.BaseURLCredentialField, declared.ID)
			}
		}
	}
	return nil
}

// labelOr is what a picker shows for a named choice.
func labelOr(label, name string) string {
	if label = strings.TrimSpace(label); label != "" {
		return label
	}
	return name
}

// parameterRead matches a template reading one of the node's parameters.
var parameterRead = regexp.MustCompile(`\$parameter\.([A-Za-z_][A-Za-z0-9_]*)`)

// checkWaitParameters refuses a limit that reads a parameter the pack does not
// declare: it would load, ask nothing, and fail every run at the wait.
func checkWaitParameters(wait *routing.Wait, parameters []Parameter) error {
	for _, read := range parameterRead.FindAllStringSubmatch(string(wait.Seconds), -1) {
		if !slices.ContainsFunc(parameters, func(declared Parameter) bool { return declared.Key == read[1] }) {
			return fmt.Errorf("wait.seconds reads $parameter.%s, which the pack does not declare", read[1])
		}
	}
	return nil
}

// loadTrigger finishes a trigger pack's definition.
//
// A trigger has no input, one output per event (or, with no webhook, one output
// and a picker of events), and its executor is the fan-out
// rather than the routing interpreter. It carries no routing description at
// all: a trigger makes no outbound request.
func loadTrigger(pack *Pack, definition node.Definition) (node.Definition, *routing.Node, error) {
	trigger := pack.Trigger
	if err := trigger.validate(); err != nil {
		return node.Definition{}, nil, fmt.Errorf("node pack %q: %w", pack.Type, err)
	}
	definition.Group = []node.NodeGroup{node.GroupTrigger}
	definition.Inputs = nil
	definition.Outputs = trigger.Ports()
	definition.Webhook = trigger.Webhook
	definition.ExecutorID = TriggerExecutorID
	// It hands the delivery on. Media it fetches first goes through
	// Request.Binaries, which asks before it stores any.
	definition.Harmless = func(map[string]any) bool { return true }
	if trigger.HostEvents != nil {
		// The opt-in half: the events are the ports, and the item an event
		// becomes routes by the same path a webhook delivery does. The
		// catalogue half is metadata for the editor; make rather than append
		// so an opt-in with no entries still reads as opted-in in-process
		// (an empty slice is not nil).
		definition.HostEvents = trigger.hostEventDeclaration()
		definition.EventCatalogue = make([]node.EventDefinition, 0, len(trigger.HostEvents.Catalogue))
		definition.EventCatalogue = append(definition.EventCatalogue, trigger.HostEvents.Catalogue...)
	}
	if trigger.Lifecycle != nil {
		definition.LifecycleID = trigger.Lifecycle.ID
	}
	// A trigger is its own node type with its own n8n identity: the pack's
	// source package paired with the trigger's source node name, replacing the
	// action node's identity the outer Load already wrote.
	if strings.TrimSpace(pack.SourcePackage) != "" && strings.TrimSpace(trigger.SourceNode) != "" {
		definition.N8NSource = &node.N8NSource{Package: pack.SourcePackage, Node: trigger.SourceNode}
	} else {
		definition.N8NSource = nil
	}

	loadableCredentials := map[string]bool{}
	if pack.CredentialType != "" {
		loadableCredentials[pack.CredentialType] = true
	}
	seen := map[string]bool{}
	if trigger.picksEvents() {
		seen[EventsParameterKey] = true
		definition.Parameters = append(definition.Parameters, trigger.eventsProperty())
		if definition.Subtitle == "" {
			definition.Subtitle = "{{ $parameter." + EventsParameterKey + " }}"
		}
	}
	for _, parameter := range pack.Parameters {
		if trigger.picksEvents() && parameter.Key == EventsParameterKey {
			return node.Definition{}, nil, fmt.Errorf(
				"node pack %q declares parameter %q, which is made from the hostEvents catalogue", pack.Type, EventsParameterKey)
		}
		declared, err := parameter.definition(loadableCredentials)
		if err != nil {
			return node.Definition{}, nil, fmt.Errorf("node pack %q parameter %q: %w", pack.Type, parameter.Key, err)
		}
		if seen[parameter.Key] {
			return node.Definition{}, nil, fmt.Errorf("node pack %q declares parameter %q twice", pack.Type, parameter.Key)
		}
		seen[parameter.Key] = true
		definition.Parameters = append(definition.Parameters, declared)
	}
	if err := checkRowLoaders(definition.Parameters); err != nil {
		return node.Definition{}, nil, fmt.Errorf("node pack %q %w", pack.Type, err)
	}
	// Every pack trigger is filterable at the boundary, the same as the
	// built-in Webhook and Host Event triggers. The key is reserved rather
	// than merged: a pack declaring it would be configuring something else
	// under a name the filter owns.
	if seen[triggerfilter.ParameterKey] {
		return node.Definition{}, nil, fmt.Errorf(
			"node pack %q declares parameter %q, which is reserved for the trigger filter",
			pack.Type, triggerfilter.ParameterKey)
	}
	definition.Parameters = append(definition.Parameters, triggerfilter.Property())
	if trigger.Webhook != nil && trigger.Webhook.PathParameter != "" && !seen[trigger.Webhook.PathParameter] {
		return node.Definition{}, nil, fmt.Errorf(
			"node pack %q binds its route to parameter %q, which it does not declare",
			pack.Type, trigger.Webhook.PathParameter)
	}
	return definition, nil, nil
}

func (parameter Parameter) definition(allowedCredentials map[string]bool) (property.PropertyDefinition, error) {
	if strings.TrimSpace(parameter.Key) == "" {
		return property.PropertyDefinition{}, fmt.Errorf("a parameter needs a key")
	}
	if parameter.Key == ResourceKey || parameter.Key == OperationKey {
		return property.PropertyDefinition{}, fmt.Errorf("%q is reserved for the pack's own cascade", parameter.Key)
	}
	if parameter.Kind == "" {
		return property.PropertyDefinition{}, fmt.Errorf("a parameter needs a kind")
	}
	if err := checkParameterLoader(parameter, allowedCredentials); err != nil {
		return property.PropertyDefinition{}, err
	}
	groups, err := parameter.groups(allowedCredentials)
	if err != nil {
		return property.PropertyDefinition{}, err
	}
	declared := property.PropertyDefinition{
		Groups: groups,
		Fields: parameter.Fields,
		Key:    parameter.Key, Label: parameter.Label, Description: parameter.Description,
		Kind: parameter.Kind, Required: parameter.Required, Default: parameter.Default,
		Options: parameter.Options, TypeOptions: parameter.TypeOptions,
		LoadOptions: parameter.LoadOptions, Modes: parameter.Modes,
	}
	visibility := property.Visibility{}
	if len(parameter.Resources) > 0 {
		visibility.Show = append(visibility.Show, property.Condition{
			Key: ResourceKey, Values: values(parameter.Resources),
		})
	}
	if len(parameter.Operations) > 0 {
		visibility.Show = append(visibility.Show, property.Condition{
			Key: OperationKey, Values: values(parameter.Operations),
		})
	}
	declared.DisplayOptions = visibility
	return declared, nil
}

// checkParameterLoader holds the loader rules a pack parameter is bound by:
// which kinds may load their values at all, that each loader is one this
// server can honour, and that a loader naming a credential names one this
// node can actually carry.
//
// The credential rule is the same one a `secretCredential` answers to: a
// binding carries references for exactly the types the pack's definition
// requires, so a loader naming any other type would send its request
// unsigned — or worse, with whatever the editor attached — and look
// configured while it is not.
func checkParameterLoader(parameter Parameter, allowedCredentials map[string]bool) error {
	if parameter.Kind == property.KindResourceLocator && parameter.LoadOptions != nil {
		return fmt.Errorf("a resourceLocator loads its list mode's values: declare loadOptions on the mode, not the property")
	}
	if err := checkPickerLoader(parameter.Kind, parameter.LoadOptions, allowedCredentials); err != nil {
		return err
	}
	for _, mode := range parameter.Modes {
		if mode.LoadOptions == nil {
			continue
		}
		if mode.LoadOptions.Source != property.LoaderHTTP {
			return fmt.Errorf("mode %q: a pack's loadOptions must be an http source; internal loaders are the server's own", mode.Name)
		}
		if err := property.ValidateLoader(mode.LoadOptions); err != nil {
			return fmt.Errorf("mode %q: %w", mode.Name, err)
		}
		if mode.LoadOptions.CredentialType != "" && !allowedCredentials[mode.LoadOptions.CredentialType] {
			return fmt.Errorf("mode %q names credential type %q, which this pack does not require; use the pack's own credentialType", mode.Name, mode.LoadOptions.CredentialType)
		}
	}
	if err := property.ValidateModes(parameter.Kind, parameter.Modes); err != nil {
		return err
	}
	return nil
}

// checkPickerLoader is the part of those rules a parameter shares with a field
// of a row: which kinds a list can fill, where it may come from, and which
// credential it may name.
func checkPickerLoader(kind property.Kind, loader *property.OptionsLoader, allowedCredentials map[string]bool) error {
	if loader == nil {
		return nil
	}
	if kind != property.KindOptions && kind != property.KindMultiOptions {
		return fmt.Errorf("only options, multiOptions and a resourceLocator's list mode load their values, not %s", kind)
	}
	if loader.Source != property.LoaderHTTP {
		// The internal registry is the server's own: names like the
		// operations cascade and the datastore list are registered by the
		// binary, not authored by a pack. A pack naming one would either
		// point at nothing, or at a lookup its tenant never agreed to put
		// behind this node.
		return fmt.Errorf("a pack's loadOptions must be an http source; internal loaders are the server's own")
	}
	if err := property.ValidateLoader(loader); err != nil {
		return fmt.Errorf("loadOptions: %w", err)
	}
	if loader.CredentialType != "" && !allowedCredentials[loader.CredentialType] {
		return fmt.Errorf("loadOptions names credential type %q, which this pack does not require; use the pack's own credentialType", loader.CredentialType)
	}
	return nil
}

// checkRowLoaders holds the lists of rows to what the editor can ask for.
//
// It asks by the field's key and sends the node's own parameters, not the row
// the picker is in. So a list that follows a field of its row would never see
// it, and a key that names another field of the node as well has to mean the
// same list, or the row would be offered the other field's.
func checkRowLoaders(parameters []property.PropertyDefinition) error {
	for _, parameter := range parameters {
		for _, group := range parameter.Groups {
			for _, field := range group.Fields {
				if field.LoadOptions == nil {
					continue
				}
				at := fmt.Sprintf("parameter %q group %q field %q", parameter.Key, group.Key, field.Key)
				follows := field.LoadOptions.DependsOn
				if base := field.LoadOptions.BaseURLParameter; base != "" {
					follows = append(slices.Clone(follows), base)
				}
				for _, key := range follows {
					if !slices.ContainsFunc(parameters, func(other property.PropertyDefinition) bool { return other.Key == key }) {
						return fmt.Errorf("%s: loadOptions depends on %q, which is not a parameter of the node; a list in a row can't follow the row's other fields", at, key)
					}
				}
				if asked := property.Find(parameters, field.Key); asked == nil || !reflect.DeepEqual(asked.LoadOptions, field.LoadOptions) {
					return fmt.Errorf("%s: another field of the node has the key %q and a different list; give one of them another key", at, field.Key)
				}
			}
		}
	}
	return nil
}

func values(names []string) []any {
	converted := make([]any, len(names))
	for index, name := range names {
		converted[index] = name
	}
	return converted
}

// ExecutorSet answers whether a binding is installed on this server.
//
// `*engine.Registry` satisfies it. It is an interface so this package stays out
// of the runtime's way, and a parameter rather than an assumption so the check
// cannot be skipped by a caller that forgot it.
type ExecutorSet interface {
	Lookup(executorID string) (engine.Executor, bool)
}

// OperationsLoaderName is the internal options loader one pack registers.
//
// Keyed by node type and version because the loader answers with that pack's
// operations and the loader scope carries no node identity: two packs sharing a
// name would answer each other's questions.
func OperationsLoaderName(nodeType string, version workflow.TypeVersion) string {
	return "nodepack." + nodeType + "@" + version.String() + ".operations"
}

// OperationsLoader answers the operations of the resource the editor is on.
//
// An unknown or absent resource yields an empty list with a reason rather than
// every operation in the pack: a picker that silently offers operations the
// chosen resource does not have is how a user builds a node that fails at run
// time with "no request is declared for this pair".
func OperationsLoader(pack *Pack) loadoptions.InternalLoader {
	byResource := make(map[string][]loadoptions.Option, len(pack.Resources))
	for _, resource := range pack.Resources {
		options := make([]loadoptions.Option, 0, len(resource.Operations))
		for _, operation := range resource.Operations {
			options = append(options, loadoptions.Option{Label: labelOr(operation.Label, operation.Name), Value: operation.Name})
		}
		byResource[resource.Name] = options
	}
	return func(_ context.Context, scope loadoptions.Scope) (loadoptions.Result, error) {
		resource := scope.Dependencies[ResourceKey]
		if resource == "" {
			return loadoptions.Result{Options: []loadoptions.Option{}, Reason: "Choose a resource first."}, nil
		}
		options, found := byResource[resource]
		if !found {
			return loadoptions.Result{
				Options: []loadoptions.Option{},
				Reason:  fmt.Sprintf("This node has no resource named %q.", resource),
			}, nil
		}
		return loadoptions.Result{Options: options}, nil
	}
}

// Register installs a pack's definition and its routing together, and refuses a
// pack whose executor binding is not installed.
//
// Together is the point, and the two halves are guaranteed differently.
//
// A definition bound to an executor nobody installed is refused here, by the
// lookup below — that one needs a check, because a pack can name any binding.
//
// A definition bound to the routing interpreter with no routing description
// cannot arise at all: Load builds the two from one manifest and returns them
// together, and the branch that returns no description is the trigger branch,
// which sets TriggerExecutorID instead. So the pairing is structural rather
// than asserted. Saying this precisely matters — an earlier version of this
// comment described it as a startup check, a reader trusted that, and the
// check they went looking for was not there to find.
func Register(definitions *node.Registry, routes *routing.Registry, executors ExecutorSet, options *loadoptions.Resolver, pack *Pack) error {
	return RegisterValidated(definitions, routes, executors, options, pack, nil)
}

// RegisterValidated is Register with the node's own configuration rule, for a
// pack embedded in the binary whose native operations (Operation.Native) have
// settings a request-building pack never needs checked: the rule runs when a
// workflow is validated, as a built-in node's does. A pack file cannot carry
// Go, so only the composition root supplies one.
func RegisterValidated(definitions *node.Registry, routes *routing.Registry, executors ExecutorSet, options *loadoptions.Resolver,
	pack *Pack, validate workflow.ConfigValidator) error {
	if pack.Module != nil {
		// A module pack's bytes live beside its manifest, and only the loader
		// that reads a directory has them. Registering one from a bare
		// manifest would install a node whose module nobody read.
		return fmt.Errorf("node pack %q: module packs load only from a pack directory", pack.Type)
	}
	definition, description, err := Load(pack)
	if err != nil {
		return err
	}
	if executors == nil {
		return fmt.Errorf("node pack %q: no executor registry was supplied to check its binding against", pack.Type)
	}
	if _, installed := executors.Lookup(definition.ExecutorID); !installed {
		return fmt.Errorf("node pack %q is bound to executor %q, which this server has not installed",
			pack.Type, definition.ExecutorID)
	}
	if description != nil {
		if err := routes.Register(description); err != nil {
			return err
		}
	}
	if options != nil && pack.Trigger == nil {
		if err := options.RegisterInternal(OperationsLoaderName(pack.Type, pack.Version), OperationsLoader(pack)); err != nil {
			return err
		}
	}
	if validate != nil {
		definition.Validate = validate
	}
	return definitions.RegisterFrom(node.SourcePack, definition)
}

// The most aliases a pack may carry, and the longest one. The catalogue is sent
// to every editor that opens, and an alias is a search word, not a text.
const (
	maxAliases     = 30
	maxAliasLength = 60
)

// codex is the picker's metadata a pack declares: its aliases, or nil when it
// declares none, which leaves the catalogue's own aliases for the type in place.
func (pack Pack) codex() (*node.NodeCodex, error) {
	if len(pack.Aliases) == 0 {
		return nil, nil
	}
	if len(pack.Aliases) > maxAliases {
		return nil, fmt.Errorf("node pack %q declares %d aliases, more than %d", pack.Type, len(pack.Aliases), maxAliases)
	}
	aliases := make([]string, 0, len(pack.Aliases))
	for index, alias := range pack.Aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" || utf8.RuneCountInString(alias) > maxAliasLength {
			return nil, fmt.Errorf("node pack %q: aliases[%d] must be 1 to %d characters", pack.Type, index, maxAliasLength)
		}
		aliases = append(aliases, alias)
	}
	return &node.NodeCodex{Aliases: aliases}, nil
}

// loadModule builds the definition of a WebAssembly pack.
//
// A module pack is a node like any other on the canvas — it has parameters,
// inputs and the outputs its manifest declares — and what differs is who runs
// it: the pack executor, which is the only executor that can run a module and
// the only one a module pack may name. The manifest's declarations arrive here
// as the node's own: the credential types it may use become credential
// requirements the compiler checks, and its limits travel with the definition
// so the executor applies exactly what the operator approved.
func loadModule(pack *Pack, lookup credentialLookup) (node.Definition, *routing.Node, error) {
	module := pack.Module
	if issues := checkModule(pack, withOwnCredentialTypes(pack, lookup)); len(issues) > 0 {
		return node.Definition{}, nil, fmt.Errorf("node pack %q: %s", pack.Type, issues[0].Message)
	}
	limits, err := module.limits()
	if err != nil {
		return node.Definition{}, nil, fmt.Errorf("node pack %q: %w", pack.Type, err)
	}
	caps, err := module.capabilities()
	if err != nil {
		return node.Definition{}, nil, fmt.Errorf("node pack %q: %w", pack.Type, err)
	}

	outputs := make([]workflow.Port, 0, len(module.outputs()))
	for _, output := range module.outputs() {
		name := strings.TrimSpace(output.Name)
		display := output.DisplayName
		if strings.TrimSpace(display) == "" {
			display = name
		}
		outputs = append(outputs, workflow.Port{Name: name, Kind: workflow.ConnectionMain, DisplayName: display})
	}

	loadableCredentials := map[string]bool{}
	if pack.CredentialType != "" {
		loadableCredentials[pack.CredentialType] = true
	}
	for _, credential := range module.credentials() {
		loadableCredentials[credential.Type] = true
	}
	parameters := make([]property.PropertyDefinition, 0, len(pack.Parameters))
	for _, parameter := range pack.Parameters {
		definition, err := parameter.definition(loadableCredentials)
		if err != nil {
			return node.Definition{}, nil, fmt.Errorf("node pack %q: %w", pack.Type, err)
		}
		parameters = append(parameters, definition)
	}
	if err := checkRowLoaders(parameters); err != nil {
		return node.Definition{}, nil, fmt.Errorf("node pack %q %w", pack.Type, err)
	}

	requirements := make([]node.CredentialRequirement, 0, len(module.credentials())+1)
	seen := map[string]bool{}
	for _, credential := range module.credentials() {
		if seen[credential.Type] {
			continue
		}
		seen[credential.Type] = true
		requirements = append(requirements, node.CredentialRequirement{Type: credential.Type, Required: credential.Required})
	}
	if pack.CredentialType != "" && !seen[pack.CredentialType] {
		requirements = append(requirements, node.CredentialRequirement{Type: pack.CredentialType, Required: true})
	}

	codex, err := pack.codex()
	if err != nil {
		return node.Definition{}, nil, err
	}

	definition := node.Definition{
		Type: pack.Type, Version: pack.Version,
		DisplayName: pack.DisplayName, Description: pack.Description,
		Codex:      codex,
		Category:   pack.Category,
		Group:      []node.NodeGroup{node.GroupTransform},
		Inputs:     []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain, DisplayName: "Input"}},
		Outputs:    outputs,
		Parameters: parameters,
		IconColor:  pack.IconColor, Subtitle: pack.Subtitle,
		DocumentationURL: pack.DocumentationURL,
		VisibleTo:        append([]string(nil), pack.VisibleTo...),
		Credentials:      requirements,
		// The pack executor, and no other: a module pack cannot name its own
		// executor any more than a declarative pack can.
		ExecutorID: wasmpack.ExecutorID,
		// A batch module is promised every item in one call, also when the
		// node goes on after an error, which otherwise runs it item by item.
		WholeBatch: module.mode() == "batch",
	}
	if pack.Icon != "" {
		definition.Icon = &node.NodeIcon{Light: pack.Icon}
	}
	// A module pack has no routing node: it makes its own requests through the
	// host, so there is no declarative request for the interpreter to run.
	_ = caps
	_ = limits
	return definition, nil, nil
}
