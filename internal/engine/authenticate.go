package engine

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Authenticate resolves the node's credential and applies it to an outbound
// request.
//
// Ownership, type and domain scope are all checked before the secret touches
// the request, so a workflow cannot point a credential at an arbitrary host.
//
// It lives here rather than beside one node because there are now two callers —
// the hand-written HTTP node and the declarative routing interpreter — and a
// second copy of this check would be a second place for the host-scope test to
// be forgotten. Neither caller is allowed its own version.
func (request Request) Authenticate(ctx context.Context, ir workflow.IRNode, httpRequest *http.Request) error {
	resolved, _, found, err := request.ResolveNodeCredential(ctx, ir)
	if err != nil || !found {
		return err
	}
	return applyResolved(ir, resolved, httpRequest)
}

// AuthenticateAs resolves the credential of one named type that the node
// attached and applies it to an outbound request.
//
// It is the seam a node pack authenticates through. A pack names the
// credential *type* it wants and the host does the rest: the pack never sees a
// secret, cannot name a credential the node did not attach, and cannot skip the
// domain scope, because all three are decided here.
//
// Unlike Authenticate, naming a type the node did not attach is an error rather
// than a silent no-op: the caller asked for a credential, and sending the
// request anonymously instead would be the opposite of what it asked for.
func (request Request) AuthenticateAs(ctx context.Context, ir workflow.IRNode, credentialType string, httpRequest *http.Request) error {
	resolved, found, err := request.ResolveAttachedCredential(ctx, ir, credentialType)
	if err != nil {
		return err
	}
	if !found {
		return triggerproblem.As(triggerproblem.CredentialMissing, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, credentialType))
	}
	return applyResolved(ir, resolved, httpRequest)
}

// ResolveAttachedCredential resolves the credential of one named type that the
// node attached. It reports found=false when the node attached none of that
// type, and does not consult the resolver in that case.
//
// The lookup is by type rather than by position because a node may attach
// several credentials — an HTTP request that signs with one and reports to
// another — and a caller that names one must get that one.
func (request Request) ResolveAttachedCredential(ctx context.Context, ir workflow.IRNode, credentialType string) (Credential, bool, error) {
	if strings.TrimSpace(credentialType) == "" {
		return Credential{}, false, nil
	}
	credentialID := strings.TrimSpace(ir.Credentials[credentialType])
	if credentialID == "" {
		return Credential{}, false, nil
	}
	return request.resolveCredential(ctx, ir, credentialType, credentialID)
}

// applyResolved is the one place a resolved credential is bound to a request.
//
// Ownership, type and domain scope are all checked before the secret touches
// the request, so a workflow cannot point a credential at an arbitrary host.
// It is a free function rather than a method because it needs nothing from the
// request: what it needs is the credential and the URL.
func applyResolved(ir workflow.IRNode, resolved Credential, httpRequest *http.Request) error {
	if err := resolved.ScopeRequest(httpRequest); err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := credentials.Apply(httpRequest, resolved.Type, resolved.Fields); err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return nil
}

// ScopeRequest checks that this credential may be sent to the request's host
// and binds the credential's redirect scope to the request, before anything
// secret is placed on it.
//
// The same bound has to survive a redirect. The host check covers the URL the
// caller names; without the scope on the request context, a 30x from it
// carries the credential's header or query secret to a host AllowedDomains
// never named, because Go strips only Authorization and Cookie on a cross-host
// hop — and a credential naming no domains would follow a redirect to any host
// at all. The redirect check reads the scope off the initial request's
// context, so it is attached here, beside the check that produced it.
//
// Exported so a caller that places a credential on a request by some other
// means — a trigger lifecycle whose template writes the secret into the URL,
// the Telegram registration calls — goes through the same two checks the
// engine applies to a node's request rather than a copy that drifts.
//
// The request is mutated in place because its context is what the HTTP client
// carries into the redirect chain; returning a new request would change a
// signature two callers already use.
func (credential Credential) ScopeRequest(httpRequest *http.Request) error {
	if !credential.AllowsHost(httpRequest.URL.Host) {
		return triggerproblem.As(triggerproblem.AddressNotAllowed, fmt.Errorf("credential %q is not allowed for host %q", credential.Name, httpRequest.URL.Hostname()))
	}
	*httpRequest = *httpRequest.WithContext(safehttp.WithCredentialScope(httpRequest.Context(), credential.RedirectScope()))
	return nil
}

// RedirectScope is the bound this credential places on a redirect chain; see
// credentials.Record.RedirectScope.
//
// Built from the whole record, not the list alone: a credential whose domains
// come from its type's default is bounded by that default, not unbounded.
func (credential Credential) RedirectScope() safehttp.CredentialScope {
	return credential.record().RedirectScope()
}

// record is the credential in the shape the scope rules read: its type and
// fields travel with its list, because an empty list means the type's default.
func (credential Credential) record() credentials.Record {
	return credentials.Record{
		Type: credential.Type, Fields: credential.Fields, AllowedDomains: credential.AllowedDomains,
	}
}

// CheckType reports a credential that is not of the type its caller declared.
//
// It is the half that stops a caller from being pointed at a credential of
// another kind — a database credential where an HTTP one was expected, a
// header key where a bot token was — and every lookup path applies it, the
// engine's own and a trigger lifecycle's alike.
func (credential Credential) CheckType(want string) error {
	if want != "" && credential.Type != want {
		return fmt.Errorf("credential %q is a %s credential, not %s", credential.Name, credential.Type, want)
	}
	return nil
}

// AllowsHost reports whether this credential may be sent to a host.
//
// Exported so a caller that authenticates something other than an
// *http.Request — a chat model, which signs its own call inside the provider
// adapter — checks the domain scope through the same rule Authenticate uses
// instead of reimplementing the wildcard matching a second time.
//
// The type and fields go along with the list because an empty list is not
// always "any host": a type with a default scope — OpenAI, OpenRouter, Telegram
// and the rest — is held to it, and a resolver hands back the row as stored.
func (credential Credential) AllowsHost(host string) bool {
	return credential.record().AllowsHost(host)
}

// ResolveNodeCredential resolves the one credential a node names and checks it
// is of the declared type. It reports found=false when the node names none.
//
// Separate from Authenticate because the routing interpreter needs the resolved
// record *before* it has a request to authenticate: a routing template may read
// `$credentials.baseUrl`, which decides what URL is built at all.
//
// A node that attaches several is resolved to the first in its declared order;
// see attachedCredentialTypes.
func (request Request) ResolveNodeCredential(ctx context.Context, ir workflow.IRNode) (Credential, string, bool, error) {
	attached := attachedCredentialTypes(ir)
	if len(attached) == 0 {
		return Credential{}, "", false, nil
	}
	credentialType := attached[0]
	credentialID := ir.Credentials[credentialType]
	resolved, found, err := request.resolveCredential(ctx, ir, credentialType, credentialID)
	if err != nil || !found {
		return Credential{}, "", false, err
	}
	return resolved, credentialType, true, nil
}

// attachedCredentialTypes lists the types a node attached a credential under,
// in the order its definition declares them: CredentialTypes first, then any
// required type it does not repeat, then whatever is left in name order.
//
// The attachments are a map, and ranging over it is what picked the credential
// before: a node carrying two — an HTTP Request with both a header key and a
// bearer token — sent one or the other from run to run. The leftovers are a
// node whose definition declares nothing, which the compiler refuses for a real
// workflow; they are sorted so even that case is the same every time.
func attachedCredentialTypes(ir workflow.IRNode) []string {
	attached := make([]string, 0, len(ir.Credentials))
	seen := make(map[string]struct{}, len(ir.Credentials))
	take := func(credentialType string) {
		if _, done := seen[credentialType]; done {
			return
		}
		seen[credentialType] = struct{}{}
		if strings.TrimSpace(ir.Credentials[credentialType]) != "" {
			attached = append(attached, credentialType)
		}
	}
	for _, credentialType := range ir.Definition.CredentialTypes {
		take(credentialType)
	}
	for _, credentialType := range ir.Definition.RequiredCredentials {
		take(credentialType)
	}
	rest := make([]string, 0, len(ir.Credentials))
	for credentialType := range ir.Credentials {
		if _, done := seen[credentialType]; !done {
			rest = append(rest, credentialType)
		}
	}
	sort.Strings(rest)
	for _, credentialType := range rest {
		take(credentialType)
	}
	return attached
}

// resolveCredential resolves one credential by ID and checks it is of the type
// the node declared for it.
//
// The type check is the half that stops a node from being pointed at a
// credential of another kind — a database credential where an HTTP one was
// expected — and it lives here so every lookup path applies it.
func (request Request) resolveCredential(ctx context.Context, ir workflow.IRNode, credentialType, credentialID string) (Credential, bool, error) {
	if request.Credentials == nil {
		return Credential{}, false, fmt.Errorf("node %q: credentials are not available in this runtime", ir.Name)
	}
	resolved, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return Credential{}, false, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := resolved.CheckType(credentialType); err != nil {
		return Credential{}, false, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return resolved, true, nil
}

// inputView is a node's input as $input reads it: each port's items without
// what surrounds their data. It is made once for the items of one invocation,
// because every one of them has the whole list in its context, and a list as
// long as itself for each was the most that a node over many items did.
type inputView struct {
	mu    sync.Mutex
	from  workflow.NodeInput
	ports map[string][]map[string]any
	files map[string][]workflow.ItemFiles
	lists expression.Lists
	// another makes the context of one of the items by its index.
	another func(int) expression.Context
}

// wholeInput is all the items of a node that is handed one of them at a time, and
// its view, which its expressions share.
type wholeInput struct {
	input workflow.NodeInput
	view  *inputView
	// handed is the one item that this call got.
	handed *workflow.Item
}

// without is the same for the call that gets one of the items alone.
func (whole *wholeInput) without(input workflow.NodeInput) *wholeInput {
	return &wholeInput{input: whole.input, view: whole.view, handed: &input[mainPortName][0]}
}

// of reports whether input is what the call got. A node can also make an input of
// its own, as an agent does for a tool.
func (whole *wholeInput) of(input workflow.NodeInput) bool {
	items := input[mainPortName]
	return len(items) == 1 && &items[0] == whole.handed
}

// ItemPlace is where the item at index stands among the node's items, or, in a tool,
// among those of its agent.
func (request Request) ItemPlace(index int) int {
	if request.whole != nil {
		index += request.ItemOffset
	}
	return request.ToolItemIndex + index
}

// StepItem is the item at a place that ItemPlace gives, when the call was handed
// only some of the node's items, or of its agent's.
func (request Request) StepItem(place int) (workflow.Item, bool) {
	items := request.ToolItems
	if request.whole != nil {
		items = request.whole.input[mainPortName]
	}
	if place < 0 || place >= len(items) {
		return workflow.Item{}, false
	}
	return items[place], true
}

func (view *inputView) contextOfAnother() func(int) expression.Context {
	if view == nil {
		return nil
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	return view.another
}

// keepAnother remembers it for the other items of the same list. To make it
// copies the request.
func (view *inputView) keepAnother(another func(int) expression.Context) func(int) expression.Context {
	if view != nil {
		view.mu.Lock()
		defer view.mu.Unlock()
		view.another = another
	}
	return another
}

// shared is the lists the items' expressions make, for all of them.
func (view *inputView) shared() *expression.Lists {
	if view == nil {
		return nil
	}
	return &view.lists
}

// of returns the view of input, which is nearly always the one it has. It is
// made anew when a port has another list, by its place or its length. No
// executor swaps the data of an item within one.
func (view *inputView) of(input workflow.NodeInput) (ports map[string][]map[string]any, files map[string][]workflow.ItemFiles) {
	if view == nil {
		return inputPorts(input), inputFiles(input)
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	same := func(port []workflow.Item, other []workflow.Item) bool {
		return len(port) == len(other) && (len(port) == 0 || &port[0] == &other[0])
	}
	if view.ports == nil || !maps.EqualFunc(view.from, input, same) {
		view.from, view.ports, view.files = maps.Clone(input), inputPorts(input), inputFiles(input)
		view.another = nil
	}
	return view.ports, view.files
}

// inputFiles is what `.binary` reads of each input item, by port. Nil when no
// item has a file.
func inputFiles(input workflow.NodeInput) map[string][]workflow.ItemFiles {
	var files map[string][]workflow.ItemFiles
	for port, items := range input {
		if metadata := workflow.FilesOf(items); metadata != nil {
			if files == nil {
				files = make(map[string][]workflow.ItemFiles, len(input))
			}
			files[port] = metadata
		}
	}
	return files
}

func inputPorts(input workflow.NodeInput) map[string][]map[string]any {
	ports := make(map[string][]map[string]any, len(input))
	for port, items := range input {
		data := make([]map[string]any, len(items))
		for position, item := range items {
			data[position] = item.JSON
		}
		ports[port] = data
	}
	return ports
}

// anotherItem is what `$item(index)` reads: the context of another item of the
// node, with the items of other nodes that it descends from.
func (request Request) anotherItem(input workflow.NodeInput) func(int) expression.Context {
	return func(index int) expression.Context {
		items := input["main"]
		if index < 0 || index >= len(items) {
			return expression.Context{}
		}
		whole := request
		whole.whole = nil
		return whole.ExpressionContext(items[index], input, index)
	}
}

// PreviousNode is `$prevNode` for one of the node's items.
func (request Request) PreviousNode(item workflow.Item) *expression.PreviousNode {
	if request.lineage == nil {
		return request.previous
	}
	return previousNode(request.lineage.graph, request.NodeItems, item, request.previous)
}

// ExpressionContext assembles the approved roots for one item.
//
// Shared by every executor that resolves parameters, so a `{{ }}` in an HTTP
// URL, one in a webhook response body and one in a node pack's routing template
// all see exactly the same data. The routing interpreter adds its own three
// roots on top of this; it does not build a different context.
func (request Request) ExpressionContext(item workflow.Item, input workflow.NodeInput, index int) expression.Context {
	place, view := request.ItemPlace(index), request.inputs
	if whole := request.whole; whole != nil && whole.of(input) {
		input, view = whole.input, whole.view
	}
	ports, files := view.of(input)
	another := view.contextOfAnother()
	if another == nil {
		another = view.keepAnother(request.anotherItem(input))
	}
	return expression.Context{
		JSON:       item.JSON,
		Binary:     item.FileMetadata(),
		Input:      ports,
		InputFiles: files,
		Lists:      view.shared(),
		Results:    request.results,
		Done:       request.done,
		Nodes:      request.NodeOutputs,
		// Pairing is done here rather than left to each node, because this is
		// the one place every executor's expression context is built: an
		// executor that forgot it would read `$('X').item` and the legacy
		// `$node["X"].json` from the wrong item, silently.
		NodeItems:    pairNodeItems(request.lineage, request.NodeItems, item, place),
		NodeBranches: request.NodeBranches,
		Previous:     request.PreviousNode(item),
		At:           another,
		Workflow:     request.Workflow,
		Env:          request.Env,
		Vars:         request.Vars,
		Execution: expression.ExecutionContext{
			ID:   request.Execution.ID,
			Mode: request.Execution.Mode,
			Test: request.Execution.Test,
			// The resume links are minted before the graph runs so a workflow
			// can send one out before it suspends. Dropping them here made
			// `$execution.resumeUrl` and `$execution.approvalUrl` always empty,
			// which left the Wait node's webhook and form modes unusable — the
			// author had no way to compose the link to send.
			ResumeURL:     request.Execution.ResumeURL,
			ApprovalURL:   request.Execution.ApprovalURL,
			ResumeFormURL: request.Execution.ResumeFormURL,
		},
		ItemIndex: place,
		RunIndex:  request.RunIndex,
		// The clock reads the workflow's own settings.timezone, which the
		// importer preserves. Without it `$today` was midnight UTC, which is
		// the wrong calendar day for most of the world for part of every day.
		Timezone: request.Workflow.Timezone,
		// Set only when an agent runs this node as a tool; nil keeps
		// `$fromAI` an error everywhere else.
		FromAIArguments: request.FromAIArguments,
		ParameterLabel:  request.ParameterLabel,
		Memory:          request.memory,
	}
}
