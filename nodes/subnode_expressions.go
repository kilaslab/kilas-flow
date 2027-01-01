package nodes

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Expressions in the fields of a sub-node: an MCP server, a vector store and
// its embeddings, a reranker, a text splitter, an output parser.
//
// A sub-node runs before the trigger, so `{{ $json.tenant }}` has no item to
// read there. Like a chat model with expressions (model_expressions.go), it
// hands its fields on as they are written, with the sub-nodes connected to it,
// and the node that uses it reads them for each item it works on. A sub-node
// without an expression is described at once, as it always was.

// subNodeConnectedKey holds, in the descriptor of a sub-node that is handed on
// as written, the descriptors that were connected to it, by port.
const subNodeConnectedKey = "connected"

// writtenSubNode is what a sub-node with expressions emits: itself, unread.
func writtenSubNode(ctx context.Context, ir workflow.IRNode, kind string, input workflow.NodeInput) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credentials := make(map[string]any, len(ir.Credentials))
	for typeID, id := range ir.Credentials {
		credentials[typeID] = id
	}
	connected := map[string]any{}
	for port, items := range input {
		var descriptors []any
		for _, descriptor := range descriptorsFrom(items) {
			descriptors = append(descriptors, descriptor)
		}
		if len(descriptors) > 0 {
			connected[port] = descriptors
		}
	}
	descriptor := map[string]any{
		"kind": kind, "nodeName": ir.Name, "nodeId": ir.ID, modelNodeTypeKey: ir.Type,
		modelWrittenKey: cloneMap(ir.Parameters), modelCredentialsKey: credentials, subNodeConnectedKey: connected,
	}
	// A tool's name is known now, for a Human Review and for the check on two
	// tools with one name. What an MCP server lists is not.
	switch kind {
	case toolKindVectorStore, toolKindVectorStoreAnswer, toolKindWikipedia, toolKindSerpAPI, toolKindThink, toolKindCode:
		if !holdsExpression(ir.Parameters["toolName"]) {
			descriptor["name"] = toolNameFor(ir)
		}
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// orWritten runs the executor of a sub-node whose fields hold no expression,
// and hands on one whose fields do.
func orWritten(kind string, describe engine.ExecutorFunc) engine.ExecutorFunc {
	return func(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		if holdsExpression(ir.Parameters) {
			return writtenSubNode(ctx, ir, kind, input)
		}
		return describe(ctx, ir, input, request)
	}
}

// readsItem reports whether a descriptor is, or carries, a sub-node that has to
// be read for each item. A chat model is not one (resolveWrittenModel), nor is
// an agent, which reads what is connected to it itself.
func readsItem(descriptor map[string]any) bool {
	if descriptor == nil || textValue(descriptor["kind"], "") == modelKind {
		return false
	}
	if _, written := descriptor[modelWrittenKey]; written {
		return true
	}
	for _, key := range []string{"store", "tool"} {
		if inner, carries := descriptor[key].(map[string]any); carries && readsItem(inner) {
			return true
		}
	}
	return false
}

// portsReadItem reports whether a sub-node on one of a node's ports does.
func portsReadItem(input workflow.NodeInput) bool {
	for port, items := range input {
		if port != "main" && port != "document" && slices.ContainsFunc(descriptorsFrom(items), readsItem) {
			return true
		}
	}
	return false
}

// subNodeReader reads the sub-nodes that were handed on as written.
type subNodeReader struct {
	// executor runs the kinds that an agent's own tools are made with. It is nil
	// where only the others can be connected.
	executor *AgentExecutor
	request  engine.Request
	// sessions are those of the item that the sub-nodes are read for.
	sessions *mcpSessions
}

// read gives the descriptors that a sub-node comes to for one item: several
// from an MCP server, which has one for each tool, and one from the others.
// scope is the item's, as the asking node's own expressions see it.
func (reader subNodeReader) read(ctx context.Context, descriptor map[string]any, scope expression.Context) ([]map[string]any, error) {
	if !readsItem(descriptor) {
		return []map[string]any{descriptor}, nil
	}
	if _, written := descriptor[modelWrittenKey]; written {
		return reader.describe(ctx, descriptor, scope)
	}
	if textValue(descriptor["kind"], "") == toolKindReview {
		return reader.readReviewed(ctx, descriptor, scope)
	}
	store, _ := descriptor["store"].(map[string]any)
	read, err := reader.readOne(ctx, store, scope)
	if err != nil {
		return nil, err
	}
	descriptor = maps.Clone(descriptor)
	descriptor["store"] = read
	return []map[string]any{descriptor}, nil
}

// readOne is read for a slot that takes one sub-node.
func (reader subNodeReader) readOne(ctx context.Context, descriptor map[string]any, scope expression.Context) (map[string]any, error) {
	read, err := reader.read(ctx, descriptor, scope)
	if err != nil {
		return nil, err
	}
	if len(read) != 1 {
		return nil, fmt.Errorf("node %q: gave %d descriptors where one is used", textValue(descriptor["nodeName"], ""), len(read))
	}
	return read[0], nil
}

// readPorts is a node's input with every sub-node on its ports read.
func (reader subNodeReader) readPorts(ctx context.Context, input workflow.NodeInput, scope expression.Context) (workflow.NodeInput, error) {
	if !portsReadItem(input) {
		return input, nil
	}
	input = maps.Clone(input)
	for port, items := range input {
		if port == "main" || port == "document" || !slices.ContainsFunc(descriptorsFrom(items), readsItem) {
			continue
		}
		var read []workflow.Item
		for _, descriptor := range descriptorsFrom(items) {
			found, err := reader.read(ctx, descriptor, scope)
			if err != nil {
				return nil, err
			}
			for _, descriptor := range found {
				read = append(read, workflow.Item{JSON: map[string]any{descriptorKey: descriptor}})
			}
		}
		input[port] = read
	}
	return input, nil
}

// describe works a written sub-node out and runs the executor that describes
// one without expressions.
func (reader subNodeReader) describe(ctx context.Context, descriptor map[string]any, scope expression.Context) ([]map[string]any, error) {
	kind, nodeType := textValue(descriptor["kind"], ""), textValue(descriptor[modelNodeTypeKey], "")
	name := textValue(descriptor["nodeName"], nodeType)
	written, _ := descriptor[modelWrittenKey].(map[string]any)
	// The labels name places in the parameters of the node that asks.
	scope.ParameterLabel = nil
	parameters, err := expression.Resolve(written, scope)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", name, err)
	}
	if err := namesItsPlace(written, parameters, scope); err != nil {
		return nil, fmt.Errorf("node %q: %w", name, err)
	}
	parameters = cloneMap(parameters)
	if err := numericSettings(subNodeNumbers, parameters, mapValue(parameters[modelOptionsKey])); err != nil {
		return nil, fmt.Errorf("node %q: %w", name, err)
	}
	ir := workflow.IRNode{
		ID: textValue(descriptor["nodeId"], ""), Name: name, Type: nodeType, Parameters: parameters, Credentials: map[string]string{},
	}
	for typeID, id := range mapValue(descriptor[modelCredentialsKey]) {
		ir.Credentials[typeID] = textValue(id, "")
	}
	input := workflow.NodeInput{}
	for port, raw := range mapValue(descriptor[subNodeConnectedKey]) {
		descriptors, _ := raw.([]any)
		for _, attached := range descriptors {
			input[port] = append(input[port], workflow.Item{JSON: map[string]any{descriptorKey: attached}})
		}
	}
	if input, err = reader.readPorts(ctx, input, scope); err != nil {
		return nil, err
	}

	describe := reader.describer(kind, ir)
	if describe == nil {
		// The descriptor may not have come from a node (pinned data, an import),
		// so a node that would do something else than describe itself is not run.
		return nil, fmt.Errorf("node %q: %q cannot be used here", name, nodeType)
	}
	output, err := describe(ctx, ir, input, reader.request)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 {
		return nil, nil
	}
	return descriptorsFrom(output[0]), nil
}

// describer is what describes a sub-node whose parameters are values, nil when
// it is not of the kind it says it is.
func (reader subNodeReader) describer(kind string, ir workflow.IRNode) engine.ExecutorFunc {
	switch kind {
	case embeddingsDescriptorKind:
		if ir.Type == EmbeddingsNodeType {
			return func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
				return workflow.NodeOutput{{embeddingsDescriptorItem(ir)}}, nil
			}
		}
		if _, known := providerEmbeddingsByNodeType(ir.Type); known {
			return executeProviderEmbeddings
		}
	case parserDescriptorKind:
		if ir.Type == OutputParserNodeType {
			return executeOutputParser
		}
	case rerankerDescriptorKind:
		if ir.Type == RerankerCohereNodeType {
			return executeRerankerCohere
		}
	case splitterDescriptorKind:
		if err := validateSplitterSizes(workflow.Node{Parameters: ir.Parameters}); err != nil {
			return refuses(ir, err)
		}
		switch ir.Type {
		case TextSplitterNodeType:
			return executeTextSplitter
		case CharacterTextSplitterNodeType:
			return executeCharacterTextSplitter
		case TokenTextSplitterNodeType:
			return executeTokenTextSplitter
		}
	}
	if reader.executor == nil {
		return nil
	}
	switch kind {
	case toolKindWikipedia:
		if ir.Type == WikipediaToolNodeType {
			return executeWikipediaTool
		}
	case toolKindSerpAPI:
		if ir.Type == SerpAPIToolNodeType {
			return executeSerpAPITool
		}
	case toolKindThink:
		if ir.Type == ThinkToolNodeType {
			return executeThinkTool
		}
	case toolKindCode:
		if ir.Type == CodeToolNodeType {
			return executeCodeToolDescriptor
		}
	case toolKindVectorStoreAnswer:
		if ir.Type == VectorStoreToolNodeType {
			return executeVectorStoreTool
		}
	case retrieverDescriptorKind:
		if ir.Type == RetrieverVectorStoreNodeType {
			return executeRetrieverVectorStore
		}
	case toolKindMCP:
		if ir.Type == MCPClientToolNodeType && reader.sessions != nil {
			return func(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
				return reader.executor.mcp.describe(ctx, ir, request, reader.sessions)
			}
		}
	case toolKindVectorStore, vectorStoreSourceKind:
		if written, is := storeDescriptorKind(ir.Parameters); !is || written != kind {
			return nil
		}
		switch ir.Type {
		case VectorStoreNodeType:
			return (&VectorStoreExecutor{store: reader.executor.vectors}).run
		case VectorStorePGVectorNodeType:
			return (&VectorStorePGVectorExecutor{}).run
		case VectorStoreQdrantNodeType:
			return (&VectorStoreQdrantExecutor{}).run
		case VectorStoreSupabaseNodeType:
			return (&VectorStoreSupabaseExecutor{}).run
		case VectorStorePineconeNodeType:
			return (&VectorStorePineconeExecutor{}).describe
		}
	}
	return nil
}

// refuses is a describer that has found what is wrong.
func refuses(ir workflow.IRNode, err error) engine.ExecutorFunc {
	return func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
}

// storeDescriptorKind is the descriptor a vector store emits in the modes in
// which it is a sub-node.
func storeDescriptorKind(parameters map[string]any) (string, bool) {
	switch vectorStoreModeOf(parameters) {
	case VectorModeRetrieveAsTool:
		return toolKindVectorStore, true
	case VectorModeRetrieve:
		return vectorStoreSourceKind, true
	}
	return "", false
}

// subNodeNumbers are the settings that data from a form or a sheet gives as
// text.
var subNodeNumbers = []string{
	"topK", "requestTimeoutSeconds", "timeout", "dimensions", "batchSize", "chunkSize", "chunkOverlap", ai.OutputParserRetriesKey,
}

// subNodePlaces are the fields that say where a sub-node looks, what it asks and
// what it lets an agent use, each with its label. Left empty, they mean a default
// or no limit.
var subNodePlaces = map[string]string{
	"collection": "Collection", "tableName": "Table name", "qdrantCollection": "Collection",
	"pineconeIndex": "Pinecone index", "pineconeNamespace": "Namespace", "queryName": "Query name",
	"metadataFilter": "Metadata filter", "searchFilterJson": "Search filter",
	"serverUrl": "Server URL", "tools": "Tools to expose", "excludeTools": "Tools to hide",
	"model": "Model", "modelName": "Model", "baseUrl": "Base URL", "endpointUrl": "Endpoint URL",
}

// subNodeFilters are those of them that hold a filter.
var subNodeFilters = []string{"metadataFilter", "searchFilterJson"}

// namesItsPlace refuses such a field when an expression in it came to nothing for
// the item, or a part of one did: a search would answer from a place that is
// somebody else's or everybody's, a text would go to a provider nobody chose, and
// an agent would have every tool of a server.
func namesItsPlace(written, resolved map[string]any, scope expression.Context) error {
	for _, holder := range [][2]map[string]any{{written, resolved}, {mapValue(written[modelOptionsKey]), mapValue(resolved[modelOptionsKey])}} {
		for _, key := range slices.Sorted(maps.Keys(subNodePlaces)) {
			authored, value := holder[0][key], holder[1][key]
			if locator, is := property.ReadLocator(authored); is && !expression.IsExpression(authored) {
				authored = locator.Value
				read, _ := property.ReadLocator(value)
				value = read.Value
			}
			text := strings.TrimSpace(textValue(value, ""))
			if expression.IsExpression(authored) && text == "" {
				return fmt.Errorf("the expression in %s gave nothing for this item", subNodePlaces[key])
			}
			if slices.Contains(subNodeFilters, key) {
				if err := refuseOpenFilter(authored, value, subNodePlaces[key], scope); err != nil {
					return err
				}
				continue
			}
			if !expression.IsExpression(authored) {
				continue
			}
			if lacksPart(originsIn(authored, scope)) {
				return sharedKey(subNodePlaces[key], text)
			}
		}
	}
	return nil
}

// readReviewed reads the tools behind a Human Review. Each is asked about,
// unless the node names the ones that are and this is not among them.
func (reader subNodeReader) readReviewed(ctx context.Context, review map[string]any, scope expression.Context) ([]map[string]any, error) {
	wrapped, _ := review["tool"].(map[string]any)
	tools, err := reader.read(ctx, wrapped, scope)
	if err != nil {
		return nil, err
	}
	only, _ := review[reviewOnlyKey].([]any)
	read := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		if len(only) > 0 && !slices.Contains(only, any(textValue(tool["name"], ""))) {
			read = append(read, tool)
			continue
		}
		asked := maps.Clone(review)
		asked["name"], asked["nodeName"], asked["tool"] = tool["name"], tool["nodeName"], tool
		read = append(read, asked)
	}
	return read, nil
}

// reviewedToolsExist refuses a Human Review that names a tool which the servers
// of this item do not list, as the node itself does for the tools it knows:
// nobody would be asked about the one that was meant.
func reviewedToolsExist(written, read []map[string]any) error {
	for _, review := range written {
		for ; review != nil; review, _ = review["tool"].(map[string]any) {
			expected, _ := review[reviewExpectsKey].([]any)
			for _, name := range expected {
				if !slices.ContainsFunc(read, func(tool map[string]any) bool { return reviewAsksAbout(tool, review["reviewNode"], name) }) {
					names := make([]string, len(read))
					for position, tool := range read {
						names[position] = textValue(tool["name"], "")
					}
					return unknownReviewedTool(textValue(review["reviewNode"], ""), textValue(name, ""), names)
				}
			}
		}
	}
	return nil
}

// reviewAsksAbout reports whether the review node asks before the tool runs.
func reviewAsksAbout(tool map[string]any, reviewNode, name any) bool {
	for ; textValue(tool["kind"], "") == toolKindReview; tool, _ = tool["tool"].(map[string]any) {
		if tool["reviewNode"] == reviewNode && tool["name"] == name {
			return true
		}
	}
	return false
}

// toolDescription is the description in a tool's descriptor. An expression is
// handed on as it is, for connectedTools to read for each item.
func toolDescription(ir workflow.IRNode) any {
	written := ir.Parameters["toolDescription"]
	if expression.IsExpression(written) {
		return written
	}
	return textValue(written, "")
}

// toolParameters are the parameters in a tool's descriptor, whose expressions
// each call reads. That of the description is read before, and not again.
func toolParameters(ir workflow.IRNode) map[string]any {
	parameters := cloneMap(ir.Parameters)
	if expression.IsExpression(parameters["toolDescription"]) {
		delete(parameters, "toolDescription")
	}
	return parameters
}

// writtenDescription is the expression in the description of a tool, or of the
// one behind a Human Review. It is nil for a fixed description.
func writtenDescription(descriptor map[string]any) any {
	for ; descriptor != nil; descriptor, _ = descriptor["tool"].(map[string]any) {
		if expression.IsExpression(descriptor["description"]) {
			return descriptor["description"]
		}
	}
	return nil
}

// describedAs is the tool with the description it has for an item.
func describedAs(tool ai.Tool, description string) (ai.Tool, error) {
	switch typed := tool.(type) {
	case *httpRequestTool:
		copied := *typed
		copied.description = description
		return &copied, nil
	case *workflowTool:
		copied := *typed
		copied.description = description
		return &copied, nil
	case *calculatorTool:
		copied := *typed
		copied.description = description
		return &copied, nil
	case *datastoreTool:
		copied := *typed
		copied.description = description
		return &copied, nil
	case *formTool:
		copied := *typed
		copied.description = description
		return &copied, nil
	case *agentTool:
		copied := *typed
		copied.description = description
		return &copied, nil
	case *reviewedTool:
		behind, err := describedAs(typed.tool, description)
		if err != nil {
			return nil, err
		}
		copied := *typed
		copied.tool = behind
		return &copied, nil
	}
	return nil, fmt.Errorf("tool %q: its description cannot be an expression here", tool.Definition().Name)
}

// connectedTools are the tools on a node's port, made ready once for all the
// items the node works on. Only those that read the item are made for each, and
// a description that does is read for each.
type connectedTools struct {
	reader subNodeReader
	node   workflow.IRNode
	build  func(ctx context.Context, ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, error)
	// descriptors are what is connected, and ready the tool each makes, nil for
	// one that reads the item.
	descriptors []map[string]any
	ready       []ai.Tool
	// readItem says that there is one that does, or whose description does, and
	// sources, when there is none, the node that each tool comes from.
	readItem bool
	sources  map[string]string
	// lists are the tools of the MCP servers that items named.
	lists mcpLists
}

// connectTools makes the connected tools ready. Two tools under one name are
// refused here, while no model call has been made.
func (executor *AgentExecutor) connectTools(ctx context.Context, ir workflow.IRNode, items []workflow.Item, request engine.Request,
	build func(ctx context.Context, ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, error),
) (*connectedTools, error) {
	tools := &connectedTools{node: ir, build: build, descriptors: descriptorsFrom(items)}
	tools.reader = subNodeReader{executor: executor, request: request}
	if err := CheckDuplicateToolNames(tools.descriptors); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	for _, descriptor := range tools.descriptors {
		if readsItem(descriptor) {
			tools.ready, tools.readItem = append(tools.ready, nil), true
			continue
		}
		tool, err := build(ctx, ir, descriptor, request)
		if err != nil {
			return nil, err
		}
		tools.ready = append(tools.ready, tool)
		tools.readItem = tools.readItem || writtenDescription(descriptor) != nil
	}
	if !tools.readItem {
		tools.sources = toolSources(tools.ready, tools.descriptors)
	}
	return tools, nil
}

func toolSources(tools []ai.Tool, descriptors []map[string]any) map[string]string {
	sources := make(map[string]string, len(tools))
	for position, tool := range tools {
		sources[tool.Definition().Name] = textValue(descriptors[position]["nodeName"], "")
	}
	return sources
}

// sessions are new ones for the MCP servers of one item. The caller closes them
// when the item is done.
func (tools *connectedTools) sessions() *mcpSessions {
	return newMCPSessions(tools.reader.executor.mcp, &tools.lists)
}

// forItem are the tools for one item, bound to it and to its sessions, and the
// node that each tool comes from.
func (tools *connectedTools) forItem(ctx context.Context, item workflow.Item, input workflow.NodeInput, index int, sessions *mcpSessions) ([]ai.Tool, map[string]string, error) {
	// An agent that is a tool itself knows only the item it was called for.
	items := input["main"]
	if index >= len(items) {
		items = nil
	}
	if !tools.readItem {
		return bindToolsToItem(tools.ready, item, index, items, sessions), tools.sources, nil
	}
	reader := tools.reader
	reader.sessions = sessions
	var descriptors []map[string]any
	var made []ai.Tool
	read := item
	if read.JSON == nil {
		read.JSON = map[string]any{}
	}
	scope := expressionContext(read, input, reader.request, index)
	for position, descriptor := range tools.descriptors {
		if tool := tools.ready[position]; tool != nil {
			if written := writtenDescription(descriptor); written != nil {
				description, err := expression.Resolve(map[string]any{"toolDescription": written}, scope)
				if err == nil {
					tool, err = describedAs(tool, textValue(description["toolDescription"], ""))
				}
				if err != nil {
					return nil, nil, fmt.Errorf("node %q: %w", textValue(descriptor["nodeName"], ""), err)
				}
			}
			descriptors, made = append(descriptors, descriptor), append(made, tool)
			continue
		}
		read, err := reader.read(ctx, descriptor, scope)
		if err != nil {
			return nil, nil, err
		}
		for _, descriptor := range read {
			tool, err := tools.build(ctx, tools.node, descriptor, reader.request)
			if err != nil {
				return nil, nil, err
			}
			descriptors, made = append(descriptors, descriptor), append(made, tool)
		}
	}
	if err := CheckDuplicateToolNames(descriptors); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", tools.node.Name, err)
	}
	if err := reviewedToolsExist(tools.descriptors, descriptors); err != nil {
		return nil, nil, err
	}
	return bindToolsToItem(made, item, index, items, sessions), toolSources(made, descriptors), nil
}

// pauses reports whether one of the tools can wait for a person.
func (tools *connectedTools) pauses() bool {
	for position, descriptor := range tools.descriptors {
		if pausing, can := tools.ready[position].(ai.PausingTool); can && pausing.Pauses() {
			return true
		}
		if textValue(descriptor["kind"], "") == toolKindReview {
			return true
		}
	}
	return false
}
