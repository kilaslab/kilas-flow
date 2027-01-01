package nodes

// The Cohere reranker (FEAT-gt1dor): a sub-node a vector store reranks its
// matches with. Like n8n's `rerankerCohere`, it does nothing on its own: it
// emits a reranker descriptor on its Reranker port, and a vector store with
// `useReranker` on, in Get Many, Retrieve as Tool or Retrieve mode, sends the
// candidates it found to Cohere's /v2/rerank and keeps the top N in the order
// Cohere ranks them.
//
// The descriptor carries the credential's ID, never the key: it is an item,
// persisted in the execution record, and may ride inside a tool descriptor to
// an agent. The key is resolved when the call is made, its type checked, its
// domain scope checked against the address the call goes to, and the scope
// carried on the request's context so a redirect cannot take the key
// elsewhere, as the Cohere embeddings node does.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Cohere reranker's identity, under n8n's node name.
const (
	RerankerCohereExecutorID = "core.rerankerCohere"
	RerankerCohereNodeType   = "kilasflow.rerankerCohere"
)

// n8n's defaults, written by a new node and read for an imported one that
// names none.
const (
	DefaultCohereRerankModel = "rerank-v3.5"
	DefaultRerankerTopN      = 3
)

// rerankerDescriptorKind names the descriptor on a Reranker port.
const rerankerDescriptorKind = "reranker"

// rerankerProviderCohere is the only reranker provider so far; the
// descriptor names it so another can be told apart later.
const rerankerProviderCohere = "cohere"

// RerankScoreKey is where a reranked match carries Cohere's relevance score:
// beside the store's own score or distance, which it keeps as they were.
const RerankScoreKey = "relevanceScore"

// emptyRerankDocument stands in for a match with no text: Cohere refuses an
// empty document, and leaving the match out would shift every index after it.
const emptyRerankDocument = " "

// rerankTimeout bounds one rerank call.
const rerankTimeout = 60 * time.Second

func rerankerCohereNode() node.Definition {
	return node.Definition{
		Type:        RerankerCohereNodeType,
		Version:     workflow.V(1),
		Credentials: []node.CredentialRequirement{{Type: CohereCredentialType, Required: true}},
		DisplayName: "Reranker Cohere",
		Description: "Reorders a vector store's matches by how relevant Cohere's rerank model finds each to the query, and keeps the top N. Attach it to a Vector Store with Rerank results on.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:arrow-down-wide-narrow"},
		IconColor:   "#a855f7",
		Subtitle:    "{{ $parameter.modelName }}",
		Outputs:     []workflow.Port{{Name: "reranker", Kind: workflow.ConnectionReranker}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "notice", Label: "Connect this to a vector store", Kind: node.PropertyNotice,
				Description: "A reranker is configuration for a vector store rather than a step of its own. " +
					"Turn on Rerank results on the store and wire this node's Reranker output into the store's Reranker input.",
			},
			{
				Key: "modelName", Label: "Model", Kind: node.PropertyOptions, Default: DefaultCohereRerankModel,
				Description: "The Cohere rerank model.",
				Options: []node.PropertyOption{
					{Label: "rerank-v3.5", Value: "rerank-v3.5"},
					{Label: "rerank-english-v3.0", Value: "rerank-english-v3.0"},
					{Label: "rerank-multilingual-v3.0", Value: "rerank-multilingual-v3.0"},
				},
			},
			{
				Key: "topN", Label: "Top N", Kind: node.PropertyNumber, Default: float64(DefaultRerankerTopN),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(MaxVectorTopK)},
				Description: fmt.Sprintf("How many of the store's matches to keep after reranking, from 1 to %d. The store's own limit is how many candidates are reranked.", MaxVectorTopK),
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RerankerCohereExecutorID,
		Validate:       validateRerankerCohere,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Rerankers"}}},
	}
}

func validateRerankerCohere(n workflow.Node) error {
	if raw, present := n.Parameters["topN"]; present && raw != nil && !expression.IsExpression(raw) {
		if _, err := rerankerTopN(raw); err != nil {
			return err
		}
	}
	if raw, present := n.Parameters["modelName"]; present {
		if model, isText := raw.(string); isText && strings.TrimSpace(model) == "" {
			return fmt.Errorf("modelName is required: name the Cohere rerank model")
		}
	}
	return nil
}

// rerankerTopN reads topN as a whole number within the store's search bound,
// refusing anything else rather than rounding it.
func rerankerTopN(raw any) (int, error) {
	switch raw.(type) {
	case float64, int, json.Number:
	default:
		return 0, fmt.Errorf("topN must be a whole number from 1 to %d", MaxVectorTopK)
	}
	value := numberValue(raw)
	if value != math.Trunc(value) || value < 1 || value > MaxVectorTopK {
		return 0, fmt.Errorf("topN must be a whole number from 1 to %d, got %v", MaxVectorTopK, raw)
	}
	return int(value), nil
}

// executeRerankerCohere emits the reranker's descriptor. Nothing is called
// here: the store reranks through the descriptor when it has candidates.
//
// modelName and topN may be expressions, as validation and the importer let
// them be. Like the other sub-nodes that configure a parent, the node runs
// once, so they are resolved against its first input item, or an empty one
// when it has none, before they are read.
func executeRerankerCohere(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credentialID := strings.TrimSpace(ir.Credentials[CohereCredentialType])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, CohereCredentialType)
	}
	item := workflow.Item{JSON: map[string]any{}}
	if items := input["main"]; len(items) > 0 {
		item = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	model := DefaultCohereRerankModel
	if raw, present := parameters["modelName"]; present && raw != nil {
		text, isText := raw.(string)
		if !isText || strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("node %q: modelName is required: name the Cohere rerank model", ir.Name)
		}
		model = strings.TrimSpace(text)
	}
	topN := DefaultRerankerTopN
	if raw, present := parameters["topN"]; present && raw != nil {
		if topN, err = rerankerTopN(resolvedNumber(raw)); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind":         rerankerDescriptorKind,
		"provider":     rerankerProviderCohere,
		"nodeName":     ir.Name,
		"model":        model,
		"topN":         float64(topN),
		"credentialId": credentialID,
	}}}}}, nil
}

// resolvedNumber reads a number an expression produced: any integer type
// as a float64, and text that is a number as that number, so `{{ 2 }}` and
// `{{ $json.n }}` (with n "2") are the number they name. Anything else is
// returned as it is, for rerankerTopN to refuse.
func resolvedNumber(raw any) any {
	switch typed := raw.(type) {
	case int64:
		return float64(typed)
	case int32:
		return float64(typed)
	case float32:
		return float64(typed)
	case string:
		if number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
			return number
		}
	}
	return raw
}

// useRerankerProperty is the store parameter, under n8n's name, that adds a
// Reranker input to a store that searches. limitLabel is the label of the
// store's own topK parameter (Top K or Limit), which the description names.
func useRerankerProperty(limitLabel string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "useReranker", Label: "Rerank results", Kind: node.PropertyBoolean, Default: false,
		Description: "Send the matches a search finds to a connected reranker and keep its top N, most relevant first, each with its relevanceScore. " +
			"Applies in Get many, Retrieve as tool and Retrieve modes; " + limitLabel + " is how many candidates are reranked.",
	}
}

// withRerankerValidation adds the useReranker check to a store's own
// validator: Rerank Results decides the store's ports, so it must be on or
// off, never an expression, which would leave the port out and the reranker
// silently unused.
func withRerankerValidation(validate workflow.ConfigValidator) workflow.ConfigValidator {
	return func(n workflow.Node) error {
		if validate != nil {
			if err := validate(n); err != nil {
				return err
			}
		}
		return validateUseReranker(n.Parameters)
	}
}

// validateUseReranker refuses a useReranker that is not a plain on or off.
func validateUseReranker(parameters map[string]any) error {
	raw, present := parameters["useReranker"]
	if !present || raw == nil {
		return nil
	}
	if expression.IsExpression(raw) {
		return fmt.Errorf("useReranker (Rerank results) cannot be an expression: it decides whether the store has a Reranker input, so set it on or off")
	}
	if _, isBool := raw.(bool); !isBool {
		return fmt.Errorf("useReranker (Rerank results) must be on or off, got %v", raw)
	}
	return nil
}

// rerankerPort is the Reranker input a store with useReranker on requires.
func rerankerPort() workflow.Port {
	return workflow.Port{Name: "reranker", DisplayName: "Reranker", Kind: workflow.ConnectionReranker, Required: true, MaxConnections: 1}
}

// storeUsesReranker reads a store's useReranker parameter. Only a literal
// true turns it on: an expression cannot decide the node's ports.
func storeUsesReranker(parameters map[string]any) bool {
	on, _ := parameters["useReranker"].(bool)
	return on
}

// storeReranker returns the reranker descriptor a store in a searching mode
// was given, nil when useReranker is off. With it on, a missing or foreign
// descriptor is an error naming the node, since the compiler requires the
// port and a graph that reached here without one skipped it.
func storeReranker(ir workflow.IRNode, input workflow.NodeInput) (map[string]any, error) {
	if !storeUsesReranker(ir.Parameters) {
		return nil, nil
	}
	descriptor, found, err := soleDescriptor(input["reranker"], "reranker")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !found {
		return nil, fmt.Errorf("node %q: Rerank results is on, so connect a reranker such as Reranker Cohere to the reranker port", ir.Name)
	}
	if textValue(descriptor["kind"], "") != rerankerDescriptorKind {
		return nil, fmt.Errorf("node %q: the reranker port accepts only a reranker; %q is not one", ir.Name, textValue(descriptor["nodeName"], ""))
	}
	return descriptor, nil
}

// withStoreReranker adds the store's reranker descriptor, when it has one,
// to the fields a retrieve or retrieve-as-tool descriptor carries.
func withStoreReranker(ir workflow.IRNode, input workflow.NodeInput, fields map[string]any) error {
	reranker, err := storeReranker(ir, input)
	if err != nil {
		return err
	}
	if reranker != nil {
		fields["reranker"] = reranker
	}
	return nil
}

// RerankedIndex is one document Cohere kept: its position in the list it was
// sent, and its relevance score.
type RerankedIndex struct {
	Index int
	Score float64
}

// RerankFromDescriptor reranks documents against query with the reranker a
// descriptor names, returning at most its top N, most relevant first. No
// documents means no call.
func (executor *EmbeddingsExecutor) RerankFromDescriptor(ctx context.Context, nodeName string, descriptor map[string]any, request engine.Request, query string, documents []string) ([]RerankedIndex, error) {
	if executor == nil {
		return nil, fmt.Errorf("node %q: reranking is not configured on this install", nodeName)
	}
	if len(documents) == 0 {
		return nil, nil
	}
	if textValue(descriptor["kind"], "") != rerankerDescriptorKind {
		return nil, fmt.Errorf("node %q: the reranker descriptor is not one", nodeName)
	}
	if provider := textValue(descriptor["provider"], ""); provider != rerankerProviderCohere {
		return nil, fmt.Errorf("node %q: the reranker provider %q is not one this server knows", nodeName, provider)
	}
	rerankerName := textValue(descriptor["nodeName"], "Reranker Cohere")
	credentialID := strings.TrimSpace(textValue(descriptor["credentialId"], ""))
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: reranker %q needs a %s credential holding the API key", nodeName, rerankerName, CohereCredentialType)
	}
	if request.Credentials == nil {
		return nil, fmt.Errorf("node %q: credentials are not available in this runtime", nodeName)
	}
	secret, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", nodeName, err)
	}
	if secret.Type != CohereCredentialType {
		return nil, fmt.Errorf("node %q: credential %q is a %s credential, not %s", nodeName, secret.Name, secret.Type, CohereCredentialType)
	}
	apiKey := strings.TrimSpace(secret.Fields["apiKey"])
	if apiKey == "" {
		return nil, fmt.Errorf("node %q: credential %q holds no API key", nodeName, secret.Name)
	}
	model := strings.TrimSpace(textValue(descriptor["model"], DefaultCohereRerankModel))
	if model == "" {
		model = DefaultCohereRerankModel
	}
	topN := positiveInt(numberValue(descriptor["topN"]))
	if topN == 0 {
		topN = DefaultRerankerTopN
	}
	topN = min(topN, len(documents))

	base := strings.TrimRight(strings.TrimSpace(secret.Fields["url"]), "/")
	if base == "" {
		base = defaultCohereBaseURL
	}
	address := base + "/v2/rerank"
	target, err := url.Parse(address)
	if err != nil || target.Host == "" {
		return nil, fmt.Errorf("node %q: the Cohere address in credential %q is not a valid URL", nodeName, secret.Name)
	}
	if err := executor.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", nodeName, err)
	}
	if !secret.AllowsHost(target.Host) {
		return nil, fmt.Errorf("node %q: credential %q is not allowed for host %q", nodeName, secret.Name, target.Hostname())
	}
	ctx = safehttp.WithCredentialScope(ctx, secret.RedirectScope())

	body, err := json.Marshal(map[string]any{"model": model, "query": query, "documents": documents, "top_n": topN})
	if err != nil {
		return nil, fmt.Errorf("node %q: the Cohere rerank request does not encode as JSON: %w", nodeName, err)
	}
	ctx, cancel := context.WithTimeout(ctx, rerankTimeout)
	defer cancel()
	outbound, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("node %q: the Cohere rerank request could not be built: %w", nodeName, err)
	}
	outbound.Header.Set("Content-Type", "application/json")
	outbound.Header.Set("Accept", "application/json")
	outbound.Header.Set("Authorization", "Bearer "+apiKey)
	response, err := awaiting.Do(executor.client, outbound)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", nodeName, safehttp.RedactError(err))
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("node %q: the Cohere rerank response could not be read: %w", nodeName, err)
	}
	if response.StatusCode != http.StatusOK {
		message := providerErrorMessage(payload, apiKey)
		return nil, fmt.Errorf("node %q: reranker %q: Cohere refused the rerank request with status %d: %s",
			nodeName, rerankerName, response.StatusCode, message)
	}
	ranked, err := decodeCohereRerank(payload, len(documents))
	if err != nil {
		return nil, fmt.Errorf("node %q: reranker %q: the Cohere rerank response did not decode: %w", nodeName, rerankerName, err)
	}
	if len(ranked) > topN {
		ranked = ranked[:topN]
	}
	return ranked, nil
}

// decodeCohereRerank reads v2's {"results":[{"index","relevance_score"}]}.
// An index outside the documents sent, or one named twice, is refused: it
// would put a document in the answer that was never asked about, or twice.
// The results keep Cohere's order, most relevant first, sorted again only if
// they arrive out of order.
func decodeCohereRerank(payload []byte, documents int) ([]RerankedIndex, error) {
	var decoded struct {
		Results *[]struct {
			Index          *int     `json:"index"`
			RelevanceScore *float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return nil, err
	}
	if decoded.Results == nil {
		return nil, fmt.Errorf("the answer has no results")
	}
	seen := make(map[int]bool, len(*decoded.Results))
	ranked := make([]RerankedIndex, 0, len(*decoded.Results))
	for position, result := range *decoded.Results {
		if result.Index == nil || result.RelevanceScore == nil {
			return nil, fmt.Errorf("result %d has no index or no relevance_score", position+1)
		}
		index := *result.Index
		if index < 0 || index >= documents {
			return nil, fmt.Errorf("result %d names document %d, but %d were sent", position+1, index, documents)
		}
		if seen[index] {
			return nil, fmt.Errorf("result %d names document %d a second time", position+1, index)
		}
		seen[index] = true
		ranked = append(ranked, RerankedIndex{Index: index, Score: *result.RelevanceScore})
	}
	sortRerankedByScore(ranked)
	return ranked, nil
}

// sortRerankedByScore orders by relevance, highest first, keeping the
// answer's own order among equal scores.
func sortRerankedByScore(ranked []RerankedIndex) {
	for index := 1; index < len(ranked); index++ {
		for back := index; back > 0 && ranked[back].Score > ranked[back-1].Score; back-- {
			ranked[back], ranked[back-1] = ranked[back-1], ranked[back]
		}
	}
}

// rerankMatchMaps reranks a list of match objects whose text is under
// textKey, returning the kept ones, most relevant first, each a copy with
// RerankScoreKey set. A match with no text is sent as a single space
// (emptyRerankDocument) rather than "", which Cohere refuses, so positions
// stay aligned with the list and the match is still ranked, low.
func (executor *EmbeddingsExecutor) rerankMatchMaps(ctx context.Context, nodeName string, descriptor map[string]any, request engine.Request, query string, matches []any, textOf func(map[string]any) string) ([]any, error) {
	if descriptor == nil || len(matches) == 0 {
		return matches, nil
	}
	documents := make([]string, len(matches))
	objects := make([]map[string]any, len(matches))
	for index, raw := range matches {
		object, _ := raw.(map[string]any)
		if object == nil {
			return nil, fmt.Errorf("node %q: match %d is not an object and cannot be reranked", nodeName, index+1)
		}
		objects[index] = object
		documents[index] = textOf(object)
		if strings.TrimSpace(documents[index]) == "" {
			documents[index] = emptyRerankDocument
		}
	}
	ranked, err := executor.RerankFromDescriptor(ctx, nodeName, descriptor, request, query, documents)
	if err != nil {
		return nil, err
	}
	kept := make([]any, 0, len(ranked))
	for _, result := range ranked {
		copied := make(map[string]any, len(objects[result.Index])+1)
		for key, value := range objects[result.Index] {
			copied[key] = value
		}
		copied[RerankScoreKey] = result.Score
		kept = append(kept, copied)
	}
	return kept, nil
}

// matchText is the text of a store's match object: its text, or a
// document's pageContent.
func matchText(match map[string]any) string {
	if text := textValue(match["text"], ""); text != "" {
		return text
	}
	if document, ok := match["document"].(map[string]any); ok {
		return textValue(document["pageContent"], "")
	}
	return textValue(match["pageContent"], "")
}

// rerankItems reranks one query's output items in place of the list, for a
// store whose Get Many answers one item per match. A kept item keeps its
// binary data and paired item; only its JSON gains the relevance score.
func (executor *EmbeddingsExecutor) rerankItems(ctx context.Context, nodeName string, descriptor map[string]any, request engine.Request, query string, items []workflow.Item) ([]workflow.Item, error) {
	if descriptor == nil || len(items) == 0 {
		return items, nil
	}
	documents := make([]string, len(items))
	for index, item := range items {
		documents[index] = matchText(item.JSON)
		if strings.TrimSpace(documents[index]) == "" {
			documents[index] = emptyRerankDocument
		}
	}
	ranked, err := executor.RerankFromDescriptor(ctx, nodeName, descriptor, request, query, documents)
	if err != nil {
		return nil, err
	}
	out := make([]workflow.Item, 0, len(ranked))
	for _, result := range ranked {
		kept := items[result.Index]
		copied := make(map[string]any, len(kept.JSON)+1)
		for key, value := range kept.JSON {
			copied[key] = value
		}
		copied[RerankScoreKey] = result.Score
		kept.JSON = copied
		out = append(out, kept)
	}
	return out, nil
}
