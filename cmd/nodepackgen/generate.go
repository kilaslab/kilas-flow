package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// manifest is what the OpenAPI document cannot say.
//
// A document describes how to authenticate but not which KilasFlow credential
// type carries it, and it has no opinion about what the node is called or where
// it is filed. Those are decisions, so they are written down rather than
// guessed.
type manifest struct {
	Type             string               `json:"type"`
	Version          workflow.TypeVersion `json:"version"`
	DisplayName      string               `json:"displayName"`
	Description      string               `json:"description,omitempty"`
	Category         string               `json:"category"`
	Icon             string               `json:"icon,omitempty"`
	IconColor        string               `json:"iconColor,omitempty"`
	Subtitle         string               `json:"subtitle,omitempty"`
	DocumentationURL string               `json:"documentationUrl,omitempty"`
	// BaseURL overrides the document's first server. A self-hosted product has
	// no fixed host, so this is normally a template over the credential.
	BaseURL string `json:"baseUrl,omitempty"`
	// Security maps an OpenAPI security scheme name to a KilasFlow credential
	// type. A scheme the document uses and this map does not name is fatal: a
	// pack that generates cleanly and then cannot authenticate is the worst
	// outcome available here.
	Security map[string]string `json:"security"`
	// SkipDeprecated leaves deprecated operations out of the pack.
	SkipDeprecated bool `json:"skipDeprecated,omitempty"`
	// ParameterDefaults override a parameter's default by key, whatever the
	// document said.
	//
	// This is not a convenience. The generator that produced the n8n package
	// these workflows were authored against injects defaults that are nowhere
	// in the OpenAPI document — WAHA's `session` and `chatId` are filled from
	// the trigger item — and official templates omit both parameters entirely
	// and rely on them. A pack that treated absent as empty would produce
	// workflows that look correct, activate, and send nothing anywhere.
	ParameterDefaults map[string]any `json:"parameterDefaults,omitempty"`
	// Trigger, when present, produces a second pack: a webhook trigger node
	// whose one output per event is generated from the same document, in the
	// order that document lists them.
	//
	// Same document, same run, one more artifact — because the order of those
	// outputs is what an imported workflow's connections index into, and a
	// table generated separately is a table that will drift.
	Trigger *triggerManifest `json:"trigger,omitempty"`
}

// triggerManifest is the trigger half: every decision the document cannot make,
// plus where in the document the event list lives.
type triggerManifest struct {
	nodepack.Pack
	// EventsFrom names the component schema and property whose enum is the
	// event list.
	EventsFrom struct {
		Schema   string `json:"schema"`
		Property string `json:"property"`
	} `json:"eventsFrom"`
}

func (m manifest) validate() error {
	if strings.TrimSpace(m.Type) == "" {
		return fmt.Errorf("the manifest needs a node type")
	}
	if strings.TrimSpace(m.DisplayName) == "" {
		return fmt.Errorf("the manifest needs a display name")
	}
	if strings.TrimSpace(m.Category) == "" {
		return fmt.Errorf("the manifest needs a category")
	}
	return nil
}

// generateTrigger fills the manifest's trigger pack with the document's own
// event list.
func generateTrigger(doc *document, m manifest, generated *report) (*nodepack.Pack, error) {
	declared := m.Trigger
	schema, present := doc.Components.Schemas[declared.EventsFrom.Schema]
	if !present {
		return nil, fmt.Errorf("the document has no schema %q to read the event list from", declared.EventsFrom.Schema)
	}
	resolved, err := doc.resolve(schema)
	if err != nil {
		return nil, fmt.Errorf("schema %q: %w", declared.EventsFrom.Schema, err)
	}
	field, present := resolved.Properties[declared.EventsFrom.Property]
	if !present {
		return nil, fmt.Errorf("schema %q has no property %q", declared.EventsFrom.Schema, declared.EventsFrom.Property)
	}
	if len(field.Enum) == 0 {
		return nil, fmt.Errorf("%s.%s is not an enum, so it names no events",
			declared.EventsFrom.Schema, declared.EventsFrom.Property)
	}

	events := make([]string, 0, len(field.Enum))
	for _, entry := range field.Enum {
		name, ok := entry.(string)
		if !ok {
			return nil, fmt.Errorf("%s.%s contains a non-string event %v",
				declared.EventsFrom.Schema, declared.EventsFrom.Property, entry)
		}
		events = append(events, name)
	}

	pack := declared.Pack
	trigger := *pack.Trigger
	// Never sorted. The order is the document's, and it is the contract: a
	// connection in an imported workflow is an output index.
	trigger.Events = events
	pack.Trigger = &trigger
	pack.Generator = nodepack.Provenance{
		Tool: "nodepackgen", Source: generated.Source,
		SourceTitle: doc.Info.Title, SourceVersion: doc.Info.Version,
		SourceDigest: generated.SourceDigest,
	}
	generated.note("Trigger %s declares %d events from %s.%s, plus the %q catch-all.",
		pack.Type, len(events), declared.EventsFrom.Schema, declared.EventsFrom.Property, trigger.CatchAll)
	return &pack, nil
}

// report collects everything the generator could not express.
//
// It is an output, not a log. A construct that is absent from the pack has to
// be findable, or the pack looks complete and is not.
type report struct {
	Source   string
	Manifest string
	Out      string
	// TriggerOut and Report are the other two files the run wrote, empty for
	// one it did not.
	TriggerOut   string
	Report       string
	SourceDigest string
	Title        string
	APIVersion   string
	Operations   int
	Skipped      []string
	Notes        []string
}

func (r *report) skip(format string, arguments ...any) {
	r.Skipped = append(r.Skipped, fmt.Sprintf(format, arguments...))
}

func (r *report) note(format string, arguments ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, arguments...))
}

// maxReasons is how many left-out operations the error of an empty pack names.
const maxReasons = 10

// generate turns a document and a manifest into a pack and a report.
func generate(doc *document, source string, raw []byte, m manifest) (*nodepack.Pack, *report, error) {
	if err := m.validate(); err != nil {
		return nil, nil, err
	}
	digest := sha256.Sum256(raw)
	generated := &report{
		Source: source, SourceDigest: hex.EncodeToString(digest[:]),
		Title: doc.Info.Title, APIVersion: doc.Info.Version,
	}

	credentialType, err := credentialFor(doc, m, generated)
	if err != nil {
		return nil, nil, err
	}
	baseURL := strings.TrimSpace(m.BaseURL)
	if baseURL == "" {
		if len(doc.Servers) == 0 {
			return nil, nil, fmt.Errorf("the document declares no server and the manifest supplies no base URL")
		}
		baseURL = doc.Servers[0].address()
		// A server such as "/api" stands for wherever the document was read
		// from, which a file does not know.
		if parsed, err := url.Parse(baseURL); err != nil || parsed.Host == "" {
			return nil, nil, fmt.Errorf("the document's first server is %q, which is not a full address: set baseUrl in the manifest, such as https://api.example.com%s",
				doc.Servers[0].URL, strings.TrimPrefix(baseURL, "."))
		}
	}

	listed, err := doc.operations()
	if err != nil {
		return nil, nil, err
	}

	builder := newBuilder(generated)
	builder.defaults = m.ParameterDefaults
	for _, entry := range listed {
		builder.add(doc, entry, m)
	}

	pack := &nodepack.Pack{
		Type: m.Type, Version: m.Version,
		DisplayName: m.DisplayName, Description: m.Description, Category: m.Category,
		Icon: m.Icon, IconColor: m.IconColor, Subtitle: m.Subtitle,
		DocumentationURL: m.DocumentationURL,
		CredentialType:   credentialType,
		RequestDefaults:  routing.Request{BaseURL: baseURL},
		Parameters:       builder.parameters(),
		Resources:        builder.resources(),
		Generator: nodepack.Provenance{
			Tool: "nodepackgen", Source: source,
			SourceTitle: doc.Info.Title, SourceVersion: doc.Info.Version,
			SourceDigest: generated.SourceDigest,
		},
	}
	generated.Operations = 0
	for _, resource := range pack.Resources {
		generated.Operations += len(resource.Operations)
	}
	if len(pack.Resources) == 0 {
		// Nothing is written then, so the reasons are said here.
		reasons := generated.Skipped
		if len(reasons) > maxReasons {
			reasons = append(append([]string(nil), reasons[:maxReasons]...), fmt.Sprintf("and %d more", len(reasons)-maxReasons))
		}
		if len(reasons) == 0 {
			return nil, nil, fmt.Errorf("%s has no operation", source)
		}
		return nil, nil, fmt.Errorf("no operation in %s could be generated:\n  %s", source, strings.Join(reasons, "\n  "))
	}
	return pack, generated, nil
}

// credentialFor maps the document's security scheme onto a credential type.
func credentialFor(doc *document, m manifest, generated *report) (string, error) {
	names := make([]string, 0, len(doc.Components.SecuritySchemes))
	for name := range doc.Components.SecuritySchemes {
		names = append(names, name)
	}
	sort.Strings(names)

	mapped := make([]string, 0, 1)
	for _, name := range names {
		credential, declared := m.Security[name]
		if !declared || strings.TrimSpace(credential) == "" {
			return "", fmt.Errorf("security scheme %q has no credential type in the manifest; "+
				"a pack that generates cleanly and then cannot authenticate is worse than one that fails here", name)
		}
		mapped = append(mapped, credential)
	}
	switch len(mapped) {
	case 0:
		generated.note("The document declares no security scheme, so the pack authenticates with nothing.")
		return "", nil
	case 1:
		return mapped[0], nil
	default:
		// One credential per node is what the definition can express. Naming
		// the rest is better than picking one silently.
		generated.note("The document declares %d security schemes (%s); the pack uses %q and the rest are unreachable.",
			len(mapped), strings.Join(mapped[1:], ", "), mapped[0])
		return mapped[0], nil
	}
}

// builder accumulates resources, operations and the merged parameter set.
type builder struct {
	report     *report
	byResource map[string][]nodepack.Operation
	merged     map[string]*mergedParameter
	order      []string
	// defaults are the manifest's overrides, applied after merging so a
	// conflict between two operations' schema defaults cannot erase them.
	defaults map[string]any
	// renamed are the names fieldKey has reported.
	renamed map[string]bool
}

// mergedParameter is one node property being assembled from several operations.
//
// A KilasFlow definition holds one property per key — the registry refuses
// duplicates — so a parameter used by six operations is one property that says
// which resources and operations show it, not six properties sharing a name.
type mergedParameter struct {
	parameter  nodepack.Parameter
	resources  map[string]bool
	operations map[string]bool
	// occurrences counts how many operations declared it, so "required in all
	// of them" can be decided at the end rather than guessed at each one.
	occurrences int
	required    int
	conflict    bool
	// last is the operation that declared it last, and lastRequired whether
	// that one requires it: an operation can take one name in its path and in
	// its body, and that is one field, declared once.
	last         string
	lastRequired bool
}

func newBuilder(generated *report) *builder {
	return &builder{report: generated, byResource: map[string][]nodepack.Operation{}, merged: map[string]*mergedParameter{}, renamed: map[string]bool{}}
}

func (b *builder) add(doc *document, entry resolvedOperation, m manifest) {
	where := fmt.Sprintf("%s %s", entry.Method, entry.Path)
	if len(entry.Operation.Tags) == 0 {
		b.report.skip("%s: no tag, so it belongs to no resource", where)
		return
	}
	if entry.Operation.OperationID == "" {
		b.report.skip("%s: no operationId, so it has no stable name", where)
		return
	}
	if entry.Operation.Deprecated && m.SkipDeprecated {
		b.report.skip("%s: deprecated", where)
		return
	}

	if entry.Unusable != nil {
		b.report.skip("%s: %v", where, entry.Unusable)
		return
	}

	resource := nodepack.ResourceName(entry.Operation.Tags[0])
	name := nodepack.OperationName(entry.Operation.OperationID)
	if resource == "" || name == "" {
		b.report.skip("%s: tag %q and operationId %q do not produce a usable name", where, entry.Operation.Tags[0], entry.Operation.OperationID)
		return
	}
	for _, existing := range b.byResource[resource] {
		if existing.Name == name {
			b.report.skip("%s: resource %q already has an operation named %q; the first one wins", where, resource, name)
			return
		}
	}

	sends := make([]routing.Send, 0, 8)

	// Path first, in the order the document lists them, then query, then body.
	// A stable order is what makes regeneration byte-identical.
	for _, declared := range entry.Operation.Parameters {
		if declared.In != "path" && declared.In != "query" {
			// The operation is still generated; only this parameter is not, so
			// it is a note rather than a skip. Filing it under "left out
			// operations" would say the request cannot be made at all.
			if declared.In != "" {
				b.report.note("%s parameter %q is in %q, which the interpreter cannot place; the operation is generated without it", where, declared.Name, declared.In)
			}
			continue
		}
		resolved, err := doc.resolve(declared.Schema)
		if err != nil {
			b.report.skip("%s: parameter %q: %v", where, declared.Name, err)
			continue
		}
		kind, options, note := kindOf(resolved)
		if note != "" {
			b.report.note("%s parameter %q: %s", where, declared.Name, note)
		}
		var fallback any
		if resolved != nil {
			fallback = resolved.Default
		}
		key := b.fieldKey(declared.Name)
		b.mergeParameter(nodepack.Parameter{
			Key: key, Label: nodepack.StartCase(declared.Name),
			Description: declared.Description, Kind: kind,
			Required: declared.Required || declared.In == "path",
			Default:  fallback, Options: options,
		}, resource, name)
		sends = append(sends, sendAs(key, declared.In, declared.Name))
	}

	if entry.Operation.RequestBody != nil {
		bodySends, ok := b.addBody(doc, entry, where, resource, name)
		if !ok {
			return
		}
		sends = append(sends, bodySends...)
	}

	b.byResource[resource] = append(b.byResource[resource], nodepack.Operation{
		Name: name, Description: describe(entry.Operation), Method: entry.Method, URL: entry.Path, Sends: sends,
	})
}

// addBody turns a JSON request body's first-level properties into parameters.
//
// Only first level. A nested object becomes one JSON parameter that a user
// fills with an expression, which is what the packages these documents are
// usually turned into do — and reproducing it is what makes the generated
// parameter set match the one an imported workflow was authored against.
func (b *builder) addBody(doc *document, entry resolvedOperation, where, resource, operation string) ([]routing.Send, bool) {
	content := entry.Operation.RequestBody.Content
	media, present := content["application/json"]
	if !present {
		types := make([]string, 0, len(content))
		for mediaType := range content {
			types = append(types, mediaType)
		}
		sort.Strings(types)
		b.report.skip("%s: request body is %s, and only application/json can be generated", where, strings.Join(types, ", "))
		return nil, false
	}
	resolved, err := doc.resolve(media.Schema)
	if err != nil {
		b.report.skip("%s: request body: %v", where, err)
		return nil, false
	}
	if resolved == nil {
		return nil, true
	}
	if len(resolved.OneOf) > 0 || len(resolved.AnyOf) > 0 {
		b.report.skip("%s: request body is a oneOf/anyOf union, which has no single parameter set", where)
		return nil, false
	}
	if len(resolved.Properties) == 0 {
		b.report.skip("%s: request body has no named properties to turn into parameters", where)
		return nil, false
	}

	required := map[string]bool{}
	for _, key := range resolved.Required {
		required[key] = true
	}
	keys := make([]string, 0, len(resolved.Properties))
	for key := range resolved.Properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	sends := make([]routing.Send, 0, len(keys))
	for _, key := range keys {
		field, err := doc.resolve(resolved.Properties[key])
		if err != nil {
			b.report.note("%s body property %q: %v; generated as free-form JSON", where, key, err)
			field = nil
		}
		kind, options, note := kindOf(field)
		if note != "" {
			b.report.note("%s body property %q: %s", where, key, note)
		}
		var description string
		var fallback any
		if field != nil {
			description, fallback = field.Description, field.Default
		}
		from := b.fieldKey(key)
		b.mergeParameter(nodepack.Parameter{
			Key: from, Label: nodepack.StartCase(key), Description: description,
			Kind: kind, Required: required[key], Default: fallback, Options: options,
		}, resource, operation)
		sends = append(sends, sendAs(from, "body", key))
	}
	return sends, true
}

// mergeParameter folds one operation's parameter into the shared property.
func (b *builder) mergeParameter(candidate nodepack.Parameter, resource, operation string) {
	existing, found := b.merged[candidate.Key]
	if !found {
		existing = &mergedParameter{
			parameter: candidate,
			resources: map[string]bool{}, operations: map[string]bool{},
		}
		b.merged[candidate.Key] = existing
		b.order = append(b.order, candidate.Key)
	} else {
		if existing.parameter.Kind != candidate.Kind && !existing.conflict {
			existing.conflict = true
			b.report.note("Parameter %q is declared as %s and %s by different operations; generated as a string.",
				candidate.Key, existing.parameter.Kind, candidate.Kind)
			existing.parameter.Kind = property.KindString
			existing.parameter.Options = nil
			existing.parameter.Default = nil
		}
		if !existing.conflict && !sameOptions(existing.parameter.Options, candidate.Options) {
			existing.conflict = true
			b.report.note("Parameter %q has different option sets in different operations; generated as a string.", candidate.Key)
			existing.parameter.Kind = property.KindString
			existing.parameter.Options = nil
			existing.parameter.Default = nil
		}
		// DeepEqual rather than `!=`: a default can be an array or an object,
		// and comparing those with `==` panics rather than answering.
		if !existing.conflict && !reflect.DeepEqual(existing.parameter.Default, candidate.Default) {
			existing.parameter.Default = nil
		}
		if existing.parameter.Description == "" {
			existing.parameter.Description = candidate.Description
		}
	}
	existing.resources[resource] = true
	existing.operations[operation] = true
	if declaring := resource + "\n" + operation; existing.last != declaring {
		existing.last, existing.lastRequired = declaring, false
		existing.occurrences++
	}
	if candidate.Required && !existing.lastRequired {
		existing.lastRequired = true
		existing.required++
	}
}

// sendAs sends a field under the document's name for it. A dot is part of that
// name: "filter.fromMe" is one query parameter, not a "filter" object.
func sendAs(from, kind, property string) routing.Send {
	send := routing.Send{From: from, Type: kind, Property: property}
	if strings.Contains(property, ".") {
		nested := false
		send.PropertyInDotNotation = &nested
	}
	return send
}

// takenKeys are the names a node keeps for itself, so a pack that has a field
// of that name is refused.
var takenKeys = map[string]bool{nodepack.ResourceKey: true, nodepack.OperationKey: true, "triggerFilter": true}

// fieldKey is the key of the field for a name of the document. The request
// still carries the document's own name.
func (b *builder) fieldKey(name string) string {
	if !takenKeys[name] {
		return name
	}
	key := name + "Value"
	if !b.renamed[name] {
		b.renamed[name] = true
		b.report.note("Parameter %q is called %q in the pack, because a node keeps the name %q for itself. The request has the name of the document.", name, key, name)
	}
	return key
}

// textRows are the parameters a person writes sentences in, and how tall
// their box starts. An OpenAPI document calls a message a string like any id.
var textRows = map[string]int{"text": 4, "caption": 2, "description": 2}

func (b *builder) parameters() []nodepack.Parameter {
	keys := append([]string(nil), b.order...)
	sort.Strings(keys)

	built := make([]nodepack.Parameter, 0, len(keys))
	for _, key := range keys {
		merged := b.merged[key]
		parameter := merged.parameter
		// Required only when every operation that shows it requires it. The
		// visibility union cannot say "required here but not there", and a
		// field demanded where it is not used makes the node unsavable.
		parameter.Required = merged.required == merged.occurrences
		if override, declared := b.defaults[key]; declared {
			parameter.Default = override
			// A parameter that always has a value is not one a user must fill.
			parameter.Required = false
			b.report.note("Parameter %q uses the manifest's default rather than the document's.", key)
		}
		if rows := textRows[key]; rows > 0 && parameter.Kind == property.KindString && parameter.TypeOptions == nil {
			parameter.TypeOptions = &property.TypeOptions{Rows: rows}
		}
		parameter.Resources = sortedKeys(merged.resources)
		parameter.Operations = sortedKeys(merged.operations)
		built = append(built, parameter)
	}
	return built
}

func (b *builder) resources() []nodepack.Resource {
	names := make([]string, 0, len(b.byResource))
	for name := range b.byResource {
		names = append(names, name)
	}
	sort.Strings(names)

	built := make([]nodepack.Resource, 0, len(names))
	for _, name := range names {
		operations := b.byResource[name]
		sort.Slice(operations, func(i, j int) bool { return operations[i].Name < operations[j].Name })
		built = append(built, nodepack.Resource{Name: name, Operations: operations})
	}
	return built
}

// kindOf maps an OpenAPI schema onto a property kind.
func kindOf(s *schema) (property.Kind, []property.PropertyOption, string) {
	if s == nil {
		return property.KindString, nil, ""
	}
	if len(s.OneOf) > 0 || len(s.AnyOf) > 0 {
		return property.KindJSON, nil, "a oneOf/anyOf union has no single control; generated as free-form JSON"
	}
	if len(s.Enum) > 0 {
		options := make([]property.PropertyOption, 0, len(s.Enum))
		for _, entry := range s.Enum {
			text, ok := entry.(string)
			if !ok {
				return property.KindString, nil, "a non-string enum has no option list; generated as a string"
			}
			options = append(options, property.PropertyOption{Label: nodepack.StartCase(text), Value: text})
		}
		return property.KindOptions, options, ""
	}
	switch s.typeName() {
	case "string":
		return property.KindString, nil, ""
	case "integer", "number":
		return property.KindNumber, nil, ""
	case "boolean":
		return property.KindBoolean, nil, ""
	case "object", "array":
		// Only first-level properties become controls. A nested value is one
		// JSON parameter a user fills with an expression, which is what the
		// imported workflow was authored against.
		return property.KindJSON, nil, ""
	case "":
		return property.KindJSON, nil, "no type; generated as free-form JSON"
	default:
		return property.KindString, nil, fmt.Sprintf("type %q is not a control kind; generated as a string", s.typeName())
	}
}

func describe(op operation) string {
	if op.Summary != "" {
		return op.Summary
	}
	return op.Description
}

func sameOptions(left, right []property.PropertyOption) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].Label != right[index].Label || left[index].Value != right[index].Value {
			return false
		}
	}
	return true
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
