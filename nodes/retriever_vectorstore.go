// The Vector Store Retriever: a sub-node that hands a vector store to the
// Question and Answer Chain as its retriever.
//
// It is the n8n retrieverVectorStore shape. A vector store in retrieve mode
// hangs off its vectorStore port, and its retriever output goes into the
// chain's retriever port. Like every sub-node here it searches nothing on its
// own: it emits a descriptor naming the store and how many documents to take,
// and the chain embeds each question and retrieves when it runs.
package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Vector Store Retriever identity.
const (
	RetrieverVectorStoreExecutorID = "core.retrieverVectorStore"
	RetrieverVectorStoreNodeType   = "kilasflow.retrieverVectorStore"
)

// retrieverDescriptorKind names the descriptor the retriever puts on its
// retriever port: the store's own retrieve descriptor, carried whole, and the
// number of documents to take per question.
const retrieverDescriptorKind = "vectorStoreRetriever"

func retrieverVectorStoreNode() node.Definition {
	return node.Definition{
		Type:        RetrieverVectorStoreNodeType,
		Version:     workflow.V(1),
		DisplayName: "Vector Store Retriever",
		Description: "Gives a Question and Answer Chain a vector store to answer from: for each question the chain retrieves the closest documents.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "retriever"},
		IconLight:   chainArtwork("retriever"),
		IconColor:   "#0ea5e9",
		Inputs: []workflow.Port{{
			Name: "vectorStore", DisplayName: "Vector Store", Kind: workflow.ConnectionVectorStore,
			Required: true, MaxConnections: 1,
		}},
		Outputs: []workflow.Port{{Name: "retriever", DisplayName: "Retriever", Kind: workflow.ConnectionRetriever}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "topK", Label: "Top K", Kind: node.PropertyNumber, Default: float64(DefaultVectorTopK),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(MaxVectorTopK)},
				Description: fmt.Sprintf("How many documents to retrieve for each question, from 1 to %d. An expression is read for each item.", MaxVectorTopK),
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RetrieverVectorStoreExecutorID,
		Validate:       validateRetrieverVectorStore,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Retrievers"}}},
	}
}

func validateRetrieverVectorStore(n workflow.Node) error {
	// What an expression gives is checked when it is read.
	if raw := n.Parameters["topK"]; raw != nil && !expression.IsExpression(raw) {
		if _, err := vectorToolTopK(raw); err != nil {
			return err
		}
	}
	return nil
}

// executeRetrieverVectorStore emits the retriever descriptor. The store's
// descriptor names its credentials by id only, so nothing secret is carried;
// the chain resolves them when it retrieves.
func executeRetrieverVectorStore(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store, found, err := soleDescriptor(input["vectorStore"], "vectorStore")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !found {
		return nil, fmt.Errorf("node %q: connect a vector store in Retrieve mode to the vectorStore port", ir.Name)
	}
	if textValue(store["kind"], "") != vectorStoreSourceKind {
		return nil, fmt.Errorf("node %q: the vectorStore port accepts only a vector store in Retrieve mode; %q is not one",
			ir.Name, textValue(store["nodeName"], ""))
	}
	topK := DefaultVectorTopK
	if raw, present := ir.Parameters["topK"]; present && raw != nil {
		if topK, err = vectorToolTopK(raw); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind":     retrieverDescriptorKind,
		"nodeName": ir.Name,
		"topK":     topK,
		"store":    store,
	}}}}}, nil
}

// retrieverFrom turns a retriever descriptor into the search the chain runs
// per question. It reuses the agent's retrieve-as-tool search whole — the
// same refusal when the install has no vector store, the same tenant from the
// execution, the same customer PostgreSQL guard and outbound policy — so a
// store answers a chain exactly as it answers an agent.
//
// The descriptor is checked again here rather than trusted: it may reach the
// chain from pinned data or an import without passing through the retriever.
func (executor *AgentExecutor) retrieverFrom(ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, string, error) {
	if kind := textValue(descriptor["kind"], ""); kind != retrieverDescriptorKind {
		return nil, "", fmt.Errorf("node %q: the retriever port accepts only a Vector Store Retriever; it carries a %q descriptor", ir.Name, kind)
	}
	nodeName := textValue(descriptor["nodeName"], "retriever")
	store, _ := descriptor["store"].(map[string]any)
	if textValue(store["kind"], "") != vectorStoreSourceKind {
		return nil, "", fmt.Errorf("node %q: retriever %q carries no vector store in Retrieve mode", ir.Name, nodeName)
	}
	topK := DefaultVectorTopK
	if raw, present := descriptor["topK"]; present && raw != nil {
		var err error
		if topK, err = vectorToolTopK(raw); err != nil {
			return nil, "", fmt.Errorf("node %q: retriever %q: %w", ir.Name, nodeName, err)
		}
	}
	search := make(map[string]any, len(store)+4)
	for key, value := range store {
		search[key] = value
	}
	search["kind"] = toolKindVectorStore
	search["name"] = nodeName
	search["nodeName"] = nodeName
	search["topK"] = topK
	tool, err := executor.vectorStoreToolFrom(ir, search, request)
	if err != nil {
		return nil, "", err
	}
	return tool, nodeName, nil
}

// retrievedPassages runs one question through a retrieve-as-tool search and
// returns the text of each match, in the store's order, blanks left out.
// label names the caller in the one error it adds itself.
func retrievedPassages(ctx context.Context, search ai.Tool, question, label string) ([]string, error) {
	query, err := json.Marshal(map[string]string{"query": question})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	raw, err := search.Invoke(ctx, query)
	if err != nil {
		return nil, err
	}
	var found struct {
		Matches []struct {
			Text string `json:"text"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(raw), &found); err != nil {
		return nil, fmt.Errorf("%s: read the retrieved documents: %w", label, err)
	}
	passages := make([]string, 0, len(found.Matches))
	for _, match := range found.Matches {
		if text := strings.TrimSpace(match.Text); text != "" {
			passages = append(passages, text)
		}
	}
	return passages, nil
}

// writeReferencePassages numbers the passages into a prompt, holding them to
// maxVectorAnswerPassageBytes: the passages that fit go whole, the one that
// crosses the bound is cut, and the prompt says so.
func writeReferencePassages(prompt *strings.Builder, passages []string) {
	budget := maxVectorAnswerPassageBytes
	for index, passage := range passages {
		if budget <= 0 {
			prompt.WriteString("\n[Further passages were left out: the reference text is capped at 64 KiB.]\n")
			break
		}
		if len(passage) > budget {
			passage = strings.ToValidUTF8(passage[:budget], "") + " [cut: the reference text is capped at 64 KiB]"
			budget = 0
		} else {
			budget -= len(passage)
		}
		fmt.Fprintf(prompt, "\n[%d] %s\n", index+1, passage)
	}
}
