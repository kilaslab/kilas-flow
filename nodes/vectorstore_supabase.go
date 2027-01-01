// The Supabase Vector Store: documents and their vectors in a table of the
// customer's own Supabase project, reached over its REST API (PostgREST).
//
// The table and the matching function follow the layout Supabase documents
// for LangChain stores, which is what n8n's Supabase Vector Store writes and
// reads: a row is content, metadata (jsonb) and embedding (vector), and a
// search is one call to a SQL function, match_documents by default, that takes
// query_embedding, match_count and a jsonb filter and answers rows with a
// similarity. This node never creates the table or the function.
//
// The credential's key is Supabase's service role or a secret key, which
// bypasses row-level security. It is sent to the credential's own project
// host only: every call resolves the credential, builds its URL from the
// credential's host, and is refused before anything is sent when the host is
// outside the credential's scope; a redirect off that scope stops the chain.
// The table and function names travel in the URL path, so both must be
// simple identifiers: a name cannot add a path segment or a query string.
package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Supabase Vector Store identity.
const (
	VectorStoreSupabaseExecutorID = "core.vectorStoreSupabase"
	VectorStoreSupabaseNodeType   = "kilasflow.vectorStoreSupabase"
	// SupabaseCredentialType is n8n's credential ID, so an imported store
	// asks for the type it was authored against.
	SupabaseCredentialType = "supabaseApi"
	// DefaultSupabaseTable and DefaultSupabaseQueryName are the names
	// Supabase's own guide creates, and n8n's defaults.
	DefaultSupabaseTable     = "documents"
	DefaultSupabaseQueryName = "match_documents"
	// SupabaseInsertBatchSize is how many rows one insert request carries.
	// A large document set goes in several requests rather than one body
	// the API gateway may refuse.
	SupabaseInsertBatchSize = 500
)

// supabaseBackend names this store in a retrieve or retrieve-as-tool
// descriptor.
const supabaseBackend = "supabase"

// supabaseIdentifier is a table or function name: an unquoted PostgreSQL
// identifier, at most 63 bytes. Nothing in it can be a slash, a dot, a
// question mark or a percent sign, so it is one path segment and only that.
var supabaseIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

func vectorStoreSupabaseNode() node.Definition {
	return node.Definition{
		Type:        VectorStoreSupabaseNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: SupabaseCredentialType, Required: true}},
		DisplayName: "Supabase Vector Store",
		Description: "Inserts and retrieves vectors in a table of your Supabase project through its REST API. " +
			"The table and its match function must already exist; this node never creates them.",
		Category:  "AI",
		Group:     []node.NodeGroup{node.GroupTransform},
		Icon:      &node.NodeIcon{Light: "builtin:zap"},
		IconColor: "#3ecf8e",
		Subtitle:  "{{ $parameter.mode }}",
		Inputs:    mainInput(),
		Outputs:   mainOutput(),
		PortsFor:  vectorStorePortsFor,
		Parameters: []node.PropertyDefinition{
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: VectorModeInsert,
				Options: []node.PropertyOption{
					{Label: "Insert documents", Value: VectorModeInsert},
					{Label: "Get many", Value: VectorModeGetMany},
					{Label: "Retrieve as tool", Value: VectorModeRetrieveAsTool},
					{Label: "Retrieve (for vector store tool)", Value: VectorModeRetrieve},
				},
			},
			{
				Key: "tableName", Label: "Table name", Kind: node.PropertyResourceLocator, Required: true,
				Description: "An existing table with content (text), metadata (jsonb) and embedding (vector) columns.",
				Default:     property.WriteLocator(property.Locator{Mode: "id", Value: DefaultSupabaseTable}),
				Modes: []node.PropertyMode{{
					Name: "id", Label: "By name", Kind: node.PropertyString, Placeholder: DefaultSupabaseTable,
					Pattern: supabaseIdentifier.String(), PatternHint: "A table name: letters, digits and underscores.",
				}},
			},
			{
				Key: "queryName", Label: "Query name", Kind: node.PropertyString, Default: DefaultSupabaseQueryName,
				Description: "The SQL function that ranks rows: it takes query_embedding, match_count and filter, and returns rows with a similarity.",
			},
			{
				Key: "metadataFilter", Label: "Metadata filter", Kind: node.PropertyJSON,
				Description: "A JSON object every match's metadata must contain, for example {\"source\": \"handbook\"}. Passed to the query function as its filter.",
			},
			{
				Key: "toolName", Label: "Tool name", Kind: node.PropertyString,
				Description: "Name the agent calls when mode is retrieve-as-tool.",
			},
			{
				Key: "toolDescription", Label: "Tool description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2},
				Description: "What the tool retrieves, written for the model.",
			},
			{
				Key: "topK", Label: "Limit", Kind: node.PropertyNumber, Default: float64(DefaultVectorTopK),
				Description: fmt.Sprintf("How many matches Get many or a tool call returns, from 1 to %d.", MaxVectorTopK),
			},
			useRerankerProperty("Limit"),
			vectorResultsProperty(),
			{
				Key: "query", Label: "Prompt", Kind: node.PropertyString,
				Description: "The text Get many searches for, embedded by the connected Embeddings sub-node. Left empty, the first input item's text is used.",
			},
			{
				Key: "includeDocumentMetadata", Label: "Include metadata", Kind: node.PropertyBoolean, Default: true,
				Description: "Return each match's metadata beside its text.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     VectorStoreSupabaseExecutorID,
		Validate:       withRerankerValidation(validateVectorStoreSupabase),
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Vector Stores"}}},
	}
}

// validateVectorStoreSupabase refuses at save time what the run would refuse:
// no credential, a mode this store does not run, a literal table or function
// name that is not a plain identifier, a limit out of range and a filter that
// is not an object. A name written as an expression is judged when it runs.
func validateVectorStoreSupabase(n workflow.Node) error {
	if strings.TrimSpace(n.Credentials[SupabaseCredentialType]) == "" {
		return fmt.Errorf("a Supabase credential is required")
	}
	switch mode := vectorStoreModeOf(n.Parameters); mode {
	case VectorModeInsert, VectorModeGetMany, VectorModeRetrieveAsTool, VectorModeRetrieve:
	default:
		return fmt.Errorf("mode must be %q, %q, %q or %q, got %q",
			VectorModeInsert, VectorModeGetMany, VectorModeRetrieveAsTool, VectorModeRetrieve, mode)
	}
	if table, literal := supabaseLiteralName(n.Parameters["tableName"]); literal && table != "" {
		if err := checkSupabaseIdentifier(table, "tableName"); err != nil {
			return err
		}
	}
	if queryName, literal := supabaseLiteralName(n.Parameters["queryName"]); literal && queryName != "" {
		if err := checkSupabaseIdentifier(queryName, "queryName"); err != nil {
			return err
		}
	}
	if raw, present := n.Parameters["topK"]; present && raw != nil {
		if _, isNumber := raw.(float64); isNumber {
			if _, err := vectorToolTopK(raw); err != nil {
				return err
			}
		}
	}
	if raw := n.Parameters["metadataFilter"]; raw != nil && !isExpressionValue(raw) {
		if _, err := vectorObject(raw); err != nil {
			return fmt.Errorf("metadataFilter must be a JSON object")
		}
	}
	return nil
}

// supabaseLiteralName reads a name the way it is stored: a plain string or a
// resource locator holding one. It reports false for an expression, which
// has no name until it runs.
func supabaseLiteralName(raw any) (string, bool) {
	if raw == nil || isExpressionValue(raw) {
		return "", false
	}
	if locator, ok := property.ReadLocator(raw); ok {
		if text, isText := locator.Value.(string); isText {
			if strings.Contains(text, "{{") {
				return "", false
			}
			return strings.TrimSpace(text), true
		}
		if locator.Value == nil {
			return "", true
		}
		return "", false
	}
	if text, isText := raw.(string); isText {
		if strings.Contains(text, "{{") {
			return "", false
		}
		return strings.TrimSpace(text), true
	}
	return "", false
}

// isExpressionValue reports an expression marker object or a string that
// holds a template, which only the run can resolve.
func isExpressionValue(raw any) bool {
	switch typed := raw.(type) {
	case string:
		return strings.Contains(typed, "{{")
	case map[string]any:
		if _, locator := typed[property.LocatorSentinel]; locator {
			return false
		}
		_, hasMode := typed["mode"]
		_, hasValue := typed["value"]
		return hasMode && hasValue
	}
	return false
}

func checkSupabaseIdentifier(name, field string) error {
	if !supabaseIdentifier.MatchString(name) {
		return fmt.Errorf("%s must be a plain table or function name (letters, digits and underscores, at most 63), got %q", field, name)
	}
	return nil
}

// supabaseStoreConfig is one store's resolved configuration.
type supabaseStoreConfig struct {
	table, queryName, credentialID string
	topK                           int
	filter                         map[string]any
	includeMetadata                bool
}

// parseSupabaseStore reads and checks the node's parameters as they stand
// at run time, after expressions resolved.
func parseSupabaseStore(ir workflow.IRNode) (supabaseStoreConfig, error) {
	cfg := supabaseStoreConfig{
		credentialID:    strings.TrimSpace(ir.Credentials[SupabaseCredentialType]),
		includeMetadata: boolParameter(ir.Parameters["includeDocumentMetadata"], true),
		topK:            DefaultVectorTopK,
	}
	if cfg.credentialID == "" {
		return cfg, fmt.Errorf("a Supabase credential is required")
	}
	table, err := supabaseRunName(ir.Parameters["tableName"], DefaultSupabaseTable, "tableName")
	if err != nil {
		return cfg, err
	}
	queryName, err := supabaseRunName(ir.Parameters["queryName"], DefaultSupabaseQueryName, "queryName")
	if err != nil {
		return cfg, err
	}
	cfg.table, cfg.queryName = table, queryName
	if raw, present := ir.Parameters["topK"]; present && raw != nil {
		if cfg.topK, err = vectorToolTopK(raw); err != nil {
			return cfg, err
		}
	}
	filter, err := vectorObject(ir.Parameters["metadataFilter"])
	if err != nil {
		return cfg, fmt.Errorf("metadataFilter must be a JSON object")
	}
	cfg.filter = filter
	return cfg, nil
}

// supabaseRunName is a table or function name at run time: empty means the
// default, and anything else must be a plain identifier.
func supabaseRunName(raw any, fallback, field string) (string, error) {
	var name any = raw
	if locator, ok := property.ReadLocator(raw); ok {
		name = locator.Value
	}
	switch typed := name.(type) {
	case nil:
		return fallback, nil
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return fallback, nil
		}
		if err := checkSupabaseIdentifier(trimmed, field); err != nil {
			return "", err
		}
		return trimmed, nil
	default:
		return "", fmt.Errorf("%s must be a table or function name, not %T", field, name)
	}
}

// VectorStoreSupabaseExecutor runs the Supabase Vector Store.
type VectorStoreSupabaseExecutor struct {
	embedder *EmbeddingsExecutor
	rest     supabaseREST
}

// NewVectorStoreSupabaseExecutor builds the store over the deployment's
// outbound policy, embedding with the given executor.
func NewVectorStoreSupabaseExecutor(policy safehttp.Policy, embedder *EmbeddingsExecutor) *VectorStoreSupabaseExecutor {
	return &VectorStoreSupabaseExecutor{embedder: embedder, rest: newSupabaseREST(policy)}
}

// Execute implements engine.Executor.
func (executor *VectorStoreSupabaseExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return withStoreParameters(ctx, ir, input, request, func(ir workflow.IRNode, input workflow.NodeInput) (workflow.NodeOutput, error) {
		return executor.run(ctx, ir, input, request)
	})
}

// run is Execute with every parameter a value.
func (executor *VectorStoreSupabaseExecutor) run(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := parseSupabaseStore(ir)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	switch mode := vectorStoreModeOf(ir.Parameters); mode {
	case VectorModeRetrieveAsTool:
		return executor.emitTool(ir, cfg, input)
	case VectorModeRetrieve:
		return retrieveDescriptor(ir, input, supabaseSourceFields(ir, cfg, input))
	case VectorModeGetMany:
		return executor.search(ctx, ir, cfg, input, request)
	case VectorModeInsert:
		return executor.insert(ctx, ir, cfg, input, request)
	default:
		return nil, fmt.Errorf("node %q: the Supabase Vector Store does not run mode %q", ir.Name, mode)
	}
}

// supabaseSourceFields describes the store for whatever queries it later:
// the table, the function, the filter, the credential by id (never its key)
// and the embeddings that turn a question into a vector.
func supabaseSourceFields(ir workflow.IRNode, cfg supabaseStoreConfig, input workflow.NodeInput) map[string]any {
	fields := map[string]any{
		"nodeName":                ir.Name,
		"backend":                 supabaseBackend,
		"tableName":               cfg.table,
		"queryName":               cfg.queryName,
		"credentialId":            cfg.credentialID,
		"includeDocumentMetadata": cfg.includeMetadata,
	}
	if cfg.filter != nil {
		fields["metadataFilter"] = cfg.filter
	}
	if embeddings := embeddingsDescriptorOf(input["embedding"]); embeddings != nil {
		fields["embeddings"] = embeddings
	}
	return fields
}

func (executor *VectorStoreSupabaseExecutor) emitTool(ir workflow.IRNode, cfg supabaseStoreConfig, input workflow.NodeInput) (workflow.NodeOutput, error) {
	descriptor := supabaseSourceFields(ir, cfg, input)
	if err := withStoreReranker(ir, input, descriptor); err != nil {
		return nil, err
	}
	if descriptor["embeddings"] == nil {
		return nil, fmt.Errorf("node %q: connect an Embeddings sub-node to the embedding port; the store cannot be queried without one", ir.Name)
	}
	description := strings.TrimSpace(textValue(ir.Parameters["toolDescription"], ""))
	if description == "" {
		description = "Retrieve relevant documents from the Supabase table " + cfg.table + "."
	}
	descriptor["kind"] = toolKindVectorStore
	descriptor["name"] = toolNameFor(ir)
	descriptor["description"] = description
	descriptor["topK"] = cfg.topK
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// insert writes every document as a row: its text, its metadata and its
// vector, in batches of SupabaseInsertBatchSize. The table assigns the id;
// what it assigned comes back as each output item's vectorId, or id when the
// document had none of its own.
func (executor *VectorStoreSupabaseExecutor) insert(ctx context.Context, ir workflow.IRNode, cfg supabaseStoreConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	drafts := documentsFromItems(input["document"])
	if len(drafts) == 0 {
		drafts = documentsFromItems(input["main"])
	}
	if len(drafts) == 0 {
		return nil, fmt.Errorf("node %q: at least one document is required", ir.Name)
	}
	if descriptor := embeddingsDescriptorOf(input["embedding"]); descriptor != nil {
		texts := make([]string, 0, len(drafts))
		for _, draft := range drafts {
			texts = append(texts, draft.Content)
		}
		vectors, err := executor.embedder.EmbedFromDescriptor(ctx, ir.Name, descriptor, request, texts)
		if err != nil {
			return nil, err
		}
		for index := range drafts {
			drafts[index].Embedding = vectors[index]
		}
	}
	rows := make([]map[string]any, 0, len(drafts))
	for index, draft := range drafts {
		if len(draft.Embedding) == 0 {
			return nil, fmt.Errorf("node %q: item %d carries no embedding vector; connect an Embeddings sub-node", ir.Name, index+1)
		}
		metadata := draft.Metadata
		if metadata == nil {
			metadata = map[string]any{}
		}
		rows = append(rows, map[string]any{"content": draft.Content, "metadata": metadata, "embedding": draft.Embedding})
	}

	output := make([]workflow.Item, 0, len(drafts))
	seen := map[string]struct{}{}
	for start := 0; start < len(rows); start += SupabaseInsertBatchSize {
		end := min(start+SupabaseInsertBatchSize, len(rows))
		answer, err := executor.rest.post(ctx, request, ir.Name, cfg.credentialID, []string{cfg.table},
			url.Values{"select": {"id"}}, "return=representation", rows[start:end])
		if err != nil {
			return nil, fmt.Errorf("node %q: insert into %s: %w", ir.Name, cfg.table, err)
		}
		inserted, err := supabaseRows(answer)
		if err != nil {
			return nil, fmt.Errorf("node %q: insert into %s: %w", ir.Name, cfg.table, err)
		}
		for offset, draft := range drafts[start:end] {
			storedID := ""
			if offset < len(inserted) {
				storedID = supabaseText(inserted[offset]["id"])
			}
			output = appendUniqueInsertOutput(output, seen, vectorInsertOutput(draft, storedID, "table", cfg.table))
		}
	}
	return workflow.NodeOutput{output}, nil
}

// search embeds the prompt and returns the closest rows as one item.
func (executor *VectorStoreSupabaseExecutor) search(ctx context.Context, ir workflow.IRNode, cfg supabaseStoreConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	queryText := strings.TrimSpace(textValue(ir.Parameters["query"], ""))
	if queryText == "" && len(input["main"]) > 0 {
		queryText = documentText(input["main"][0].JSON, "text")
	}
	descriptor := embeddingsDescriptorOf(input["embedding"])
	if queryText == "" || descriptor == nil {
		return nil, fmt.Errorf("node %q: a prompt and an embeddings sub-node are required", ir.Name)
	}
	reranker, err := storeReranker(ir, input)
	if err != nil {
		return nil, err
	}
	vector, err := executor.embedder.EmbedQueryFromDescriptor(ctx, ir.Name, descriptor, request, queryText)
	if err != nil {
		return nil, err
	}
	matches, err := executor.rest.match(ctx, request, ir.Name, cfg, vector)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if matches, err = executor.embedder.rerankMatchMaps(ctx, ir.Name, reranker, request, queryText, matches, matchText); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{{JSON: map[string]any{"table": cfg.table, "matches": matches}}}}, nil
}

// supabaseREST sends the store's calls through the deployment's outbound
// policy.
type supabaseREST struct {
	policy safehttp.Policy
	client *http.Client
}

func newSupabaseREST(policy safehttp.Policy) supabaseREST {
	return supabaseREST{policy: policy, client: safehttp.NewClient(policy)}
}

// match calls the store's query function and returns its rows, closest
// first, as match objects: id, text, metadata (unless left out) and the
// function's similarity, with the cosine distance it implies.
func (rest supabaseREST) match(ctx context.Context, request engine.Request, nodeName string, cfg supabaseStoreConfig, query []float64) ([]any, error) {
	filter := cfg.filter
	if filter == nil {
		filter = map[string]any{}
	}
	topK := cfg.topK
	if topK <= 0 {
		topK = DefaultVectorTopK
	}
	answer, err := rest.post(ctx, request, nodeName, cfg.credentialID, []string{"rpc", cfg.queryName}, nil, "",
		map[string]any{"query_embedding": query, "match_count": topK, "filter": filter})
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", cfg.queryName, err)
	}
	rows, err := supabaseRows(answer)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", cfg.queryName, err)
	}
	// The function is the customer's own; one that ignores match_count still
	// returns no more than was asked for.
	if len(rows) > topK {
		rows = rows[:topK]
	}
	matches := make([]any, 0, len(rows))
	for _, row := range rows {
		match := map[string]any{"id": supabaseText(row["id"]), "text": textValue(row["content"], "")}
		if cfg.includeMetadata {
			metadata, _ := row["metadata"].(map[string]any)
			if metadata == nil {
				metadata = map[string]any{}
			}
			match["metadata"] = metadata
		}
		if raw, present := row["similarity"]; present && raw != nil {
			similarity := numberValue(raw)
			match["similarity"] = similarity
			match["distance"] = 1 - similarity
		}
		matches = append(matches, match)
	}
	return matches, nil
}

// post sends one JSON body to a path under the project's /rest/v1 and
// returns the answer's bytes.
//
// The credential is resolved here, on every call, and its own host is the
// only address the call goes to. The host is checked against the
// credential's scope and the outbound policy before anything is sent, and the
// scope rides on the request so a redirect off it stops the chain. The key
// is taken out of every error this returns.
func (rest supabaseREST) post(ctx context.Context, request engine.Request, nodeName, credentialID string, segments []string, query url.Values, prefer string, body any) ([]byte, error) {
	resolved, found, err := request.ResolveAttachedCredential(ctx,
		workflow.IRNode{Name: nodeName, Credentials: map[string]string{SupabaseCredentialType: credentialID}}, SupabaseCredentialType)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("attach a Supabase credential")
	}
	key := resolved.Fields["serviceRole"]
	target, err := supabaseEndpoint(resolved.Fields["host"], segments)
	if err != nil {
		return nil, fmt.Errorf("credential %q: %w", resolved.Name, err)
	}
	if query != nil {
		target.RawQuery = query.Encode()
	}
	if err := rest.policy.CheckURL(target); err != nil {
		return nil, safehttp.RedactError(err)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("the request body does not encode as JSON: %w", err)
	}
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("the Supabase request could not be built")
	}
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("Accept", "application/json")
	if prefer != "" {
		call.Header.Set("Prefer", prefer)
	}
	// Scope first: the key is placed only on a request whose host the
	// credential allows.
	if err := resolved.ScopeRequest(call); err != nil {
		return nil, err
	}
	// The credential signs: apikey always, and the bearer token too for a
	// legacy JWT key, exactly as an HTTP Request with it does.
	if err := credentials.Apply(call, resolved.Type, resolved.Fields); err != nil {
		return nil, err
	}
	response, err := awaiting.Do(rest.client, call)
	if err != nil {
		return nil, fmt.Errorf("Supabase could not be reached: %s", withoutKey(request.Scrub(safehttp.RedactError(err).Error()), key))
	}
	contents, truncated, err := rest.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("read the Supabase answer: %s", withoutKey(request.Scrub(err.Error()), key))
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, supabaseStatusError(request, key, response.StatusCode, contents)
	}
	if truncated {
		return nil, fmt.Errorf("the Supabase answer exceeds the configured size limit")
	}
	return contents, nil
}

// supabaseEndpoint builds {host}/rest/v1/{segments...} from the credential's
// host. The host must be an http(s) origin and nothing more: a path, query,
// fragment or user name in it is refused rather than guessed around.
func supabaseEndpoint(host string, segments []string) (*url.URL, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(host), "/")
	base, err := url.Parse(trimmed)
	if err != nil || trimmed == "" || base.Hostname() == "" {
		return nil, fmt.Errorf("the host is not a URL such as https://<project>.supabase.co")
	}
	if scheme := strings.ToLower(base.Scheme); scheme != "https" && scheme != "http" {
		return nil, fmt.Errorf("the host must start with https://")
	}
	if base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return nil, fmt.Errorf("the host must be the project URL alone, such as https://<project>.supabase.co")
	}
	path, raw := "/rest/v1", "/rest/v1"
	for _, segment := range segments {
		if !supabaseIdentifier.MatchString(segment) {
			return nil, fmt.Errorf("%q is not a plain table or function name", segment)
		}
		path += "/" + segment
		raw += "/" + url.PathEscape(segment)
	}
	return &url.URL{Scheme: base.Scheme, Host: base.Host, Path: path, RawPath: raw}, nil
}

// supabaseStatusError describes a refused call by its status and PostgREST's
// own explanation (message, hint), scrubbed of the key and cut short.
func supabaseStatusError(request engine.Request, key string, status int, contents []byte) error {
	detail := ""
	var refusal map[string]any
	if json.Unmarshal(contents, &refusal) == nil && refusal != nil {
		parts := []string{}
		for _, field := range []string{"message", "msg", "error", "hint"} {
			if text := strings.TrimSpace(textValue(refusal[field], "")); text != "" {
				parts = append(parts, text)
			}
		}
		detail = strings.Join(parts, "; ")
	} else {
		detail = strings.TrimSpace(string(contents))
	}
	// Scrubbed before the cut, so a cut through the key cannot leave a piece
	// that no longer matches it.
	detail = strings.TrimSpace(withoutKey(request.Scrub(detail), key))
	if len(detail) > 300 {
		detail = truncateUTF8(detail, 300) + "…"
	}
	var hint string
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		hint = " (check the key in the Supabase credential)"
	case http.StatusNotFound:
		hint = " (check that the table or query function exists)"
	}
	if detail == "" {
		return fmt.Errorf("Supabase answered %d%s", status, hint)
	}
	return fmt.Errorf("Supabase answered %d: %s%s", status, detail, hint)
}

// supabaseRows decodes an answer that must be a JSON array of objects. A
// row's id keeps every digit, so a bigint is not rounded; every other number,
// metadata included, becomes an ordinary float64 as any decoded JSON does, so
// an expression can do arithmetic on it.
func supabaseRows(contents []byte) ([]map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.UseNumber()
	var rows []map[string]any
	if err := decoder.Decode(&rows); err != nil {
		return nil, fmt.Errorf("Supabase answered with something other than a list of rows")
	}
	for _, row := range rows {
		for key, value := range row {
			if key != "id" {
				row[key] = supabasePlainNumbers(value)
			}
		}
	}
	return rows, nil
}

// supabasePlainNumbers turns every json.Number in a decoded value into a
// float64, or into its text when it is out of a float64's range.
func supabasePlainNumbers(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if number, err := typed.Float64(); err == nil {
			return number
		}
		return typed.String()
	case map[string]any:
		for key, inner := range typed {
			typed[key] = supabasePlainNumbers(inner)
		}
		return typed
	case []any:
		for index, inner := range typed {
			typed[index] = supabasePlainNumbers(inner)
		}
		return typed
	default:
		return value
	}
}

// supabaseText reads an id as text: a bigint keeps every digit.
func supabaseText(raw any) string {
	switch typed := raw.(type) {
	case nil:
		return ""
	case json.Number:
		return typed.String()
	case string:
		return typed
	default:
		return textValue(typed, "")
	}
}

// supabaseToolMatches is the retrieve-as-tool and Vector Store Tool search:
// the same call Get Many makes, configured from the descriptor.
func supabaseToolMatches(ctx context.Context, tool *vectorStoreTool, query []float64) ([]any, error) {
	if tool == nil || tool.supabase == nil {
		return nil, fmt.Errorf("the Supabase store is not configured")
	}
	cfg := supabaseStoreConfig{
		credentialID:    tool.credentialID,
		topK:            tool.topK,
		filter:          tool.filter,
		includeMetadata: tool.includeMetadata,
	}
	var err error
	if cfg.table, err = supabaseRunName(tool.tableName, DefaultSupabaseTable, "tableName"); err != nil {
		return nil, err
	}
	if cfg.queryName, err = supabaseRunName(tool.queryName, DefaultSupabaseQueryName, "queryName"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.credentialID) == "" {
		return nil, fmt.Errorf("a Supabase credential is required")
	}
	return tool.supabase.match(ctx, tool.request, tool.nodeName, cfg, query)
}
