package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	VectorStorePGVectorExecutorID = "core.vectorStorePGVector"
	VectorStorePGVectorNodeType   = "kilasflow.vectorStorePGVector"
)

// The distance strategies a customer PGVector table is searched by, under
// n8n's own names for them so an imported store keeps its value as written.
const (
	PGVectorDistanceCosine       = "cosine"
	PGVectorDistanceInnerProduct = "innerProduct"
	PGVectorDistanceEuclidean    = "euclidean"
)

// pgvectorDistanceOperators maps each strategy onto pgvector's operator for
// it. Every one of them is "lower is closer": <#> is the negative inner
// product, so ascending order ranks the largest product first.
var pgvectorDistanceOperators = map[string]string{
	PGVectorDistanceCosine:       "<=>",
	PGVectorDistanceInnerProduct: "<#>",
	PGVectorDistanceEuclidean:    "<->",
}

// pgvectorDistanceOperator returns the operator for a strategy. Empty is the
// default, cosine; anything else unknown is refused, because ranking by
// cosine a table indexed for another distance would return different rows
// without saying so.
func pgvectorDistanceOperator(strategy string) (string, error) {
	strategy = strings.TrimSpace(strategy)
	if strategy == "" {
		strategy = PGVectorDistanceCosine
	}
	operator, found := pgvectorDistanceOperators[strategy]
	if !found {
		return "", fmt.Errorf("distanceStrategy must be %q, %q or %q, not %q",
			PGVectorDistanceCosine, PGVectorDistanceInnerProduct, PGVectorDistanceEuclidean, strategy)
	}
	return operator, nil
}

func vectorStorePGVectorNode() node.Definition {
	return node.Definition{
		Type:        VectorStorePGVectorNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: "postgres", Required: true}},
		DisplayName: "Postgres PGVector Store",
		Description: "Inserts and retrieves vectors in a PostgreSQL database you own. The table must already exist with a vector column; this node never runs CREATE EXTENSION or CREATE TABLE.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:database-search"},
		IconColor:   "#336791",
		Subtitle:    "{{ $parameter.mode }} {{ $parameter.tableName }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		PortsFor:    vectorStorePortsFor,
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
				Key: "tableName", Label: "Table name", Kind: node.PropertyString, Required: true, Default: "documents",
				Description: "Existing table. Columns default to n8n/LangChain names: id, text, metadata, embedding.",
			},
			{
				Key: "collection", Label: "Collection", Kind: node.PropertyString,
				Description: "Optional metadata.collection value that isolates rows that share the table.",
			},
			{
				Key: "idColumn", Label: "ID column", Kind: node.PropertyString, Default: "id",
			},
			{
				Key: "contentColumn", Label: "Content column", Kind: node.PropertyString, Default: "text",
			},
			{
				Key: "metadataColumn", Label: "Metadata column", Kind: node.PropertyString, Default: "metadata",
			},
			{
				Key: "embeddingColumn", Label: "Embedding column", Kind: node.PropertyString, Default: "embedding",
			},
			{
				Key: "distanceStrategy", Label: "Distance strategy", Kind: node.PropertyOptions, Default: PGVectorDistanceCosine,
				Options: []node.PropertyOption{
					{Label: "Cosine", Value: PGVectorDistanceCosine},
					{Label: "Inner product", Value: PGVectorDistanceInnerProduct},
					{Label: "Euclidean", Value: PGVectorDistanceEuclidean},
				},
				Description: "How a search ranks rows: pgvector's <=> (cosine), <#> (negative inner product) or <-> (Euclidean). The distance reported is that operator's value, lower is closer. Match the operator class of the table's index.",
			},
			{
				Key: "toolName", Label: "Tool name", Kind: node.PropertyString,
			},
			{
				Key: "toolDescription", Label: "Tool description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2},
			},
			{
				Key: "topK", Label: "Top K", Kind: node.PropertyNumber, Default: float64(DefaultVectorTopK),
			},
			useRerankerProperty("Top K"),
			vectorResultsProperty(),
			{
				Key: "query", Label: "Query", Kind: node.PropertyString,
				Description: "Search text used with an embeddings sub-node in Get many mode.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     VectorStorePGVectorExecutorID,
		Validate:       withRerankerValidation(validateVectorStorePGVector),
		ValidateNew:    checkVectorStoreTopK,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Vector Stores"}}},
	}
}

func validateVectorStorePGVector(n workflow.Node) error {
	if strings.TrimSpace(n.Credentials["postgres"]) == "" {
		return fmt.Errorf("a postgres credential pointing at the customer's database is required")
	}
	// A name given as an expression (an imported n8n column name can be one)
	// is checked when it runs, once it resolves to text.
	if table := n.Parameters["tableName"]; !expression.IsExpression(table) {
		if err := validateSQLIdentifier(textValue(table, "documents"), "tableName"); err != nil {
			return err
		}
	}
	for _, key := range []string{"idColumn", "contentColumn", "metadataColumn", "embeddingColumn"} {
		if raw, present := n.Parameters[key]; present && raw != nil && !expression.IsExpression(raw) && strings.TrimSpace(textValue(raw, "")) != "" {
			if err := validateSQLIdentifier(textValue(raw, ""), key); err != nil {
				return err
			}
		}
	}
	// An expression arrives as a marker object and is checked when it runs.
	if strategy, plain := n.Parameters["distanceStrategy"].(string); plain {
		if _, err := pgvectorDistanceOperator(strategy); err != nil {
			return err
		}
	}
	return nil
}

var sqlIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateSQLIdentifier(name, field string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%s is required", field)
	}
	if !sqlIdentifier.MatchString(name) {
		return fmt.Errorf("%s must be a simple SQL identifier", field)
	}
	return nil
}

type VectorStorePGVectorExecutor struct {
	embedder *EmbeddingsExecutor
	guard    sqlnode.Guard
}

func NewVectorStorePGVectorExecutor(embedder *EmbeddingsExecutor, guard sqlnode.Guard) *VectorStorePGVectorExecutor {
	return &VectorStorePGVectorExecutor{embedder: embedder, guard: guard}
}

func (executor *VectorStorePGVectorExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return withStoreParameters(ctx, ir, input, request, func(ir workflow.IRNode, input workflow.NodeInput) (workflow.NodeOutput, error) {
		return executor.run(ctx, ir, input, request)
	})
}

// run is Execute with every parameter a value.
func (executor *VectorStorePGVectorExecutor) run(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := parsePGVectorTable(ir)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	switch vectorStoreModeOf(ir.Parameters) {
	case VectorModeRetrieveAsTool:
		return executor.emitTool(ir, cfg, input)
	case VectorModeRetrieve:
		return executor.emitStore(ir, cfg, input)
	case VectorModeGetMany:
		return executor.search(ctx, ir, cfg, input, request)
	default:
		return executor.insert(ctx, ir, cfg, input, request)
	}
}

type pgvectorTableConfig struct {
	table, id, content, metadata, embedding, collection, distanceStrategy, credentialID string
}

func parsePGVectorTable(ir workflow.IRNode) (pgvectorTableConfig, error) {
	cfg := pgvectorTableConfig{
		table:            textValue(ir.Parameters["tableName"], "documents"),
		id:               textValue(ir.Parameters["idColumn"], "id"),
		content:          textValue(ir.Parameters["contentColumn"], "text"),
		metadata:         textValue(ir.Parameters["metadataColumn"], "metadata"),
		embedding:        textValue(ir.Parameters["embeddingColumn"], "embedding"),
		collection:       strings.TrimSpace(textValue(ir.Parameters["collection"], "")),
		credentialID:     strings.TrimSpace(ir.Credentials["postgres"]),
		distanceStrategy: strings.TrimSpace(textValue(ir.Parameters["distanceStrategy"], "")),
	}
	if cfg.distanceStrategy == "" {
		cfg.distanceStrategy = PGVectorDistanceCosine
	}
	if _, err := pgvectorDistanceOperator(cfg.distanceStrategy); err != nil {
		return pgvectorTableConfig{}, err
	}
	if cfg.table == "" {
		cfg.table = "documents"
	}
	if cfg.id == "" {
		cfg.id = "id"
	}
	if cfg.content == "" {
		cfg.content = "text"
	}
	if cfg.metadata == "" {
		cfg.metadata = "metadata"
	}
	if cfg.embedding == "" {
		cfg.embedding = "embedding"
	}
	for _, pair := range [][2]string{
		{"tableName", cfg.table}, {"idColumn", cfg.id}, {"contentColumn", cfg.content},
		{"metadataColumn", cfg.metadata}, {"embeddingColumn", cfg.embedding},
	} {
		if err := validateSQLIdentifier(pair[1], pair[0]); err != nil {
			return pgvectorTableConfig{}, err
		}
	}
	if cfg.credentialID == "" {
		return pgvectorTableConfig{}, fmt.Errorf("a postgres credential is required")
	}
	return cfg, nil
}

func (executor *VectorStorePGVectorExecutor) emitTool(ir workflow.IRNode, cfg pgvectorTableConfig, input workflow.NodeInput) (workflow.NodeOutput, error) {
	name := strings.TrimSpace(textValue(ir.Parameters["toolName"], ""))
	if name == "" {
		name = workflow.NormalizeToolName(ir.Name)
	}
	description := strings.TrimSpace(textValue(ir.Parameters["toolDescription"], ""))
	if description == "" {
		description = "Retrieve relevant documents from the customer PostgreSQL vector table."
	}
	topK, err := vectorStoreTopK(ir.Parameters["topK"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	descriptor := executor.sourceFields(ir, cfg, input)
	if err := withStoreReranker(ir, input, descriptor); err != nil {
		return nil, err
	}
	descriptor["kind"] = toolKindVectorStore
	descriptor["name"] = name
	descriptor["description"] = description
	descriptor["topK"] = topK
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

func (executor *VectorStorePGVectorExecutor) insert(ctx context.Context, ir workflow.IRNode, cfg pgvectorTableConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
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
	insert := fmt.Sprintf(
		`INSERT INTO %s (%s, %s, %s, %s) VALUES ($1, $2, $3::jsonb, $4::vector)`,
		quote(cfg.table), quote(cfg.id), quote(cfg.content), quote(cfg.metadata), quote(cfg.embedding),
	)
	output := make([]workflow.Item, 0, len(drafts))
	statements := make([]sqlnode.Statement, 0, len(drafts))
	seen := map[string]struct{}{}
	for index, draft := range drafts {
		if len(draft.Embedding) == 0 {
			return nil, fmt.Errorf("node %q: item %d carries no embedding vector", ir.Name, index+1)
		}
		id := draft.ID
		if id == "" {
			var err error
			id, err = workflow.NewID("vecdoc")
			if err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		metadata := draft.Metadata
		if metadata == nil {
			metadata = map[string]any{}
		}
		if cfg.collection != "" {
			metadata["collection"] = cfg.collection
		}
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d metadata is not JSON: %w", ir.Name, index+1, err)
		}
		statements = append(statements, sqlnode.Statement{
			SQL: insert, Parameters: []any{id, draft.Content, string(encoded), vectorLiteral(draft.Embedding)},
		})
		output = appendUniqueInsertOutput(output, seen, vectorInsertOutput(draft, id, "table", cfg.table))
	}
	connection, err := openCustomerPostgres(ctx, request, cfg.credentialID, executor.guard)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	defer connection.Close()
	// All or none: a document that failed left the ones before it in the table,
	// and the next try stored those again under new ids.
	if _, err := connection.ExecuteBatch(ctx, statements, sqlnode.DefaultLimits()); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, customerPGVectorError(cfg.table, err))
	}
	return workflow.NodeOutput{output}, nil
}

func (executor *VectorStorePGVectorExecutor) search(ctx context.Context, ir workflow.IRNode, cfg pgvectorTableConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	queryText := strings.TrimSpace(textValue(ir.Parameters["query"], ""))
	if queryText == "" && len(input["main"]) > 0 {
		queryText = documentText(input["main"][0].JSON, "text")
	}
	descriptor := embeddingsDescriptorOf(input["embedding"])
	if queryText == "" || descriptor == nil {
		return nil, fmt.Errorf("node %q: query text and an embeddings sub-node are required", ir.Name)
	}
	reranker, err := storeReranker(ir, input)
	if err != nil {
		return nil, err
	}
	// Read before the query is embedded, which costs a model call.
	topK, err := vectorStoreTopK(ir.Parameters["topK"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	vector, err := executor.embedder.EmbedQueryFromDescriptor(ctx, ir.Name, descriptor, request, queryText)
	if err != nil {
		return nil, err
	}
	tool := cfg.searchTool(topK, request, executor.guard)
	matches, err := queryCustomerPGVector(ctx, tool, vector)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	encoded := make([]any, 0, len(matches))
	for _, match := range matches {
		encoded = append(encoded, map[string]any{
			"id": match.ID, "text": match.Content, "metadata": match.Metadata, "distance": match.Distance,
		})
	}
	if encoded, err = executor.embedder.rerankMatchMaps(ctx, ir.Name, reranker, request, queryText, encoded, matchText); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{{JSON: map[string]any{"table": cfg.table, "matches": encoded}}}}, nil
}

// searchTool is the table as Get Many searches it, through the same query the
// retrieve-as-tool tool runs.
func (cfg pgvectorTableConfig) searchTool(topK int, request engine.Request, guard sqlnode.Guard) *vectorStoreTool {
	if topK <= 0 {
		topK = DefaultVectorTopK
	}
	return &vectorStoreTool{
		tableName: cfg.table, idColumn: cfg.id, contentColumn: cfg.content,
		metadataColumn: cfg.metadata, embeddingColumn: cfg.embedding,
		collection: cfg.collection, credentialID: cfg.credentialID, distanceStrategy: cfg.distanceStrategy,
		topK: topK, request: request, sqlGuard: guard,
	}
}

func queryCustomerPGVector(ctx context.Context, tool *vectorStoreTool, query []float64) ([]VectorMatch, error) {
	if tool == nil {
		return nil, fmt.Errorf("customer pgvector is not configured")
	}
	statement, args, err := customerPGVectorSearchStatement(tool, query)
	if err != nil {
		return nil, err
	}
	connection, err := openCustomerPostgres(ctx, tool.request, tool.credentialID, tool.sqlGuard)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	result, err := connection.Query(ctx, statement, args, sqlnode.DefaultLimits())
	if err != nil {
		return nil, customerPGVectorError(tool.tableName, err)
	}
	matches := make([]VectorMatch, 0, len(result.Rows))
	for _, row := range result.Rows {
		match := VectorMatch{
			ID:       textValue(row[tool.idColumn], ""),
			Content:  textValue(row[tool.contentColumn], ""),
			Distance: numberValue(row["distance"]),
		}
		if raw := textValue(row[tool.metadataColumn], ""); raw != "" {
			_ = json.Unmarshal([]byte(raw), &match.Metadata)
		}
		matches = append(matches, match)
	}
	return matches, nil
}

// customerPGVectorSearchStatement builds the similarity search over a
// customer table. The distance strategy picks one operator, used both for the
// distance reported and for the ORDER BY, so the rows come back ranked by the
// number they carry. Every identifier is validated and then quoted; the query
// vector, the collection and the limit travel as placeholders.
func customerPGVectorSearchStatement(tool *vectorStoreTool, query []float64) (string, []any, error) {
	for _, pair := range [][2]string{
		{"tableName", tool.tableName}, {"idColumn", tool.idColumn}, {"contentColumn", tool.contentColumn},
		{"metadataColumn", tool.metadataColumn}, {"embeddingColumn", tool.embeddingColumn},
	} {
		if err := validateSQLIdentifier(pair[1], pair[0]); err != nil {
			return "", nil, err
		}
	}
	operator, err := pgvectorDistanceOperator(tool.distanceStrategy)
	if err != nil {
		return "", nil, err
	}
	topK := tool.topK
	if topK <= 0 {
		topK = DefaultVectorTopK
	}
	distance := quote(tool.embeddingColumn) + ` ` + operator + ` $1::vector`
	statement := fmt.Sprintf(
		`SELECT %s, %s, %s::text, (%s) AS distance FROM %s`,
		quote(tool.idColumn), quote(tool.contentColumn), quote(tool.metadataColumn), distance, quote(tool.tableName),
	)
	args := []any{vectorLiteral(query)}
	if strings.TrimSpace(tool.collection) != "" {
		statement += ` WHERE ` + quote(tool.metadataColumn) + `->>'collection' = $2`
		args = append(args, tool.collection)
	}
	args = append(args, topK)
	statement += ` ORDER BY ` + distance + ` LIMIT $` + strconv.Itoa(len(args))
	return statement, args, nil
}

func openCustomerPostgres(ctx context.Context, request engine.Request, credentialID string, guard sqlnode.Guard) (*sqlnode.Connection, error) {
	if request.Credentials == nil {
		return nil, fmt.Errorf("credentials are not available in this runtime")
	}
	secret, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return nil, err
	}
	if secret.Type != "postgres" {
		return nil, fmt.Errorf("credential %q is a %s credential, not postgres", secret.Name, secret.Type)
	}
	scoped := guard.ForTenant(request.Execution.TenantID)
	scoped.AllowedDomains = secret.AllowedDomains
	return sqlnode.Open(ctx, sqlnode.DriverPostgres, secret.Fields, scoped)
}

func customerPGVectorError(table string, err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	if strings.Contains(message, "does not exist") || strings.Contains(strings.ToLower(message), "undefinedtable") || strings.Contains(message, "42P01") {
		return fmt.Errorf("the vector table %q is missing. An operator must create it, for example:\nCREATE EXTENSION IF NOT EXISTS vector;\nCREATE TABLE %s (id TEXT PRIMARY KEY, text TEXT, metadata JSONB, embedding VECTOR(1536));\nThis workflow will not run CREATE EXTENSION or CREATE TABLE", table, table)
	}
	return err
}

func searchCustomerPGVector(ctx context.Context, tool *vectorStoreTool, query []float64) ([]VectorMatch, error) {
	return queryCustomerPGVector(ctx, tool, query)
}
