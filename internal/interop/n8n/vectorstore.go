package n8n

import (
	"fmt"
	"math"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// VectorStoreToolNodeType is the Vector Store Tool's canonical type, mirrored
// from nodes.VectorStoreToolNodeType like every other type here;
// TestMirroredNodeTypesMatchTheNodePack keeps the two in step.
const VectorStoreToolNodeType = "kilasflow.vectorStoreTool"

// RetrieverVectorStoreNodeType is the Vector Store Retriever's canonical type,
// mirrored from nodes.RetrieverVectorStoreNodeType.
const RetrieverVectorStoreNodeType = "kilasflow.retrieverVectorStore"

// n8nPGVectorDefaultTable is the table n8n's PGVector store reads and writes
// when the node names none, and when it names an empty string.
const n8nPGVectorDefaultTable = "n8n_vectors"

// pgvectorColumnOptions pairs each of n8n's `options.columnNames.values`
// members with the node parameter that holds it here. Both sides default to
// the same names (id, embedding, text, metadata), so a column left out on
// either side means the same column on the other.
var pgvectorColumnOptions = []struct{ n8n, kilas string }{
	{"idColumnName", "idColumn"},
	{"vectorColumnName", "embeddingColumn"},
	{"contentColumnName", "contentColumn"},
	{"metadataColumnName", "metadataColumn"},
}

// vectorStorePGVectorToKilas carries the store's parameters through, as
// packToKilas does, and writes the two values n8n supplies for a key it did
// not save.
//
// n8n omits a parameter left at its default. A store with no mode is in
// n8n's default mode, retrieve — the one that feeds a Vector Store Tool —
// whereas the node here reads an absent mode as a native insert. And a store
// with no table reads n8n's default table, not this node's: importing it
// against `documents` would query a table n8n never wrote to.
//
// Two of n8n's options have a parameter of their own here and are lifted
// out of `options`: the column names and the distance strategy. load is Get
// Many, and its prompt is the query. The collection option stays in
// `options`, carried for the way back but not honoured, and says so.
func vectorStorePGVectorToKilas(node Node) (map[string]any, []Unsupported) {
	converted, issues := packToKilas(node)
	if converted == nil {
		converted = map[string]any{}
	}
	if _, present := converted["mode"]; !present {
		converted["mode"] = nodes.VectorModeRetrieve
	}
	if mode, _ := converted["mode"].(string); strings.TrimSpace(mode) == "load" {
		converted["mode"] = nodes.VectorModeGetMany
		converted[nodes.VectorResultsKey] = nodes.VectorResultsDocuments
		if prompt, present := converted["prompt"]; present {
			if _, hasQuery := converted["query"]; !hasQuery {
				converted["query"] = prompt
			}
			delete(converted, "prompt")
		}
	}
	// An expression arrives as a marker object and is left to run.
	if _, expression := converted["tableName"].(map[string]any); !expression {
		if table, _ := converted["tableName"].(string); strings.TrimSpace(table) == "" {
			converted["tableName"] = n8nPGVectorDefaultTable
		}
	}
	options, _ := converted["options"].(map[string]any)
	if options == nil {
		return converted, issues
	}
	// The options map is the caller's node: copy before lifting keys out.
	lifted := make(map[string]any, len(options))
	for key, value := range options {
		lifted[key] = value
	}
	converted["options"] = lifted
	if columns, ok := lifted["columnNames"].(map[string]any); ok {
		values, _ := columns["values"].(map[string]any)
		for _, column := range pgvectorColumnOptions {
			if value, present := values[column.n8n]; present && value != nil && value != "" {
				converted[column.kilas] = fromN8NValue(value)
			}
		}
		delete(lifted, "columnNames")
	}
	if strategy, present := lifted["distanceStrategy"]; present {
		if strategy != nil && strategy != "" {
			converted["distanceStrategy"] = fromN8NValue(strategy)
		}
		delete(lifted, "distanceStrategy")
	}
	if collection, ok := lifted["collection"].(map[string]any); ok {
		values, _ := collection["values"].(map[string]any)
		if use, present := values["useCollection"]; present && use != false {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.collection",
				Reason: "n8n kept this store's rows in a named collection, a separate collection table joined on collection_id; " +
					"KilasFlow carries the setting but does not honour it, so the store reads and writes the whole table, " +
					"every collection's rows together. Point it at a table that holds only this collection's rows, " +
					"or filter by a metadata.collection value with the node's Collection parameter",
			})
		}
	}
	return converted, issues
}

// kilasPGVectorDefaultTable is the table this server's PGVector store uses
// when the node names none.
const kilasPGVectorDefaultTable = "documents"

// vectorStorePGVectorToN8N is the inverse of vectorStorePGVectorToKilas. Every
// absence n8n would fill differently is written out:
//   - no mode is a native insert here and retrieve in n8n, so it goes out as
//     insert;
//   - Get Many is n8n's load, under any of the spellings the node accepts,
//     and its query is load's prompt;
//   - no table is `documents` here and `n8n_vectors` in n8n, so the table the
//     node actually writes goes out by name.
//
// The column names and the distance strategy go back under `options`, where
// n8n reads them, and leave no top-level key n8n does not know. Columns go
// out as all four, because a column n8n's options leave out is its default
// rather than this node's value. The strategy goes out only in the modes
// whose options have it: n8n's insert does not rank.
//
// A native insert also takes its documents, vectors and all, on main. n8n's
// insert mode reads them from a Default Data Loader and embeds them with an
// Embeddings sub-node instead, which a graph authored that way does not have;
// the note says what to attach.
func vectorStorePGVectorToN8N(node workflow.Node) (map[string]any, []Lossy) {
	converted, issues := packToN8N(node)
	if converted == nil {
		converted = map[string]any{}
	}
	// packToN8N has already turned an expression back into n8n's `=` string,
	// which matches none of the cases below and goes out as written.
	mode, _ := converted["mode"].(string)
	normalized := strings.ToLower(strings.TrimSpace(mode))
	if normalized == "" && strings.EqualFold(strings.TrimSpace(stringParameter(node.Parameters, "operation")), nodes.VectorOperationSearch) {
		// A native graph from before modes searches with operation: search.
		normalized = "search"
	}
	switch normalized {
	case "":
		converted["mode"] = nodes.VectorModeInsert
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "mode",
			Reason: "this store took its documents, with their vectors, on its main input; it goes out in n8n's insert mode, " +
				"which reads documents from a Default Data Loader and embeds them with an Embeddings sub-node, so attach both in n8n",
		})
	case nodes.VectorModeInsert:
		converted["mode"] = nodes.VectorModeInsert
	case strings.ToLower(nodes.VectorModeGetMany), "get_many", "search", "load":
		converted["mode"] = "load"
		delete(converted, "operation")
		if query, present := converted["query"]; present {
			converted["prompt"] = query
			delete(converted, "query")
		}
	}
	if table, _ := converted["tableName"].(string); strings.TrimSpace(table) == "" {
		converted["tableName"] = kilasPGVectorDefaultTable
	}

	options := map[string]any{}
	if carried, ok := node.Parameters["options"].(map[string]any); ok {
		for key, value := range carried {
			options[key] = toN8NValue(value)
		}
	}
	columns := map[string]any{}
	named := false
	for _, column := range pgvectorColumnOptions {
		value, present := node.Parameters[column.kilas]
		delete(converted, column.kilas)
		if present && value != nil && value != "" {
			columns[column.n8n] = toN8NValue(value)
			named = true
		}
	}
	if named {
		for _, column := range pgvectorColumnOptions {
			if _, present := columns[column.n8n]; !present {
				columns[column.n8n] = pgvectorDefaultColumn(column.kilas)
			}
		}
		options["columnNames"] = map[string]any{"values": columns}
	}
	delete(converted, nodes.VectorResultsKey)
	strategy, present := node.Parameters["distanceStrategy"]
	delete(converted, "distanceStrategy")
	if present && strategy != nil && strategy != "" && converted["mode"] != nodes.VectorModeInsert {
		options["distanceStrategy"] = toN8NValue(strategy)
	}
	if len(options) > 0 || converted["options"] != nil {
		converted["options"] = options
	}
	return converted, issues
}

// pgvectorDefaultColumn is the column the PGVector node, here and in n8n,
// uses when none is named.
func pgvectorDefaultColumn(parameter string) string {
	switch parameter {
	case "idColumn":
		return "id"
	case "embeddingColumn":
		return "embedding"
	case "contentColumn":
		return "text"
	default:
		return "metadata"
	}
}

// toolVectorStoreToKilas maps n8n's Vector Store Question Answer Tool.
//
// The model-facing name is the `name` parameter at version 1 and the node's
// own name from 1.1, where the parameter was dropped; a name left empty at
// version 1 falls back to the node's name too. The description is required
// here, as it is for every tool, so a template that left it empty gets one
// that says what the tool reads from rather than an unactivatable node.
func toolVectorStoreToKilas(node Node) (map[string]any, []Unsupported) {
	name := ""
	if node.TypeVersion <= 1 {
		name = strings.TrimSpace(stringParameter(node.Parameters, "name"))
	}
	if name == "" {
		name = node.Name
	}
	parameters := map[string]any{"toolName": nodes.NormalizeToolName(name)}

	var issues []Unsupported
	if description := node.Parameters["description"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		written := "Answers questions from the " + name + " documents."
		parameters["toolDescription"] = written
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "description",
			Reason: fmt.Sprintf("the tool had no description, which the model reads to decide when to call it; %q was written in its place, so replace it with what the stored documents hold",
				written),
		})
	}

	topK, issue := importedTopK(node, "tool")
	parameters["topK"] = topK
	if issue != nil {
		issues = append(issues, *issue)
	}
	return parameters, issues
}

// importedTopK reads a node's topK as the KilasFlow node validates it: a
// whole number from 1 to the store's search bound. Anything else is reported
// and replaced by the default, never rounded or clamped into a number nobody
// chose. An absent topK is n8n's own default, which is the default here too. An
// expression is checked when it is read.
func importedTopK(node Node, noun string) (any, *Unsupported) {
	raw, present := node.Parameters["topK"]
	if !present {
		return float64(nodes.DefaultVectorTopK), nil
	}
	if carried := fromN8NValue(raw); expression.IsExpression(carried) {
		return carried, nil
	}
	topK, ok := numberParameter(node.Parameters, "topK")
	if ok && topK == math.Trunc(topK) && topK >= 1 && topK <= nodes.MaxVectorTopK {
		return topK, nil
	}
	return float64(nodes.DefaultVectorTopK), &Unsupported{
		Severity: SeverityLossy, Field: "topK",
		Reason: fmt.Sprintf("the limit %v is not a whole number from 1 to %d, which this %s needs; it retrieves %d documents per question until you set one",
			raw, nodes.MaxVectorTopK, noun, nodes.DefaultVectorTopK),
	}
}

// exportedTopK is a node's topK for n8n, nil where it has none.
func exportedTopK(node workflow.Node) any {
	if written := node.Parameters["topK"]; expression.IsExpression(written) {
		return toN8NValue(written)
	}
	if topK, ok := numberParameter(node.Parameters, "topK"); ok {
		return topK
	}
	return nil
}

// retrieverVectorStoreToKilas maps n8n's Vector Store Retriever. Its one
// parameter is the limit; the store it reads and the chain it feeds are its
// ai_vectorStore and ai_retriever edges, which resolve onto the retriever's
// own ports without translation.
func retrieverVectorStoreToKilas(node Node) (map[string]any, []Unsupported) {
	topK, issue := importedTopK(node, "retriever")
	if issue != nil {
		return map[string]any{"topK": topK}, []Unsupported{*issue}
	}
	return map[string]any{"topK": topK}, nil
}

// retrieverVectorStoreToN8N writes the retriever back with its limit.
func retrieverVectorStoreToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	if topK := exportedTopK(node); topK != nil {
		parameters["topK"] = topK
	}
	return parameters, nil
}

// toolVectorStoreToN8N writes the tool back at version 1, the version that
// still carries a name parameter, so a toolName chosen here survives the
// round trip instead of being replaced by the node's name.
func toolVectorStoreToN8N(node workflow.Node) (map[string]any, []Lossy) {
	name := strings.TrimSpace(stringParameter(node.Parameters, "toolName"))
	if name == "" {
		name = nodes.NormalizeToolName(node.Name)
	}
	parameters := map[string]any{
		"name":        name,
		"description": toN8NValue(node.Parameters["toolDescription"]),
	}
	if topK := exportedTopK(node); topK != nil {
		parameters["topK"] = topK
	}
	return parameters, nil
}

// n8nInMemoryDefaultKey is the memory key n8n's Simple Vector Store reads and
// writes when the node names none.
const n8nInMemoryDefaultKey = "vector_store_key"

// inMemoryCarriedKeys are the Simple Vector Store parameters that have a
// counterpart here, by the name they take.
var inMemoryCarriedKeys = map[string]string{
	"clearStore": "clearStore", "prompt": "query", "topK": "topK",
	"toolName": "toolName", "toolDescription": "toolDescription",
	"useReranker": "useReranker",
}

// refuseInMemoryUpdateMode keeps a store in n8n's update mode from importing
// as a store that would do something else: this server's vector store has no
// operation that replaces one document by id.
func refuseInMemoryUpdateMode(node Node) string {
	if strings.TrimSpace(stringParameter(node.Parameters, "mode")) != "update" {
		return ""
	}
	return "this vector store is in update mode, which KilasFlow's vector store does not implement; " +
		"it was imported as an unsupported placeholder so the workflow does not run a different operation than the one it was written for"
}

// vectorStoreInMemoryToKilas maps n8n's Simple Vector Store onto this
// server's own vector store. The memory key becomes the collection, which is
// scoped to the tenant here and kept in the database, so documents survive a
// restart.
//
// n8n omits a parameter left at its default, so the two defaults that differ
// are written out: no mode is retrieve, and no memory key is n8n's default
// key. The key is a plain string up to version 1.1 and a resource locator
// from 1.2; both are read.
func vectorStoreInMemoryToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	switch mode := strings.TrimSpace(stringParameter(node.Parameters, "mode")); mode {
	case "":
		parameters["mode"] = nodes.VectorModeRetrieve
	case "load":
		parameters["mode"] = nodes.VectorModeGetMany
		parameters[nodes.VectorResultsKey] = nodes.VectorResultsDocuments
	default:
		parameters["mode"] = mode
	}
	key := locatorName(node.Parameters["memoryKey"])
	if strings.TrimSpace(key) == "" {
		key = n8nInMemoryDefaultKey
	}
	parameters["collection"] = fromN8NValue(key)

	var issues []Unsupported
	for _, name := range sortedKeys(node.Parameters) {
		value := node.Parameters[name]
		if target, carried := inMemoryCarriedKeys[name]; carried {
			parameters[target] = fromN8NValue(value)
			continue
		}
		switch {
		case name == "mode" || name == "memoryKey":
		case name == "includeDocumentMetadata" && value == true:
			// n8n's default, and what this store always does.
		case isEmptyCollection(value):
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: name,
				Reason: fmt.Sprintf("the %q setting has no counterpart on this server's vector store and was not carried", name),
			})
		}
	}
	return parameters, issues
}

// isEmptyCollection reports an options collection n8n saved with nothing in
// it, which says nothing and needs no note.
func isEmptyCollection(value any) bool {
	collection, ok := value.(map[string]any)
	return ok && len(collection) == 0
}

// vectorStoreToN8N writes this server's vector store back as n8n's Simple
// Vector Store: the collection is the memory key, and Get Many is n8n's load.
//
// A native graph has no mode and takes its documents or its query vector on
// main, already embedded. n8n's modes embed with an Embeddings sub-node
// instead, so those go out in the nearest mode with a note saying what to
// attach. What n8n's store cannot express at all is named, never dropped
// quietly.
func vectorStoreToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"memoryKey": toN8NValue(node.Parameters["collection"])}
	for n8nKey, kilasKey := range inMemoryCarriedKeys {
		if value, present := node.Parameters[kilasKey]; present && value != nil && value != "" {
			parameters[n8nKey] = toN8NValue(value)
		}
	}
	var issues []Lossy
	mode := strings.ToLower(strings.TrimSpace(stringParameter(node.Parameters, "mode")))
	if mode == "" {
		switch operation := strings.ToLower(strings.TrimSpace(stringParameter(node.Parameters, "operation"))); operation {
		case "", nodes.VectorOperationInsert:
			mode = nodes.VectorModeInsert
			issues = append(issues, Lossy{
				Severity: SeverityLossy, Field: "mode",
				Reason: "this store took its documents, with their vectors, on its main input; it goes out in n8n's insert mode, " +
					"which reads documents from a Default Data Loader and embeds them with an Embeddings sub-node, so attach both in n8n",
			})
		case nodes.VectorOperationSearch:
			mode = "load"
			issues = append(issues, Lossy{
				Severity: SeverityLossy, Field: "mode",
				Reason: "this store searched by a query vector; it goes out in n8n's load mode, " +
					"which embeds a prompt with an Embeddings sub-node, so attach one and set the prompt in n8n",
			})
		default:
			issues = append(issues, Lossy{
				Severity: SeverityDropped, Field: "operation",
				Reason: fmt.Sprintf("n8n's Simple Vector Store has no %s operation; the node goes out in n8n's default retrieve mode and does not do it there", operation),
			})
		}
	}
	switch mode {
	case strings.ToLower(nodes.VectorModeGetMany), "get_many", "search":
		mode = "load"
	}
	if mode != "" {
		parameters["mode"] = mode
	}
	if !unsetSetting(jsonField, node.Parameters["metadataFilter"]) {
		issues = append(issues, Lossy{
			Severity: SeverityDropped, Field: "metadataFilter",
			Reason: "n8n's Simple Vector Store has no metadata filter; the store goes out matching documents whatever their metadata",
		})
	}
	if distance := stringParameter(node.Parameters, "distance"); distance != "" && distance != nodes.VectorDistanceCosine {
		issues = append(issues, Lossy{
			Severity: SeverityDropped, Field: "distance",
			Reason: fmt.Sprintf("n8n's Simple Vector Store ranks by cosine similarity only; the %s distance was not carried", distance),
		})
	}
	return parameters, issues
}

// n8nOllamaDefaultModel is what n8n's Ollama nodes call when the node names
// no model.
const n8nOllamaDefaultModel = "llama3.2"

// embeddingsOllamaToKilas maps n8n's Embeddings Ollama onto this server's
// Embeddings node, pointed at Ollama's OpenAI-compatible API. The base URL
// lives in n8n's credential, which does not import, so Ollama's own default
// address is written and the note says to change it.
func embeddingsOllamaToKilas(node Node) (map[string]any, []Unsupported) {
	baseURL := openAICompatibleProviderFor("@n8n/n8n-nodes-langchain.lmChatOllama").baseURL
	parameters := map[string]any{"mode": "cluster", "baseUrl": baseURL}
	var issues []Unsupported
	if name := locatorName(node.Parameters["model"]); strings.TrimSpace(name) != "" {
		parameters["model"] = fromN8NValue(name)
	} else {
		parameters["model"] = n8nOllamaDefaultModel
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "model",
			Reason: fmt.Sprintf("the node names no model, which n8n reads as its default, %s; "+
				"that model was written explicitly, because vectors from another model would not match the stored ones", n8nOllamaDefaultModel),
		})
	}
	options, _ := node.Parameters["options"].(map[string]any)
	for _, key := range sortedKeys(options) {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the %q option has no counterpart on this server's Embeddings node and was not carried", key),
		})
	}
	return parameters, append(issues, Unsupported{
		Severity: SeverityLossy, Field: "credentials",
		Reason: fmt.Sprintf("this node's Ollama address came from an n8n credential, which does not import; the base URL was set to %s, "+
			"Ollama's OpenAI-compatible API on its default port — point it at your Ollama server before running. "+
			"No credential is needed: Ollama authenticates nobody", baseURL),
	})
}

// tokenSplitterToKilas maps n8n's Token Splitter. The parameters carry as
// they are; the token count does not, because n8n counts with the
// cl100k_base encoding and this server estimates tokens (a word, up to three
// digits, a run of symbols or of whitespace is one; a longer piece is one per
// four characters), so the import says the chunks will not break where
// n8n's did.
func tokenSplitterToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	return parameters, []Unsupported{{
		Severity: SeverityLossy, Field: "chunkSize",
		Reason: "n8n counts this splitter's tokens with the cl100k_base tokenizer; this server estimates them " +
			"(a word, up to three digits, a run of punctuation or of whitespace is one token, and a piece longer than " +
			"8 characters is one token per 4), so chunks are about the same size but break in different places",
	}}
}
