package nodes

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// VectorModeRetrieve is n8n's default vector-store mode, and the one a stored
// n8n node with no mode means. The store does nothing on its own: it hands
// itself, as a descriptor on an ai_vectorStore port, to the node that
// queries it (the Vector Store Tool).
const VectorModeRetrieve = "retrieve"

// vectorStoreSourceKind names the descriptor a vector store emits in
// retrieve mode: where its documents live and how to embed a query for them,
// with no tool naming. It is what the Vector Store Tool's vectorStore port
// reads.
const vectorStoreSourceKind = "vectorStoreSource"

// sourceFields describes the internal store a retrieve or retrieve-as-tool
// node reads: the collection, the distance it was created with, the metadata
// filter every match must satisfy, and the embeddings that turn a query into
// a vector. It carries no secret; the embeddings descriptor names its
// credential by id only.
func (executor *VectorStoreExecutor) sourceFields(ir workflow.IRNode, collection string, input workflow.NodeInput) (map[string]any, error) {
	fields := map[string]any{
		"nodeName":   ir.Name,
		"backend":    "internal",
		"collection": collection,
		"distance":   textValue(ir.Parameters["distance"], VectorDistanceCosine),
	}
	if embeddings := embeddingsDescriptorOf(input["embedding"]); embeddings != nil {
		fields["embeddings"] = embeddings
	}
	filter, err := vectorObject(ir.Parameters["metadataFilter"])
	if err != nil {
		return nil, fmt.Errorf("node %q: metadataFilter must be a JSON object", ir.Name)
	}
	if filter != nil {
		fields["metadataFilter"] = filter
	}
	return fields, nil
}

// executeRetrieve hands the store to the node reading its vectorStore port.
// Nothing is searched here: the reader embeds its own query when it runs.
func (executor *VectorStoreExecutor) executeRetrieve(ir workflow.IRNode, collection string, input workflow.NodeInput) (workflow.NodeOutput, error) {
	fields, err := executor.sourceFields(ir, collection, input)
	if err != nil {
		return nil, err
	}
	return retrieveDescriptor(ir, input, fields)
}

// sourceFields describes a customer PostgreSQL table the same way: table,
// columns and the postgres credential's id, never its secret.
func (executor *VectorStorePGVectorExecutor) sourceFields(ir workflow.IRNode, cfg pgvectorTableConfig, input workflow.NodeInput) map[string]any {
	fields := map[string]any{
		"nodeName":         ir.Name,
		"backend":          "postgres",
		"collection":       cfg.collection,
		"tableName":        cfg.table,
		"idColumn":         cfg.id,
		"contentColumn":    cfg.content,
		"metadataColumn":   cfg.metadata,
		"embeddingColumn":  cfg.embedding,
		"credentialId":     cfg.credentialID,
		"distanceStrategy": cfg.distanceStrategy,
	}
	if embeddings := embeddingsDescriptorOf(input["embedding"]); embeddings != nil {
		fields["embeddings"] = embeddings
	}
	return fields
}

// emitStore is executeRetrieve for a customer table. It never opens the
// database: the tool that reads the descriptor does, per query, through the
// same guard every other customer connection goes through.
func (executor *VectorStorePGVectorExecutor) emitStore(ir workflow.IRNode, cfg pgvectorTableConfig, input workflow.NodeInput) (workflow.NodeOutput, error) {
	return retrieveDescriptor(ir, input, executor.sourceFields(ir, cfg, input))
}

// retrieveDescriptor wraps a store's fields, and its reranker if it has one,
// as the one item its vectorStore port carries. A store with no embeddings is refused here, while the run can
// still name the node to fix, rather than on the first question a model asks.
func retrieveDescriptor(ir workflow.IRNode, input workflow.NodeInput, fields map[string]any) (workflow.NodeOutput, error) {
	if fields["embeddings"] == nil {
		return nil, fmt.Errorf("node %q: connect an Embeddings sub-node to the embedding port; the store cannot be queried without one", ir.Name)
	}
	// The reranker rides with the store, so whatever queries it reranks the
	// matches with it.
	if err := withStoreReranker(ir, input, fields); err != nil {
		return nil, err
	}
	fields["kind"] = vectorStoreSourceKind
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: fields}}}}, nil
}

// withSavedTopK holds a Top K that is written out to the store's bound. A new
// one outside it is refused where it is written (checkVectorStoreTopK); one in
// a version that was active before that goes on as it did. What an expression
// gives is not touched, and refused by the run.
func withSavedTopK(parameters map[string]any) map[string]any {
	number, written := numberIn(parameters["topK"])
	if !written || (number >= 1 && number <= MaxVectorTopK && number == math.Trunc(number)) {
		return parameters
	}
	parameters = maps.Clone(parameters)
	if number = math.Trunc(min(number, MaxVectorTopK)); number < 1 {
		number = DefaultVectorTopK
	}
	parameters["topK"] = number
	return parameters
}

// withStoreParameters runs a vector store node with the expressions in its
// parameters read. Get many and Delete read them for each item and run once for
// each; a store that documents go into is one store, whose fields and embeddings
// come to the same for every item. Without an expression the
// node runs once for all its items, as its parameters are the same for every one.
// The embeddings and the reranker connected to it are read with it.
//
// A store that is a sub-node is handed on as it is written instead, for the node
// that uses it to read for each of its own items (subNodeReader).
//
// run is given values, and must not look for expressions in them again: a value
// may be data that looks like one.
func withStoreParameters(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, run func(ir workflow.IRNode, input workflow.NodeInput) (workflow.NodeOutput, error)) (workflow.NodeOutput, error) {
	ir.Parameters = withSavedTopK(ir.Parameters)
	if kind, sub := storeDescriptorKind(ir.Parameters); sub {
		if holdsExpression(ir.Parameters) || portsReadItem(input) {
			return writtenSubNode(ctx, ir, kind, input)
		}
		return run(ir, input)
	}
	if vectorStoreModeOf(ir.Parameters) == VectorModeGetMany && textValue(ir.Parameters[VectorResultsKey], "") == VectorResultsDocuments {
		search := run
		run = func(ir workflow.IRNode, input workflow.NodeInput) (workflow.NodeOutput, error) {
			found, err := search(ir, input)
			if err != nil {
				return nil, err
			}
			return workflow.NodeOutput{matchDocuments(ir, found[0])}, nil
		}
	}
	if !holdsExpressionMarker(ir.Parameters) && !portsReadItem(input) {
		return run(ir, input)
	}
	items, given, known := storeItems(input, request)
	scopeOf := func(index int) expression.Context { return expressionContext(items[index], given, request, index) }
	connected := func(index int, input workflow.NodeInput) (workflow.NodeInput, error) {
		return subNodeReader{request: request}.readPorts(ctx, input, scopeOf(index))
	}
	read := func(index int) (workflow.IRNode, error) {
		parameters, err := expression.Resolve(ir.Parameters, scopeOf(index))
		if err != nil {
			return ir, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		resolved := ir
		resolved.Parameters = parameters
		return resolved, namesItsStore(ir, resolved, scopeOf(index))
	}
	if mode := vectorStoreModeOf(ir.Parameters); mode != VectorModeGetMany && mode != VectorOperationDelete {
		if mode == VectorModeInsert && !known {
			if err := readsUnknownItem(ir, input); err != nil {
				return nil, err
			}
		}
		resolved, err := read(0)
		if err != nil {
			return nil, err
		}
		if mode == VectorModeInsert {
			if err := oneStore(ir, resolved, len(items), read); err != nil {
				return nil, err
			}
			input, err = oneEmbedding(ir, input, len(items), connected)
		} else {
			input, err = connected(0, input)
		}
		if err != nil {
			return nil, err
		}
		return run(resolved, input)
	}
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		resolved, err := read(index)
		if err != nil {
			return nil, err
		}
		alone := maps.Clone(input)
		if alone == nil {
			alone = workflow.NodeInput{}
		}
		alone["main"] = []workflow.Item{item}
		if alone, err = connected(index, alone); err != nil {
			return nil, err
		}
		found, err := run(resolved, alone)
		if err != nil {
			return nil, err
		}
		for position := range found[0] {
			found[0][position].Paired = clonePaired(item.Paired)
		}
		output = append(output, found[0]...)
	}
	return workflow.NodeOutput{output}, nil
}

// storeItems are the items that the fields of a store are read for, and the input
// that $input is there. Documents come from a data loader, so the items of a store
// that takes them are those the loader made them from. They are not known of a
// loader whose data is pinned.
func storeItems(input workflow.NodeInput, request engine.Request) (items []workflow.Item, given workflow.NodeInput, known bool) {
	if items := input["main"]; len(items) > 0 {
		return items, input, true
	}
	if items := request.HandedTo(input["document"]); len(items) > 0 {
		given := maps.Clone(input)
		given["main"] = items
		return items, given, true
	}
	return []workflow.Item{{JSON: map[string]any{}}}, input, len(input["document"]) == 0
}

// readsUnknownItem refuses documents whose items are not known when the store, or the
// embeddings connected to it, reads the item.
func readsUnknownItem(ir workflow.IRNode, input workflow.NodeInput) error {
	places := map[string]any{}
	for _, key := range insertPlaces {
		places[key] = ir.Parameters[key]
	}
	for _, descriptor := range descriptorsFrom(input["embedding"]) {
		places[textValue(descriptor["nodeName"], "")] = descriptor[modelWrittenKey]
	}
	if !readsAny(places, "$json", "$input", "$binary", "$item") {
		return nil
	}
	return fmt.Errorf("node %q: an expression reads the item that the documents were made from, and the saved output of the data loader does not say which that is: "+
		"run the whole workflow, without pinned data on the data loader", ir.Name)
}

// insertPlaces are the fields that say which store documents go into.
var insertPlaces = []string{"collection", "tableName", "qdrantCollection", "pineconeIndex", "pineconeNamespace"}

// namesItsStore is namesItsPlace for a store that is a step: what it writes to or
// deletes from, and what it searches.
func namesItsStore(ir, resolved workflow.IRNode, scope expression.Context) error {
	written, read := ir.Parameters, resolved.Parameters
	if vectorStoreModeOf(ir.Parameters) != VectorModeGetMany {
		// A filter that was typed for another mode does nothing here.
		written, read = map[string]any{}, map[string]any{}
		for _, key := range insertPlaces {
			written[key], read[key] = ir.Parameters[key], resolved.Parameters[key]
		}
	}
	if err := namesItsPlace(written, read, scope); err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return nil
}

// oneStore refuses documents whose items name different stores. All of them go
// into the first item's, where one customer's text would be found by another.
func oneStore(ir, first workflow.IRNode, items int, read func(index int) (workflow.IRNode, error)) error {
	for _, key := range insertPlaces {
		if !holdsExpressionMarker(ir.Parameters[key]) {
			continue
		}
		for index := 1; index < items; index++ {
			resolved, err := read(index)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(resolved.Parameters[key], first.Parameters[key]) {
				return fmt.Errorf("node %q: the items name different stores in %s, and all documents of a run go into one: "+
					"put a Loop Over Items node with batch size 1 before it", ir.Name, key)
			}
		}
	}
	return nil
}

// oneEmbedding is a store's input with the embeddings read, and refuses documents
// whose items name different ones: the texts of all go to one service.
func oneEmbedding(ir workflow.IRNode, input workflow.NodeInput, items int, connected func(index int, input workflow.NodeInput) (workflow.NodeInput, error)) (workflow.NodeInput, error) {
	first, err := connected(0, input)
	if err != nil || !portsReadItem(input) {
		return first, err
	}
	for index := 1; index < items; index++ {
		other, err := connected(index, input)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(other["embedding"], first["embedding"]) {
			return nil, fmt.Errorf("node %q: the items name different settings in %q, and the texts of all documents of a run go to one service: "+
				"put a Loop Over Items node with batch size 1 before it", ir.Name, textValue(embeddingsDescriptorOf(first["embedding"])["nodeName"], "Embeddings"))
		}
	}
	return first, nil
}

// What Get many gives: one item with the list of matches, or an item for each
// document it found, which is what the steps after an n8n store read.
const (
	VectorResultsKey       = "resultsAs"
	VectorResultsMatches   = "matches"
	VectorResultsDocuments = "documents"
)

func vectorResultsProperty() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: VectorResultsKey, Label: "Results", Kind: node.PropertyOptions, Default: VectorResultsMatches,
		Options: []node.PropertyOption{
			{Label: "One item with all matches", Value: VectorResultsMatches},
			{Label: "One item per document", Value: VectorResultsDocuments},
		},
		Description: "One item per document gives each as document.pageContent and document.metadata, with its score.",
		VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: VectorModeGetMany}},
	}
}

// matchDocuments is an item for each match of a search.
func matchDocuments(ir workflow.IRNode, found []workflow.Item) []workflow.Item {
	documents := []workflow.Item{}
	for _, item := range found {
		matches, _ := item.JSON["matches"].([]any)
		for _, raw := range matches {
			match, _ := raw.(map[string]any)
			document := map[string]any{"pageContent": match["text"]}
			if include, set := ir.Parameters["includeDocumentMetadata"].(bool); include || !set {
				document["metadata"] = match["metadata"]
			}
			fields := map[string]any{"document": document, "id": match["id"]}
			switch {
			case match["score"] != nil:
				fields["score"] = match["score"]
			case match["similarity"] != nil:
				fields["score"] = match["similarity"]
			case ir.Type == VectorStoreNodeType && textValue(ir.Parameters["distance"], VectorDistanceCosine) == VectorDistanceCosine:
				fields["score"] = 1 - numberValue(match["distance"])
			default:
				fields["score"] = match["distance"]
			}
			if score, reranked := match[RerankScoreKey]; reranked {
				fields[RerankScoreKey] = score
			}
			documents = append(documents, workflow.Item{JSON: fields, Paired: clonePaired(item.Paired)})
		}
	}
	return documents
}
