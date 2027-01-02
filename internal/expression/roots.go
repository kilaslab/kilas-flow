package expression

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// fromAIRoot is the marker an AI agent fills in.
const fromAIRoot = "$fromAI"

// fromAISpellings are the spellings of `$fromAI` that n8n accepts, which an
// imported workflow carries as its author typed them. The evaluator defines
// each (globals.go), and Roots() lists each so the editor accepts what the
// evaluator does.
var fromAISpellings = []string{fromAIRoot, "$fromai", "$fromAi"}

func isFromAISpelling(name string) bool {
	return slices.Contains(fromAISpellings, name)
}

// nodeItemsKey is where a node's item list lives on the value the grammar sees.
// It is the same word the function is called by, so `$('X').all()` and
// `$('X').all` read the same thing.
const nodeItemsKey = "all"

// nodeReadKey is where a node view carries the state `.all()`, `.first()` and
// `.last()` read a branch and a run from. The grammar cannot spell a name with
// a NUL in it, so it cannot collide with a field, and JSON, the parameter
// conversion and Object.keys leave it out: it is the runtime's own
// bookkeeping, not a member of the view.
const nodeReadKey = "node\x00read"

// nodeRead is one node's output as `$('Name').all(branch, run)` reads it: the
// node's name, every item it produced (each output's items in order), how many
// each output produced, the number of its latest run and the output the node
// being evaluated is connected to. It mirrors the Code node's `read` helper
// (internal/jsrun/js/runtime.js), so both spellings make the same reads and
// refuse in the same words.
type nodeRead struct {
	name    string
	items   itemList
	lengths []int
	latest  int
	branch  int
	// listed is what all made, for an expression that reads the view's list
	// again. One expression evaluates one view, on one goroutine.
	listed *[]any
	lists  lister
}

// itemList is some of a node's items: the data of each and, at the same place,
// its files. files is nil when none of the node's items has one.
type itemList struct {
	data  []map[string]any
	files []workflow.ItemFiles
}

func (items itemList) slice(start, count int) itemList {
	items.data = items.data[start : start+count]
	if items.files != nil {
		items.files = items.files[start : start+count]
	}
	return items
}

// fileKey is `binary` on an item: the metadata of its files.
const fileKey = "binary"

// itemFilesKey is where a wrapped item carries what `.binary` reads. Like
// nodeReadKey it is a name no expression can spell, so that what is written out
// of a whole item, `{{ $input.item }}` or `JSON.stringify($input.all())`, is the
// data it always was.
const itemFilesKey = "item\x00files"

// contextKey is what a node remembers of its rounds, which only a loop does.
const contextKey = "context"

// Lists keeps the lists `$input.all()` and `$('Name').all()` have made, for
// every item one node is evaluated for. Each item reads the same list, and
// making it again for each took the square of its length: a node that divides
// by `$input.all().length` spent seconds on a few thousand items. Nothing in the
// grammar changes a list, and what an expression returns is a copy
// (plainValue), so one can serve them all. The zero value is ready, a nil one
// keeps nothing, and it may be used from several goroutines.
type Lists struct {
	mu   sync.Mutex
	made map[listKey][]any
}

// listKey is a list by its place: holding it keeps the place from another.
type listKey struct {
	first *map[string]any
	count int
}

func (lists *Lists) find(key listKey) (made []any, found bool) {
	lists.mu.Lock()
	defer lists.mu.Unlock()
	made, found = lists.made[key]
	return made, found
}

// lister makes lists for one evaluation, and keeps them in its context's Lists.
type lister struct {
	*Lists
	all *evaluation
}

func (ctx *Context) lister() lister { return lister{ctx.Lists, ctx.all} }

func (lists lister) of(items itemList) []any {
	if lists.Lists == nil || len(items.data) < 2 {
		return wrapItems(items)
	}
	key := listKey{&items.data[0], len(items.data)}
	if made, found := lists.find(key); found {
		return made
	}
	// Asked for without the lock, as it may wait.
	back, lent := lists.all.lend(wrappedSize(items))
	if !lent {
		return nil
	}
	lists.mu.Lock()
	defer lists.mu.Unlock()
	made, found := lists.made[key]
	if found {
		back()
		return made
	}
	if made = wrapItems(items); lists.made == nil {
		lists.made = make(map[listKey][]any)
	}
	lists.made[key] = made
	return made
}

// wrappedSize is what wrapItems makes.
func wrappedSize(items itemList) int64 {
	size := int64(len(items.data)) * entrySize
	for _, entry := range items.data {
		size += runmemory.MapOf(len(entry) + 2)
	}
	return size
}

// list is one read of the node's output as all, first and last spell it.
//
// With no branch, the output the node being evaluated is connected to is read,
// as BUG-fthahg shipped and as n8n reads it; a node recorded without its
// output lengths (a checkpoint written before they existed) is read whole, as
// it always was. With a branch, that output, refused by name when the node
// does not have it. The run may be the node's latest by its number or as
// n8n's -1; an earlier one is refused rather than answered with the latest —
// the same words the Code node's read and `$items(name, output, run)` use.
func (read nodeRead) list(label string, args []any) (itemList, error) {
	output := -1
	if len(args) > 0 && !isNullish(args[0]) {
		index, ok := wholeIndex(args[0])
		if !ok {
			return itemList{}, fmt.Errorf("%s %s", label, noOutputMessage(read.name, brief(args[0])))
		}
		output = index
	}
	if len(args) > 1 && !IsUndefined(args[1]) {
		if message := runMessage(read.name, args[1], read.latest); message != "" {
			return itemList{}, fmt.Errorf("%s %s", label, message)
		}
	}
	if output < 0 {
		if start, count, ok := outputSlice(read.lengths, len(read.items.data), read.branch); ok {
			return read.items.slice(start, count), nil
		}
		return read.items, nil
	}
	start, count, ok := outputSlice(read.lengths, len(read.items.data), output)
	if !ok {
		return itemList{}, fmt.Errorf("%s %s", label, noOutputMessage(read.name, strconv.Itoa(output)))
	}
	return read.items.slice(start, count), nil
}

// nodeReadOf reads the state a node view carries for `.all()`, `.first()` and
// `.last()`. Only the value `$('Name')` (and `$node["Name"]`) resolves to has
// it; a plain list or an input port does not.
func nodeReadOf(receiver any) (nodeRead, bool) {
	wrapper, ok := receiver.(map[string]any)
	if !ok {
		return nodeRead{}, false
	}
	read, ok := wrapper[nodeReadKey].(nodeRead)
	return read, ok
}

// all is the list `$('Name').all` reads: the output the node being evaluated is
// connected to. It is made when it is read. Every item of a node resolves its
// own view of `$('Name')`, and wrapping the whole list for each of them took the
// square of its length whichever member the expression wanted.
func (read nodeRead) all() []any {
	if *read.listed == nil {
		items := read.items
		if start, count, ok := outputSlice(read.lengths, len(read.items.data), read.branch); ok {
			items = read.items.slice(start, count)
		}
		*read.listed = read.lists.of(items)
	}
	return *read.listed
}

// member is one named member of an object. A node view's list comes before a
// field of the item that has its name, and an item's files after one: a bare
// field read is older than `.binary`, and `$binary` reads the files either way.
func member(object map[string]any, name string) (any, bool) {
	if name == nodeItemsKey {
		if read, ok := nodeReadOf(object); ok {
			return read.all(), true
		}
	}
	value, found := object[name]
	if !found && name == fileKey {
		if value, found = object[itemFilesKey]; found {
			if files, unread := value.(workflow.ItemFiles); unread {
				value = files.Metadata()
			}
		}
	}
	if !found && name == contextKey {
		if _, isNode := nodeReadOf(object); isNode {
			return map[string]any{}, true
		}
	}
	return value, found
}

// members is an object with every member it has, for a reader that walks them
// all: a node view with its list and without the runtime's bookkeeping, an item
// without its files, and any other object as it is.
func members(object map[string]any) map[string]any {
	read, isNode := nodeReadOf(object)
	if _, hasFiles := object[itemFilesKey]; !isNode && !hasFiles {
		return object
	}
	whole := make(map[string]any, len(object))
	for key, value := range object {
		if key != nodeReadKey && key != itemFilesKey {
			whole[key] = value
		}
	}
	if isNode {
		whole[nodeItemsKey] = read.all()
	}
	return whole
}

// NodeItem is one node's output as an expression sees it.
//
// The `json` wrapper is what n8n workflows are written against:
// `$node["X"].json.y` is the form every imported expression uses, and it failed
// on the `.json` step because a node's name mapped straight onto the item's
// fields.
type NodeItem struct {
	// JSON is the item's fields.
	JSON map[string]any
	// Binary is the metadata of the item's files (workflow.Item.FileMetadata).
	Binary map[string]any
	// Items is every item the node's run produced, backing `.all()`.
	Items []map[string]any
	// Files is the metadata of the files of each entry of Items, or nil when
	// none has a file, and in a checkpoint written before it existed.
	Files []workflow.ItemFiles `json:",omitempty"`
	// ItemOrigins is one canonical OriginKey per entry of Items, so the runtime
	// can pair the current item with this node's items without re-deriving the
	// format.
	ItemOrigins []string
	// NodeID and RunIndex name the run Items came from, and PortOffsets and
	// PortLengths are where each output port's items start in Items and how
	// many there are. Together they let the runtime read an item whose origin
	// names this node's own item directly, which is the only answer left when
	// this node's own items have no lineage — a Code node that changed the
	// item count. All four are zero in a checkpoint written before they
	// existed, and zero never matches.
	NodeID      string
	RunIndex    int
	PortOffsets map[string]int
	PortLengths map[string]int
	// OutputLengths is how many of Items each output produced, in output
	// order, so a read of one output (`$items('X', 1)`) takes only its
	// items. Nil in a checkpoint written before it existed, which reads as
	// one output holding every item, unless the runner could rebuild it from
	// PortLengths.
	OutputLengths []int
	// Executions is how many times the node had really run when Items were
	// recorded, the count `$runIndex` reads. RunIndex also counts the empty
	// runs a skipped delivery records, which n8n does not number, so a read
	// that names a run (`$items('X', 0, run)`) is checked against this. Zero
	// in a checkpoint written before it existed; see LatestRun.
	Executions int
	// Paired is the item on this node that the current item descends from,
	// backing `.item` and the `.json` read. Nil when lineage could not be
	// established.
	Paired map[string]any
	// PairedFiles is the metadata of that item's files.
	PairedFiles workflow.ItemFiles `json:",omitzero"`
	// PairedBefore is that Paired is of the loop's round before. `.item` reads it, and
	// the `.json` of the node goes by position, as without a paired item.
	PairedBefore bool `json:",omitempty"`
	// LineageReason explains a nil Paired, so `.item` can fail with something
	// a workflow author can act on.
	LineageReason string
	// Parameters is the node's own resolved configuration, backing
	// `$('X').params`. Nil when the runtime did not supply it.
	Parameters map[string]any
	// Context is how far a Loop Over Items is, `$('Loop').context`. Nil for any other
	// node, whose context reads as empty.
	Context map[string]any `json:",omitempty"`
	// ContextReason is why the context of a loop is not known, as of a stored run.
	ContextReason string `json:",omitempty"`
}

// FilesAt is the files of one of Items.
func (item NodeItem) FilesAt(index int) workflow.ItemFiles {
	if index < 0 || index >= len(item.Files) {
		return workflow.ItemFiles{}
	}
	return item.Files[index]
}

func (item NodeItem) list() itemList { return itemList{data: item.Items, files: item.Files} }

// LatestRun is the number of the run Items came from, as n8n and `$runIndex`
// number runs: real runs only, from 0. A node recorded before Executions was
// falls back to RunIndex, which is the same unless a delivery to it was
// skipped.
func (item NodeItem) LatestRun() int {
	if item.Executions > 0 {
		return item.Executions - 1
	}
	return item.RunIndex
}

// OriginKey is the canonical name of one produced item: which node, which port,
// which run, which position. It is opaque to callers, who only build it on both
// sides and compare.
func OriginKey(nodeID, port string, runIndex, itemIndex int) string {
	return nodeID + "\x00" + port + "\x00" + strconv.Itoa(runIndex) + "\x00" + strconv.Itoa(itemIndex)
}

// WorkflowContext is the `$workflow` root.
type WorkflowContext struct {
	ID     string
	Name   string
	Active bool
	// Timezone is the workflow's settings.timezone. `$now`, `$today` and
	// `DateTime.local()` read the clock in it, which is what n8n does; using
	// UTC made `$today` fall on the wrong calendar day for most of the world.
	Timezone string
	// NodeNames is the name of every node in the workflow, run or not. It is
	// not part of `$workflow`; it is what lets a read of a node with no output
	// say which mistake it is: `$('Nope')` naming a node the workflow does
	// not have, or `$('Yes')` naming one that did not run before this one.
	// Nil means the names are not known here, and the error says only that
	// the node has no output.
	NodeNames []string
	// NullsAsText writes a null inside a text as the word null, as up to 0.1.0.
	// A workflow saved then may count on it. It is not part of `$workflow` either.
	NullsAsText bool
}

// hasNode reports whether the workflow has a node with this name, and whether
// that is known at all.
func (workflow WorkflowContext) hasNode(name string) (has, known bool) {
	if workflow.NodeNames == nil {
		return false, false
	}
	for _, candidate := range workflow.NodeNames {
		if candidate == name {
			return true, true
		}
	}
	return false, true
}

// noOutputError is the error for a read of a node with no output in this
// run, by the form that read it (`$('Name')`, `$items('Name')`).
//
// The two causes are told apart because they are fixed in different places:
// a name the workflow does not have is a typo or a node renamed or deleted
// since, fixed in the expression; a node that exists but did not run is on a
// branch this run did not take or runs after this one, fixed in the graph.
func noOutputError(form, name string, ctx *Context) error {
	has, known := ctx.Workflow.hasNode(name)
	name = brief(name)
	switch {
	case !known:
		return fmt.Errorf("%s names a node that has not produced output in this run", form)
	case !has:
		return fmt.Errorf("%s: no node named %q in this workflow", form, name)
	default:
		return fmt.Errorf("%s: node %q did not run before this one in this execution, so it has no output to read", form, name)
	}
}

// FromAIRequest is what `$fromAI` resolves to: a marker that an agent fills
// this parameter, rather than a value read from the item.
type FromAIRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// envSource is the `$env` root.
//
// A distinct type rather than a plain map so that reading a key that is not
// there is a loud error naming the allowlist variable. The whole map is still
// available (`{{ $env }}`, `Object.keys($env)`), and a key that is present
// reads its value.
type envSource map[string]string

// inputSource is the `$input` root.
//
// n8n's `$input` is an object with `.item`, `.first()`, `.last()` and
// `.all()`. KilasFlow's was a bare map of port to items, so `$input.item` was
// silently undefined and `$input.first()` was an error. Both shapes resolve
// here: the ports are still readable by name, and the n8n API works on top.
type inputSource struct {
	ports   map[string][]map[string]any
	files   map[string][]workflow.ItemFiles
	current map[string]any
	// currentFiles is the metadata of the current item's files.
	currentFiles map[string]any
	lists        lister
}

// sourceName picks the port the n8n-style accessors read: `main` when it is
// there, otherwise the first port in a stable order.
func (source inputSource) sourceName() string {
	if _, found := source.ports["main"]; found {
		return "main"
	}
	names := make([]string, 0, len(source.ports))
	for name := range source.ports {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func (source inputSource) items() itemList {
	return source.port(source.sourceName())
}

// port is the items of one input, with their files.
func (source inputSource) port(name string) itemList {
	items := itemList{data: source.ports[name], files: source.files[name]}
	if len(items.files) != len(items.data) {
		items.files = nil
	}
	return items
}

// all is every item on the source port, wrapped so `.json` and a bare field
// both read.
func (source inputSource) all() []any {
	return source.lists.of(source.items())
}

// member resolves `$input.<name>`: the n8n accessors, then a port by name.
func (source inputSource) member(name string) (any, error) {
	switch name {
	case "item":
		item := itemWrapper(anyMap(source.current), workflow.ItemFiles{})
		if len(source.currentFiles) > 0 {
			item[itemFilesKey] = source.currentFiles
		}
		return item, nil
	case "params":
		return Undefined, nil
	case "isExecuted":
		return true, nil
	}
	if _, found := source.ports[name]; found {
		return source.lists.of(source.port(name)), nil
	}
	return Undefined, nil
}

// plain is `$input` as a parameter value: port name to the port's items, which
// is the shape the root had before the evaluator gave it n8n's object API, and
// the shape a Set node writes.
func (source inputSource) plain() map[string]any {
	ports := make(map[string]any, len(source.ports))
	for name, items := range source.ports {
		list := make([]any, len(items))
		for index, item := range items {
			list[index] = anyMap(item)
		}
		ports[name] = list
	}
	return ports
}

// fieldsOfEnv is `$env` as a plain object, which is what both a parameter value
// and JSON.stringify need.
func fieldsOfEnv(source envSource) map[string]any {
	fields := make(map[string]any, len(source))
	for key, value := range source {
		fields[key] = value
	}
	return fields
}

// itemWrapper exposes one item the way n8n does: `json` for the payload, and
// the payload's own fields for the bare reads KilasFlow documented. `binary` is
// its files, unless the payload has a field of that name (see member).
func itemWrapper(fields map[string]any, files workflow.ItemFiles) map[string]any {
	wrapped := make(map[string]any, len(fields)+2)
	for key, value := range fields {
		wrapped[key] = value
	}
	wrapped["json"] = anyMap(fields)
	if !files.IsZero() {
		wrapped[itemFilesKey] = files
	}
	return wrapped
}

// lineageError is what `.item` yields when provenance is unknown. Reading it
// fails with the reason rather than producing a plausible wrong item.
type lineageError struct{ reason string }

// Roots is the supported root allowlist, served to the editor so the client
// does not keep a second copy that drifts from this one. Keeping the list here
// is what makes adding a root in Go require no client change.
func Roots() []string {
	roots := []string{
		"$json", "$input", "$binary", "$node", "$env", "$execution", "$workflow",
		"$itemIndex", "$runIndex", "$vars", "$now", "$today", "$prevNode",
	}
	roots = append(roots, fromAISpellings...)
	roots = append(roots, "$tool")
	return append(append(roots, pageRoots...), "$items", "$(")
}

// pageRoots are the roots that Context.Page gives a value.
var pageRoots = []string{"$response", "$request", "$pageCount"}

// IsCallableRoot reports a root that is a function rather than a value, so a
// caller listing the surface does not have to keep its own copy of that set.
func IsCallableRoot(root string) bool {
	return root == "$(" || root == "$items" || isFromAISpelling(root)
}

func sortedStrings(values []string) []string {
	sort.Strings(values)
	return values
}

// resolveRoot reads a root that holds a value.
func resolveRoot(name string, ctx *Context) (any, error) {
	switch name {
	case "$json":
		return anyMap(ctx.JSON), nil
	case "$binary":
		// An empty object without files, as in n8n and the Code node, so that
		// `Object.keys($binary).length` counts them.
		return anyMap(ctx.Binary), nil
	case "$input":
		return ctx.input(), nil
	case "$node":
		return nodeRootMap(ctx), nil
	case "$env":
		return envSource(ctx.Env), nil
	case "$execution":
		return map[string]any{
			"id":          ctx.Execution.ID,
			"mode":        ctx.Execution.Mode,
			"test":        ctx.Execution.Test,
			"resumeUrl":   ctx.Execution.ResumeURL,
			"approvalUrl": ctx.Execution.ApprovalURL,
			// n8n's own name for the form a Wait or Form node waits on.
			"resumeFormUrl": ctx.Execution.ResumeFormURL,
		}, nil
	case "$workflow":
		return map[string]any{
			"id":     ctx.Workflow.ID,
			"name":   ctx.Workflow.Name,
			"active": ctx.Workflow.Active,
		}, nil
	case "$itemIndex":
		return float64(ctx.ItemIndex), nil
	case "$runIndex":
		return float64(ctx.RunIndex), nil
	case "$prevNode":
		if ctx.Previous == nil {
			// The names are there, and read as nothing, as in n8n.
			return map[string]any{}, nil
		}
		return map[string]any{
			"name": ctx.Previous.Name, "outputIndex": float64(ctx.Previous.OutputIndex), "runIndex": float64(ctx.Previous.RunIndex),
		}, nil
	case "$vars":
		vars := make(map[string]any, len(ctx.Vars))
		for key, value := range ctx.Vars {
			vars[key] = value
		}
		return vars, nil
	case "$now":
		return dateValue{at: ctx.clock()}, nil
	case "$today":
		return dateValue{at: startOfDay(ctx.clock())}, nil
	case "$tool":
		if ctx.Tool == nil {
			return nil, fmt.Errorf("$tool is only available in a Human Review node, while an agent asks to use a tool")
		}
		return ctx.Tool, nil
	case "$response", "$request", "$pageCount":
		if ctx.Page == nil {
			return nil, fmt.Errorf("%s is only available in the settings of an HTTP Request that fetches more pages", name)
		}
		switch name {
		case "$response":
			return anyMap(ctx.Page.Response), nil
		case "$request":
			return anyMap(ctx.Page.Request), nil
		}
		return float64(ctx.Page.Count), nil
	case "$parameter":
		if !ctx.AllowRouting {
			return nil, fmt.Errorf("expression root %q is only available in a node pack's routing templates", name)
		}
		return anyMap(ctx.Parameters), nil
	case "$value":
		if !ctx.AllowRouting {
			return nil, fmt.Errorf("expression root %q is only available in a node pack's routing templates", name)
		}
		return ctx.Value, nil
	case "$credentials":
		if !ctx.AllowRouting {
			return nil, fmt.Errorf("expression root %q is only available in a node pack's routing templates", name)
		}
		// Only what the caller put here, which is only what the credential type
		// declared non-secret.
		fields := make(map[string]any, len(ctx.Credentials))
		for key, value := range ctx.Credentials {
			fields[key] = value
		}
		return fields, nil
	case "$items":
		return nil, fmt.Errorf("%s is a function and has to be called: %s(…)", name, name)
	default:
		if isFromAISpelling(name) {
			return nil, fmt.Errorf("%s is a function and has to be called: %s(…)", name, name)
		}
		return nil, unknownNameError(fmt.Sprintf("expression root %q is not supported", name))
	}
}

// callRoot reads a root that is a function.
func callRoot(name string, ctx *Context, args []any) (any, error) {
	switch name {
	case fromAIRoot:
		if ctx.FromAIArguments != nil {
			return fromAIArgument(ctx.FromAIArguments, args)
		}
		if !ctx.AllowFromAI {
			return nil, fmt.Errorf("$fromAI is only available in a parameter an AI agent fills; it has no value here")
		}
		if len(args) == 0 {
			return nil, fmt.Errorf("$fromAI needs a parameter name")
		}
		request := FromAIRequest{Name: jsString(args[0])}
		if len(args) > 1 && !isNullish(args[1]) {
			request.Description = jsString(args[1])
		}
		return request, nil
	case "$items":
		return legacyItems(ctx, args)
	default:
		return nil, fmt.Errorf("expression root %q is not supported", name)
	}
}

// fromAIArgument reads one agent-supplied argument for
// `$fromAI(key, description, type, default)`. The value is returned as the
// agent sent it, so whatever it spells stays data. A key present as null is
// null: the caller has already decided that is the argument's value, and
// reading past it to the fourth argument's source text would turn a json
// default of null into the string "null".
func fromAIArgument(arguments map[string]any, args []any) (any, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("$fromAI needs a parameter name")
	}
	key := jsString(args[0])
	if value, present := arguments[key]; present {
		return value, nil
	}
	if len(args) > 3 && !isNullish(args[3]) {
		return args[3], nil
	}
	return nil, fmt.Errorf("tool argument %q was not supplied and $fromAI(%q, …) declares no default", brief(key), brief(key))
}

// nodeRootValue resolves the `$('Name')` form.
func nodeRootValue(name string, ctx *Context) (any, error) {
	item, found := ctx.NodeItems[name]
	if !found {
		// A node that has not run yet is a mistake in the workflow, not an
		// absent field: naming a node that never produced anything cannot be
		// what the author meant, so it fails rather than resolving to nothing.
		return nil, noOutputError(fmt.Sprintf("$('%s')", brief(name)), name, ctx)
	}
	return nodeWrapper(name, item, ctx, ctx.NodeBranches[name]), nil
}

// legacyItems resolves `$items(name?, outputIndex?, runIndex?)`: the current
// node's input without a name, or the named node's items on one output, as
// n8n reads it: output 0 unless the second argument names another, and the
// node's latest run unless the third names one. Only the latest run is kept,
// so naming an earlier one is an error rather than the latest passed off as
// it; the Code node's $items says the same, in the same words.
func legacyItems(ctx *Context, args []any) (any, error) {
	if len(args) == 0 || isNullish(args[0]) {
		return ctx.input().all(), nil
	}
	name := jsString(args[0])
	item, found := ctx.NodeItems[name]
	if !found {
		return nil, noOutputError(fmt.Sprintf("$items('%s')", brief(name)), name, ctx)
	}
	output := 0
	if len(args) > 1 && truthy(args[1]) {
		index, ok := wholeIndex(args[1])
		if !ok {
			return nil, fmt.Errorf("$items() %s", noOutputMessage(name, brief(args[1])))
		}
		output = index
	}
	if len(args) > 2 && !IsUndefined(args[2]) {
		if message := runMessage(name, args[2], item.LatestRun()); message != "" {
			return nil, fmt.Errorf("$items() %s", message)
		}
	}
	start, count, ok := outputSlice(item.OutputLengths, len(item.Items), output)
	if !ok {
		return nil, fmt.Errorf("$items() %s", noOutputMessage(name, strconv.Itoa(output)))
	}
	return ctx.lister().of(item.list().slice(start, count)), nil
}

// itemAt is `$item(index)`: what some of the roots read for another item of this
// node. Asked for a node there, it is the item that the other one came from.
func (e *evaluator) itemAt(index int) (any, error) {
	input := e.ctx.input()
	items := input.items()
	// The tool of an agent is handed one item, whose index is its place among the
	// agent's.
	if (index < 0 || index >= len(items.data)) && (index != e.ctx.ItemIndex || len(items.data) == 0) {
		return nil, fmt.Errorf("$item(%d): this node has %d items, counted from 0", index, len(items.data))
	}
	other := *e.ctx
	if index != e.ctx.ItemIndex {
		if e.ctx.At != nil {
			other = e.ctx.At(index)
		} else {
			other.ItemIndex, other.JSON, other.Binary = index, items.data[index], nil
			if items.files != nil {
				other.Binary = items.files[index].Metadata()
			}
			// What the current item descends from says nothing of another one.
			other.NodeItems = make(map[string]NodeItem, len(e.ctx.NodeItems))
			for name, item := range e.ctx.NodeItems {
				item.Paired, item.PairedFiles, item.PairedBefore, item.LineageReason = nil, workflow.ItemFiles{}, false, "$item() knows it by its position alone"
				other.NodeItems[name] = item
			}
		}
		other.Lists, other.all = e.ctx.Lists, e.ctx.all
	}
	nodes := nodeRootMap(&other)
	if err := e.charge(len(other.NodeItems)); err != nil {
		return nil, err
	}
	for _, node := range nodes {
		if err := e.holdView(node); err != nil {
			return nil, err
		}
	}
	view := map[string]any{"$json": anyMap(other.JSON), "$binary": anyMap(other.Binary), "$node": nodes, "$itemIndex": float64(index)}
	return view, e.holdFields(len(nodes) + len(view))
}

// wrapItems is items as the grammar sees them, each with its `json` wrapper.
func wrapItems(items itemList) []any {
	wrapped := make([]any, 0, len(items.data))
	for index, entry := range items.data {
		var files workflow.ItemFiles
		if items.files != nil {
			files = items.files[index]
		}
		wrapped = append(wrapped, itemWrapper(entry, files))
	}
	return wrapped
}

// wholeIndex reads a number that can index a list: a whole number, not
// negative.
func wholeIndex(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || number < 0 || number != math.Trunc(number) || number > math.MaxInt32 {
		return 0, false
	}
	return int(number), true
}

// outputSlice is where output number output's items sit in a node's items:
// the start and the count. lengths holds each output's count in order; a
// node recorded without them (a checkpoint written before they existed) is
// read as having one output that holds every item. False means the node has
// no such output.
func outputSlice(lengths []int, total, output int) (int, int, bool) {
	if len(lengths) == 0 {
		return 0, total, output == 0
	}
	if output >= len(lengths) {
		return 0, 0, false
	}
	start := 0
	for _, length := range lengths[:output] {
		start += length
	}
	if start+lengths[output] > total {
		return 0, 0, false
	}
	return start, lengths[output], true
}

// noOutputMessage says a read named an output the node does not have. The
// Code node's runtime says the same.
func noOutputMessage(name, output string) string {
	return fmt.Sprintf("names output %s of node %q, which has no such output", output, name)
}

// runMessage checks the run a read names against the node's latest run,
// the only one kept: empty when it may be read (the latest, by its number
// or as n8n's -1), a refusal of an earlier run, or that there is no such
// run. The Code node's runtime words it the same.
func runMessage(name string, run any, latest int) string {
	index, whole := run.(float64)
	switch {
	case whole && (index == -1 || index == float64(latest)):
		return ""
	case whole && index >= 0 && index < float64(latest) && index == math.Trunc(index):
		return fmt.Sprintf("reads run %d of node %q, but only its latest run, %d, is kept", int(index), name, latest)
	}
	return fmt.Sprintf("names run %s of node %q, which has no such run", brief(run), name)
}

// nodeRootMap is the `$node` root: every completed node by display name.
func nodeRootMap(ctx *Context) map[string]any {
	nodes := make(map[string]any, len(ctx.NodeItems)+len(ctx.Nodes))
	for name, item := range ctx.NodeItems {
		nodes[name] = nodeWrapper(name, item, ctx, ctx.NodeBranches[name])
	}
	for name, item := range ctx.Nodes {
		if _, already := nodes[name]; already {
			continue
		}
		nodes[name] = itemWrapper(anyMap(item), workflow.ItemFiles{})
	}
	return nodes
}

// nodeWrapper exposes one node's output to the grammar.
//
// `.json` is the item the current item descends from — the paired item when the
// runtime established lineage, and otherwise the item at the same position,
// which is the same correspondence n8n uses. It used to be the FIRST item for
// every current item, which is silently wrong on any multi-item flow: a Split
// Out followed by `$node["Split Out"].json.v` repeated the first value three
// times instead of returning a, b, c.
//
// `.item` reads the paired-item lineage and refuses to fall back to the first
// item: returning the first item when lineage is unknown is correct only when
// every node processed exactly one item.
//
// `.all()`, `.first()` and `.last()` read one output, branch: the one the node
// being evaluated is connected to, as n8n reads it. They used to read every
// output joined, so after an IF `.last()` could answer with the other branch's
// item. A node recorded without its output lengths (a checkpoint written
// before they existed) cannot be split, and is read whole as it always was.
// A branch and a run can be named instead — `.all(1)`, `.first(0, -1)` —
// which nodeRead serves, as the Code node's read does.
func nodeWrapper(name string, item NodeItem, ctx *Context, branch int) map[string]any {
	current, files := item.JSON, item.Binary
	switch {
	case item.Paired != nil && !item.PairedBefore:
		current, files = item.Paired, item.PairedFiles.Metadata()
	case ctx.ItemIndex >= 0 && ctx.ItemIndex < len(item.Items):
		current, files = item.Items[ctx.ItemIndex], item.FilesAt(ctx.ItemIndex).Metadata()
	}
	value := itemWrapper(anyMap(current), workflow.ItemFiles{})
	value[fileKey] = files
	value[nodeReadKey] = nodeRead{
		name:    name,
		items:   item.list(),
		lengths: item.OutputLengths,
		latest:  item.LatestRun(),
		branch:  branch,
		listed:  new([]any),
		lists:   ctx.lister(),
	}
	if item.Paired != nil {
		value["item"] = itemWrapper(item.Paired, item.PairedFiles)
	} else {
		reason := item.LineageReason
		if reason == "" {
			reason = "lineage is not available for this node"
		}
		value["item"] = lineageError{reason: reason}
	}
	if item.Parameters != nil {
		value["params"] = item.Parameters
	}
	switch {
	case item.Context != nil:
		value[contextKey] = item.Context
	case item.ContextReason != "":
		value[contextKey] = lineageError{reason: item.ContextReason}
	}
	value["isExecuted"] = true
	return value
}

// input is the `$input` root for this context.
func (ctx *Context) input() inputSource {
	return inputSource{ports: ctx.Input, files: ctx.InputFiles, current: ctx.JSON, currentFiles: ctx.Binary, lists: ctx.lister()}
}

// location is the zone a workflow's clock reads: its own settings.timezone,
// then UTC. An unparseable zone is UTC rather than an error, because the
// compiler refuses unknown zones at save time and an execution that is already
// running should not fail on the clock.
func (ctx *Context) location() *time.Location {
	if ctx.Timezone == "" {
		return time.UTC
	}
	location := zones.get(ctx.Timezone)
	if location == nil {
		return time.UTC
	}
	return location
}

// Location is the zone this context's dates are in, for whoever reads a date
// beside the ones an expression made.
func (ctx *Context) Location() *time.Location { return ctx.location() }

// clock is the instant `$now` and `$today` read. One instant per evaluation, so
// two expressions in the same parameter tree cannot disagree about the time.
func (ctx *Context) clock() time.Time {
	ctx.stopClock()
	return ctx.Now.In(ctx.location())
}

// stopClock pins the context's clock to the present, unless the caller pinned
// it. Whatever evaluates more than one expression, or one that may name `$now`
// twice, stops the clock before the first.
func (ctx *Context) stopClock() {
	if ctx.Now.IsZero() {
		ctx.Now = time.Now()
	}
}
