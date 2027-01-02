package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Pinecone's REST API, as the node calls it.
const (
	// pineconeControlRoot is the control plane, where an index is described.
	pineconeControlRoot = "https://api.pinecone.io"
	// pineconeHostSuffix is the domain every index host Pinecone hands out
	// sits under. A described host outside it is refused.
	pineconeHostSuffix = ".pinecone.io"
	// pineconeUpsertBatch is the most vectors one upsert carries. Pinecone
	// takes up to 1,000, but a request is also capped at 2 MB, which a few
	// hundred wide vectors with their text already reach.
	pineconeUpsertBatch = 100
	// pineconeUpsertBytes keeps one upsert's body under Pinecone's 2 MB
	// request limit, with room for the envelope.
	pineconeUpsertBytes = 1900 * 1024
	// pineconeMetadataBytes is Pinecone's limit on one record's metadata,
	// 40 KB, measured on its JSON encoding.
	pineconeMetadataBytes = 40 * 1024
	// pineconeTextKey is the metadata key a document's text is kept under:
	// the key LangChain's Pinecone store, and so n8n, read and write, so an
	// index either side filled reads the same on the other.
	pineconeTextKey = "text"
)

// pineconeAPI calls Pinecone through the deployment's outbound policy.
type pineconeAPI struct {
	policy safehttp.Policy
	client *http.Client
	// controlRoot is the control plane's address.
	controlRoot string
	// indexBase turns a checked index host into the address requests go to.
	// It is a seam for tests; the default is https and the host itself.
	indexBase func(host string) string
}

// newPineconeAPI builds the client. Pinecone never redirects an API call, so
// none is followed: a 3xx is reported as the answer it is, and a write is
// never replayed somewhere else.
func newPineconeAPI(policy safehttp.Policy) *pineconeAPI {
	client := *safehttp.NewClient(policy)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &pineconeAPI{
		policy:      policy,
		client:      &client,
		controlRoot: pineconeControlRoot,
		indexBase:   func(host string) string { return "https://" + host },
	}
}

// pineconeSession is one run's view of the API: the resolved credential and
// the request's scrubber, so every call signs and reports alike.
type pineconeSession struct {
	api        *pineconeAPI
	credential engine.Credential
	scrub      func(string) string
}

// pineconeIndex is what describing an index tells the node.
type pineconeIndex struct {
	name, host, metric string
	dimension          int
}

// pineconeAnswer is a raw answer: its status and body.
type pineconeAnswer struct {
	status int
	body   []byte
}

// call sends one request. The policy admits the URL and the credential's
// scope admits the host before the key is placed on it.
func (session pineconeSession) call(ctx context.Context, method, target string, body any) (pineconeAnswer, error) {
	parsed, err := url.Parse(target)
	if err != nil {
		return pineconeAnswer{}, fmt.Errorf("the Pinecone address could not be built")
	}
	if err := session.api.policy.CheckURL(parsed); err != nil {
		return pineconeAnswer{}, safehttp.RedactError(err)
	}
	var payload *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return pineconeAnswer{}, fmt.Errorf("the Pinecone request could not be encoded: %w", err)
		}
		payload = bytes.NewReader(encoded)
	}
	var httpRequest *http.Request
	if payload != nil {
		httpRequest, err = http.NewRequestWithContext(ctx, method, parsed.String(), payload)
	} else {
		httpRequest, err = http.NewRequestWithContext(ctx, method, parsed.String(), nil)
	}
	if err != nil {
		return pineconeAnswer{}, fmt.Errorf("the Pinecone request could not be built")
	}
	if body != nil {
		httpRequest.Header.Set("Content-Type", "application/json")
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("X-Pinecone-Api-Version", PineconeAPIVersion)
	if err := session.credential.ScopeRequest(httpRequest); err != nil {
		return pineconeAnswer{}, err
	}
	if err := credentials.Apply(httpRequest, session.credential.Type, session.credential.Fields); err != nil {
		return pineconeAnswer{}, err
	}
	response, err := awaiting.Do(session.api.client, httpRequest)
	if err != nil {
		return pineconeAnswer{}, fmt.Errorf("Pinecone could not be reached: %w", safehttp.RedactError(err))
	}
	contents, truncated, err := session.api.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return pineconeAnswer{}, fmt.Errorf("read the Pinecone answer: %w", err)
	}
	if truncated {
		return pineconeAnswer{}, fmt.Errorf("the Pinecone answer exceeds the configured size limit")
	}
	return pineconeAnswer{status: response.StatusCode, body: contents}, nil
}

// refusal describes an answer that is not a success: what was asked, the
// status, and Pinecone's own message. The control plane wraps its message in
// an error object and the data plane does not; both are read.
func (session pineconeSession) refusal(action string, answer pineconeAnswer) error {
	var decoded struct {
		Message string `json:"message"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	detail := ""
	if json.Unmarshal(answer.body, &decoded) == nil {
		detail = strings.TrimSpace(decoded.Error.Message)
		if detail == "" {
			detail = strings.TrimSpace(decoded.Message)
		}
	}
	if detail == "" {
		detail = strings.TrimSpace(string(answer.body))
	}
	if session.scrub != nil {
		detail = session.scrub(detail)
	}
	if len(detail) > 300 {
		detail = strings.ToValidUTF8(detail[:300], "") + "…"
	}
	switch answer.status {
	case http.StatusUnauthorized:
		return fmt.Errorf("Pinecone refused the API key (401) to %s; check the %s credential", action, PineconeCredentialType)
	case http.StatusForbidden:
		return fmt.Errorf("Pinecone refused to %s (403): the API key's project or role does not allow it: %s", action, detail)
	case http.StatusTooManyRequests:
		return fmt.Errorf("Pinecone is rate limiting this project (429) and refused to %s: %s", action, detail)
	}
	if detail == "" {
		return fmt.Errorf("Pinecone answered %d to %s", answer.status, action)
	}
	return fmt.Errorf("Pinecone answered %d to %s: %s", answer.status, action, detail)
}

// describe looks the index up on the control plane and checks the host it
// names before anything is sent there.
func (session pineconeSession) describe(ctx context.Context, name string) (pineconeIndex, error) {
	if !pineconeIndexName.MatchString(name) {
		return pineconeIndex{}, fmt.Errorf("pineconeIndex %q is not a Pinecone index name: lowercase letters, digits and hyphens, at most 45 characters", name)
	}
	action := fmt.Sprintf("describe the index %q", name)
	answer, err := session.call(ctx, http.MethodGet, session.api.controlRoot+"/indexes/"+url.PathEscape(name), nil)
	if err != nil {
		return pineconeIndex{}, err
	}
	if answer.status == http.StatusNotFound {
		return pineconeIndex{}, fmt.Errorf("the Pinecone index %q does not exist in the API key's project; create it, with the embeddings model's dimension, or correct the name", name)
	}
	if answer.status != http.StatusOK {
		return pineconeIndex{}, session.refusal(action, answer)
	}
	var decoded struct {
		Host       string `json:"host"`
		Dimension  int    `json:"dimension"`
		Metric     string `json:"metric"`
		VectorType string `json:"vector_type"`
		Status     *struct {
			Ready bool   `json:"ready"`
			State string `json:"state"`
		} `json:"status"`
	}
	if err := json.Unmarshal(answer.body, &decoded); err != nil {
		return pineconeIndex{}, fmt.Errorf("Pinecone's description of the index %q is not JSON", name)
	}
	if decoded.Status != nil && !decoded.Status.Ready {
		return pineconeIndex{}, fmt.Errorf("the Pinecone index %q is not ready (state %s); run again once it is", name, decoded.Status.State)
	}
	if strings.EqualFold(decoded.VectorType, "sparse") {
		return pineconeIndex{}, fmt.Errorf("the Pinecone index %q holds sparse vectors; this node writes and searches dense embeddings, so use a dense index", name)
	}
	host, err := checkPineconeHost(decoded.Host)
	if err != nil {
		return pineconeIndex{}, fmt.Errorf("the Pinecone index %q: %w", name, err)
	}
	return pineconeIndex{name: name, host: host, metric: strings.ToLower(strings.TrimSpace(decoded.Metric)), dimension: decoded.Dimension}, nil
}

// checkPineconeHost accepts an index host only as Pinecone hands them out: a
// bare host name, or an https URL with nothing after the host, under
// pinecone.io, with no port and no credentials. The host comes back from an
// API answer; anything else is refused before the API key is sent to it.
func checkPineconeHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("Pinecone named no host for the index")
	}
	host := raw
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(parsed.Scheme, "https") {
			return "", fmt.Errorf("the index host %q is refused: only an https host under pinecone.io is called", raw)
		}
		if parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return "", fmt.Errorf("the index host %q is refused: it is more than a host name", raw)
		}
		host = parsed.Host
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, character := range host {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' && character != '.' {
			return "", fmt.Errorf("the index host %q is refused: only an https host under pinecone.io is called", raw)
		}
	}
	if !strings.HasSuffix(host, pineconeHostSuffix) || strings.Contains(host, "..") || strings.HasPrefix(host, ".") {
		return "", fmt.Errorf("the index host %q is refused: only an https host under pinecone.io is called", raw)
	}
	return host, nil
}

// pineconeVector is one record to upsert.
type pineconeVector struct {
	ID       string         `json:"id"`
	Values   []float64      `json:"values"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// upsert writes vectors in batches bounded by count and by encoded size,
// returning how many Pinecone reports it wrote.
func (session pineconeSession) upsert(ctx context.Context, index pineconeIndex, namespace string, vectors []pineconeVector) (int, error) {
	target := session.api.indexBase(index.host) + "/vectors/upsert"
	written := 0
	send := func(batch []pineconeVector) error {
		body := map[string]any{"vectors": batch}
		if namespace != "" {
			body["namespace"] = namespace
		}
		answer, err := session.call(ctx, http.MethodPost, target, body)
		if err != nil {
			return err
		}
		if answer.status != http.StatusOK {
			return session.refusal(fmt.Sprintf("upsert %d vectors into the index %q", len(batch), index.name), answer)
		}
		var decoded struct {
			UpsertedCount *int `json:"upsertedCount"`
		}
		if err := json.Unmarshal(answer.body, &decoded); err != nil || decoded.UpsertedCount == nil {
			return fmt.Errorf("Pinecone's answer to an upsert into the index %q carries no upsertedCount", index.name)
		}
		if *decoded.UpsertedCount != len(batch) {
			return fmt.Errorf("Pinecone upserted %d of the %d vectors sent to the index %q", *decoded.UpsertedCount, len(batch), index.name)
		}
		written += *decoded.UpsertedCount
		return nil
	}
	var batch []pineconeVector
	size := 0
	for _, vector := range vectors {
		encoded, err := json.Marshal(vector)
		if err != nil {
			return written, fmt.Errorf("the vector %q does not encode as JSON: %w", vector.ID, err)
		}
		if len(encoded) > pineconeUpsertBytes {
			return written, fmt.Errorf("the vector %q is %d bytes with its metadata, more than one Pinecone request carries; shorten the document's text", vector.ID, len(encoded))
		}
		if len(batch) > 0 && (len(batch) == pineconeUpsertBatch || size+len(encoded) > pineconeUpsertBytes) {
			if err := send(batch); err != nil {
				return written, err
			}
			batch, size = nil, 0
		}
		batch = append(batch, vector)
		size += len(encoded) + 1
	}
	if len(batch) > 0 {
		if err := send(batch); err != nil {
			return written, err
		}
	}
	return written, nil
}

// clear deletes every record in one namespace. A namespace that does not
// exist yet has nothing to clear, which Pinecone answers with 404.
func (session pineconeSession) clear(ctx context.Context, index pineconeIndex, namespace string) error {
	if namespace == "" {
		return fmt.Errorf("clearNamespace needs a namespace; the default namespace is never cleared")
	}
	answer, err := session.call(ctx, http.MethodPost, session.api.indexBase(index.host)+"/vectors/delete",
		map[string]any{"deleteAll": true, "namespace": namespace})
	if err != nil {
		return err
	}
	if answer.status == http.StatusOK || answer.status == http.StatusNotFound {
		return nil
	}
	return session.refusal(fmt.Sprintf("clear the namespace %q of the index %q", namespace, index.name), answer)
}

// pineconeMatch is one query result.
type pineconeMatch struct {
	ID       string         `json:"id"`
	Score    float64        `json:"score"`
	Metadata map[string]any `json:"metadata"`
}

// query runs one similarity search.
func (session pineconeSession) query(ctx context.Context, index pineconeIndex, namespace string, vector []float64, topK int, filter map[string]any) ([]pineconeMatch, error) {
	if index.dimension > 0 && len(vector) != index.dimension {
		return nil, pineconeDimensionError(index, len(vector))
	}
	if topK <= 0 {
		topK = DefaultVectorTopK
	}
	if topK > MaxVectorTopK {
		topK = MaxVectorTopK
	}
	body := map[string]any{"vector": vector, "topK": topK, "includeMetadata": true, "includeValues": false}
	if namespace != "" {
		body["namespace"] = namespace
	}
	if len(filter) > 0 {
		body["filter"] = filter
	}
	answer, err := session.call(ctx, http.MethodPost, session.api.indexBase(index.host)+"/query", body)
	if err != nil {
		return nil, err
	}
	if answer.status != http.StatusOK {
		return nil, session.refusal(fmt.Sprintf("query the index %q", index.name), answer)
	}
	var decoded struct {
		Matches []pineconeMatch `json:"matches"`
	}
	if err := json.Unmarshal(answer.body, &decoded); err != nil {
		return nil, fmt.Errorf("Pinecone's answer to a query of the index %q is not JSON", index.name)
	}
	if len(decoded.Matches) > topK {
		decoded.Matches = decoded.Matches[:topK]
	}
	return decoded.Matches, nil
}

func pineconeDimensionError(index pineconeIndex, got int) error {
	return fmt.Errorf("the Pinecone index %q holds %d-dimensional vectors and the embeddings model produced %d; use the model the index was built for, or an index of that dimension",
		index.name, index.dimension, got)
}

// pineconeMetadata is a document's metadata as Pinecone stores it: its text
// under the text key, nested objects flattened to dotted keys, and only the
// values Pinecone accepts (text, numbers, booleans, lists of text). A null is
// left out, and a list of anything else is kept as a list of its values'
// text, since Pinecone would refuse the record otherwise.
func pineconeMetadata(content string, metadata map[string]any) map[string]any {
	flat := map[string]any{}
	var walk func(prefix string, value any)
	walk = func(prefix string, value any) {
		switch typed := value.(type) {
		case nil:
		case string, bool, float64, float32, int, int64, json.Number:
			flat[prefix] = typed
		case map[string]any:
			for key, nested := range typed {
				if prefix == "" {
					walk(key, nested)
				} else {
					walk(prefix+"."+key, nested)
				}
			}
		case []string:
			flat[prefix] = typed
		case []any:
			texts := make([]string, 0, len(typed))
			for _, element := range typed {
				if element == nil {
					continue
				}
				if text, isText := element.(string); isText {
					texts = append(texts, text)
					continue
				}
				if at, isDate := expression.DateOf(element); isDate {
					texts = append(texts, expression.DateText(at))
					continue
				}
				encoded, err := json.Marshal(element)
				if err == nil {
					texts = append(texts, string(encoded))
				}
			}
			flat[prefix] = texts
		default:
			if at, isDate := expression.DateOf(typed); isDate {
				flat[prefix] = expression.DateText(at)
			} else if encoded, err := json.Marshal(typed); err == nil {
				flat[prefix] = string(encoded)
			}
		}
	}
	for key, value := range metadata {
		walk(key, value)
	}
	flat[pineconeTextKey] = content
	return flat
}

// pineconeDocument splits a match's metadata back into the text and the rest.
func pineconeDocument(metadata map[string]any) (string, map[string]any) {
	rest := make(map[string]any, len(metadata))
	content := ""
	for key, value := range metadata {
		if key == pineconeTextKey {
			content = textValue(value, "")
			continue
		}
		rest[key] = value
	}
	return content, rest
}

// pineconeDistance turns a Pinecone score into the store-neutral distance a
// retrieval tool reports, lower closer, by the index's metric: cosine
// similarity becomes cosine distance, a dot product is negated as pgvector's
// <#> does, and a Euclidean score already is a distance.
func pineconeDistance(metric string, score float64) float64 {
	switch metric {
	case "dotproduct":
		return -score
	case "euclidean":
		return score
	default:
		return 1 - score
	}
}

// VectorStorePineconeExecutor runs the Pinecone store's four modes.
type VectorStorePineconeExecutor struct {
	embedder *EmbeddingsExecutor
	api      *pineconeAPI
}

// NewVectorStorePineconeExecutor binds the store to the deployment's outbound
// policy and the embeddings executor its modes embed with.
func NewVectorStorePineconeExecutor(embedder *EmbeddingsExecutor, policy safehttp.Policy) *VectorStorePineconeExecutor {
	return &VectorStorePineconeExecutor{embedder: embedder, api: newPineconeAPI(policy)}
}

// Execute implements engine.Executor.
func (executor *VectorStorePineconeExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mode := vectorStoreModeOf(ir.Parameters)
	switch mode {
	case VectorModeGetMany:
		return executor.search(ctx, ir, input, request)
	case VectorModeRetrieve, VectorModeRetrieveAsTool:
		// This node also reads a {{ }} that an import left as text.
		ir.Parameters, _ = templateStringsAsExpressions(ir.Parameters).(map[string]any)
		if holdsExpression(ir.Parameters) || portsReadItem(input) {
			kind, _ := storeDescriptorKind(ir.Parameters)
			return writtenSubNode(ctx, ir, kind, input)
		}
		return executor.describe(ctx, ir, input, request)
	case VectorModeInsert:
	default:
		return nil, fmt.Errorf("node %q: the Pinecone store has no %q mode; it inserts, gets many, retrieves and retrieves as a tool", ir.Name, mode)
	}
	ir.Parameters, _ = templateStringsAsExpressions(ir.Parameters).(map[string]any)
	items, given, known := storeItems(input, request)
	if !known {
		if err := readsUnknownItem(ir, input); err != nil {
			return nil, err
		}
	}
	scopeOf := func(index int) expression.Context { return expressionContext(items[index], given, request, index) }
	read := func(index int) (workflow.IRNode, error) {
		resolved, err := resolveGoogleIR(ir, items[index], given, request, index)
		if err != nil {
			return ir, err
		}
		return resolved, namesItsStore(ir, resolved, scopeOf(index))
	}
	resolved, err := read(0)
	if err != nil {
		return nil, err
	}
	if err := oneStore(ir, resolved, len(items), read); err != nil {
		return nil, err
	}
	config := pineconeConfigFrom(resolved.Parameters, false)
	if config.err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, config.err)
	}
	input, err = oneEmbedding(ir, input, len(items), func(index int, input workflow.NodeInput) (workflow.NodeInput, error) {
		return subNodeReader{request: request}.readPorts(ctx, input, scopeOf(index))
	})
	if err != nil {
		return nil, err
	}
	return executor.insert(ctx, resolved, config, input, request)
}

// describe hands the store on, in the modes in which it is a sub-node. Every
// parameter is a value.
func (executor *VectorStorePineconeExecutor) describe(_ context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	config := pineconeConfigFrom(ir.Parameters, false)
	if config.err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, config.err)
	}
	fields := executor.sourceFields(ir, config, input)
	switch mode := vectorStoreModeOf(ir.Parameters); mode {
	case VectorModeRetrieve:
		return retrieveDescriptor(ir, input, fields)
	case VectorModeRetrieveAsTool:
		if fields["embeddings"] == nil {
			return nil, fmt.Errorf("node %q: connect an Embeddings sub-node to the embedding port; the store cannot be queried without one", ir.Name)
		}
		if err := withStoreReranker(ir, input, fields); err != nil {
			return nil, err
		}
		name := config.toolName
		if name == "" {
			name = workflow.NormalizeToolName(ir.Name)
		}
		description := config.toolDescription
		if description == "" {
			description = fmt.Sprintf("Retrieve relevant documents from the Pinecone index %q.", config.index)
		}
		fields["kind"] = toolKindVectorStore
		fields["name"] = name
		fields["description"] = description
		fields["topK"] = config.topK
		return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{descriptorKey: fields}}}}, nil
	default:
		return nil, fmt.Errorf("node %q: in %q mode the Pinecone store is no sub-node", ir.Name, mode)
	}
}

// sourceFields describes the index for a retrieve or retrieve-as-tool
// descriptor: its name, namespace, filter and the credential's id, never the
// key.
func (executor *VectorStorePineconeExecutor) sourceFields(ir workflow.IRNode, config pineconeConfig, input workflow.NodeInput) map[string]any {
	fields := map[string]any{
		"nodeName":          ir.Name,
		"backend":           pineconeBackend,
		"pineconeIndex":     config.index,
		"pineconeNamespace": config.namespace,
		"credentialId":      strings.TrimSpace(ir.Credentials[PineconeCredentialType]),
	}
	if config.filter != nil {
		fields["metadataFilter"] = config.filter
	}
	if embeddings := embeddingsDescriptorOf(input["embedding"]); embeddings != nil {
		fields["embeddings"] = embeddings
	}
	return fields
}

// session resolves the node's attached credential for this run.
func (executor *VectorStorePineconeExecutor) session(ctx context.Context, ir workflow.IRNode, request engine.Request) (pineconeSession, error) {
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, PineconeCredentialType)
	if err != nil {
		return pineconeSession{}, err
	}
	if !found {
		return pineconeSession{}, fmt.Errorf("no %s credential is attached to it", PineconeCredentialType)
	}
	if err := credential.CheckType(PineconeCredentialType); err != nil {
		return pineconeSession{}, err
	}
	return pineconeSession{api: executor.api, credential: credential, scrub: request.Scrub}, nil
}

// insert embeds the documents on the document port in batches and upserts
// them, after clearing the namespace when the node says to.
func (executor *VectorStorePineconeExecutor) insert(ctx context.Context, ir workflow.IRNode, config pineconeConfig, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	drafts := documentsFromItems(input["document"])
	if len(drafts) == 0 {
		drafts = documentsFromItems(input["main"])
	}
	if len(drafts) == 0 {
		return nil, fmt.Errorf("node %q: at least one document is required", ir.Name)
	}
	session, err := executor.session(ctx, ir, request)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	index, err := session.describe(ctx, config.index)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if descriptor := embeddingsDescriptorOf(input["embedding"]); descriptor != nil {
		for start := 0; start < len(drafts); start += config.embeddingBatch {
			end := min(start+config.embeddingBatch, len(drafts))
			texts := make([]string, 0, end-start)
			for _, draft := range drafts[start:end] {
				texts = append(texts, draft.Content)
			}
			vectors, err := executor.embedder.EmbedFromDescriptor(ctx, ir.Name, descriptor, request, texts)
			if err != nil {
				return nil, err
			}
			for offset, vector := range vectors {
				drafts[start+offset].Embedding = vector
			}
		}
	}
	records := make([]pineconeVector, 0, len(drafts))
	output := make([]workflow.Item, 0, len(drafts))
	seen := map[string]struct{}{}
	for position, draft := range drafts {
		if len(draft.Embedding) == 0 {
			return nil, fmt.Errorf("node %q: document %d carries no embedding vector; connect an Embeddings sub-node", ir.Name, position+1)
		}
		if index.dimension > 0 && len(draft.Embedding) != index.dimension {
			return nil, fmt.Errorf("node %q: %w", ir.Name, pineconeDimensionError(index, len(draft.Embedding)))
		}
		// The document's own id, from the item or the metadata a loader keeps
		// it in, so a re-run upserts over the records it wrote rather than
		// adding copies under new ids.
		id := draft.DocumentID
		if id == "" {
			if id, err = workflow.NewID("vecdoc"); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		metadata := pineconeMetadata(draft.Content, draft.Metadata)
		// Checked here, before the namespace is cleared, so a document Pinecone
		// would refuse fails the run with the namespace as it was.
		if encoded, err := json.Marshal(metadata); err != nil {
			return nil, fmt.Errorf("node %q: document %d's metadata does not encode as JSON: %w", ir.Name, position+1, err)
		} else if len(encoded) > pineconeMetadataBytes {
			return nil, fmt.Errorf("node %q: document %d's metadata, its text included, is %d bytes, over Pinecone's %d bytes a record; split the document into smaller chunks",
				ir.Name, position+1, len(encoded), pineconeMetadataBytes)
		}
		records = append(records, pineconeVector{ID: id, Values: draft.Embedding, Metadata: metadata})
		output = appendUniqueInsertOutput(output, seen, vectorInsertOutput(draft, id, "index", index.name))
	}
	// Cleared only once every document has its vector, so a failed embedding
	// never leaves the namespace empty.
	if config.clearNamespace {
		if err := session.clear(ctx, index, config.namespace); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	if _, err := session.upsert(ctx, index, config.namespace, records); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return workflow.NodeOutput{output}, nil
}

// search runs Get Many: one query per input item, each with that item's
// parameters resolved, and one output item per match in the document shape
// n8n's load mode returns.
func (executor *VectorStorePineconeExecutor) search(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if embeddingsDescriptorOf(input["embedding"]) == nil {
		return nil, fmt.Errorf("node %q: connect an Embeddings sub-node to the embedding port; the query cannot be embedded without one", ir.Name)
	}
	if _, err := storeReranker(ir, input); err != nil {
		return nil, err
	}
	ir.Parameters, _ = templateStringsAsExpressions(ir.Parameters).(map[string]any)
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	var session *pineconeSession
	described := map[string]pineconeIndex{}
	output, ends := []workflow.Item{}, make([]int, 0, len(items))
	for position, item := range items {
		resolved, err := resolveGoogleIR(ir, item, input, request, position)
		if err != nil {
			return nil, err
		}
		if err := namesItsStore(ir, resolved, expressionContext(item, input, request, position)); err != nil {
			return nil, err
		}
		config := pineconeConfigFrom(resolved.Parameters, false)
		if config.err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, config.err)
		}
		queryText := config.query
		if queryText == "" {
			queryText = documentText(item.JSON, "text")
		}
		if queryText == "" {
			return nil, fmt.Errorf("node %q: item %d has no query: set the Query parameter or send a text field", ir.Name, request.ItemOffset+position+1)
		}
		if session == nil {
			opened, err := executor.session(ctx, ir, request)
			if err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			session = &opened
		}
		index, known := described[config.index]
		if !known {
			if index, err = session.describe(ctx, config.index); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			described[config.index] = index
		}
		connected, err := subNodeReader{request: request}.readPorts(ctx, input, expressionContext(item, input, request, position))
		if err != nil {
			return nil, err
		}
		reranker, err := storeReranker(ir, connected)
		if err != nil {
			return nil, err
		}
		vector, err := executor.embedder.EmbedQueryFromDescriptor(ctx, ir.Name, embeddingsDescriptorOf(connected["embedding"]), request, queryText)
		if err != nil {
			return nil, err
		}
		matches, err := session.query(ctx, index, config.namespace, vector, config.topK, config.filter)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		found := make([]workflow.Item, 0, len(matches))
		for _, match := range matches {
			content, metadata := pineconeDocument(match.Metadata)
			document := map[string]any{"pageContent": content}
			if config.includeMetadata {
				document["metadata"] = metadata
			}
			found = append(found, workflow.Item{JSON: map[string]any{"document": document, "score": match.Score, "id": match.ID}})
		}
		// Each item's query reranks its own matches.
		if found, err = executor.embedder.rerankItems(ctx, ir.Name, reranker, request, queryText, found); err != nil {
			return nil, err
		}
		output = append(output, found...)
		ends = append(ends, len(output))
	}
	workflow.PairMade(ir.ID, items, output, ends)
	return workflow.NodeOutput{output}, nil
}

// pineconeToolTarget is what an agent's retrieval tool needs to search a
// Pinecone store: the API and the index named in the store's descriptor.
type pineconeToolTarget struct {
	api       *pineconeAPI
	index     string
	namespace string
}

// pineconeToolTargetOf reads a descriptor's Pinecone fields, or nil for any
// other backend.
func (executor *AgentExecutor) pineconeToolTargetOf(descriptor map[string]any) *pineconeToolTarget {
	if textValue(descriptor["backend"], "") != pineconeBackend {
		return nil
	}
	api := executor.pinecone
	if api == nil {
		api = newPineconeAPI(executor.policy)
	}
	return &pineconeToolTarget{
		api:       api,
		index:     strings.TrimSpace(textValue(descriptor["pineconeIndex"], "")),
		namespace: strings.TrimSpace(textValue(descriptor["pineconeNamespace"], "")),
	}
}

// searchPineconeTool is the retrieval tool's search over a Pinecone store:
// the credential re-resolved by id for this call, the index described, the
// query run with the store's namespace and filter.
func searchPineconeTool(ctx context.Context, tool *vectorStoreTool, query []float64) ([]VectorMatch, error) {
	target := tool.pinecone
	if target == nil {
		return nil, fmt.Errorf("the Pinecone store is not configured")
	}
	if tool.request.Credentials == nil {
		return nil, fmt.Errorf("credentials are not available in this runtime")
	}
	if tool.credentialID == "" {
		return nil, fmt.Errorf("the Pinecone store %q has no %s credential attached", tool.nodeName, PineconeCredentialType)
	}
	credential, err := tool.request.Credentials.ResolveCredential(ctx, tool.credentialID)
	if err != nil {
		return nil, err
	}
	if err := credential.CheckType(PineconeCredentialType); err != nil {
		return nil, err
	}
	session := pineconeSession{api: target.api, credential: credential, scrub: tool.request.Scrub}
	index, err := session.describe(ctx, target.index)
	if err != nil {
		return nil, err
	}
	found, err := session.query(ctx, index, target.namespace, query, tool.topK, tool.filter)
	if err != nil {
		return nil, err
	}
	matches := make([]VectorMatch, 0, len(found))
	for _, match := range found {
		content, metadata := pineconeDocument(match.Metadata)
		matches = append(matches, VectorMatch{ID: match.ID, Content: content, Metadata: metadata, Distance: pineconeDistance(index.metric, match.Score)})
	}
	sort.SliceStable(matches, func(a, b int) bool { return matches[a].Distance < matches[b].Distance })
	return matches, nil
}
