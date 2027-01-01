package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The SerpAPI tool: an AI Agent searches Google through serpapi.com and gets
// back the one answer LangChain's SerpAPI tool would pick out of the result
// page. It needs a serpApi credential, whose key rides in the query string as
// SerpAPI asks, and every request passes the deployment's outbound policy and
// the credential's own domain scope.
const (
	SerpAPIToolExecutorID = "core.serpApiTool"
	SerpAPIToolNodeType   = "kilasflow.serpApiTool"

	// SerpAPICredentialType is the credential the tool reads its key from;
	// the id and the apiKey field are n8n's, so an imported node asks for
	// the same credential it had there.
	SerpAPICredentialType = "serpApi"

	toolKindSerpAPI = "serpApi"
)

// DefaultSerpAPIToolDescription is the wording LangChain's SerpAPI tool gives
// the model, which n8n's node uses, so an imported tool prompts the same way.
const DefaultSerpAPIToolDescription = "a search engine. useful for when you need to answer questions about current events. input should be a search query."

// DefaultSerpAPIEndpoint is SerpAPI's search endpoint.
const DefaultSerpAPIEndpoint = "https://serpapi.com/search"

// serpAPIMaxContent bounds what goes back to the model. SerpAPI's lists can
// be long, and a tool turn is paid for in tokens.
const serpAPIMaxContent = 4000

// serpAPIOptionKeys are the request parameters the node passes through, by
// SerpAPI's own names: n8n's node stores its options under these keys.
var serpAPIOptionKeys = []string{"gl", "hl", "google_domain", "device", "no_cache"}

func serpAPIToolNode() node.Definition {
	description := toolDescriptionProperty()
	description.Default = DefaultSerpAPIToolDescription
	return node.Definition{
		Type:        SerpAPIToolNodeType,
		Version:     workflow.V(1),
		DisplayName: "SerpAPI Tool",
		Description: "Lets an AI Agent search Google through SerpAPI and read the best answer on the result page.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:search"},
		IconColor:   "#a855f7",
		Inputs:      nil,
		Outputs:     []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		Credentials: []node.CredentialRequirement{{Type: SerpAPICredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			toolNameProperty(),
			description,
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Description: "An option you do not add is not sent, so SerpAPI applies its own default.",
				Fields: []node.PropertyDefinition{
					{Key: "gl", Label: "Country", Kind: node.PropertyString, Default: "us", Description: "Two-letter country code for the search, such as us or id."},
					{Key: "hl", Label: "Language", Kind: node.PropertyString, Default: "en", Description: "Two-letter language code for the results, such as en or id."},
					{Key: "google_domain", Label: "Google domain", Kind: node.PropertyString, Default: "google.com", Description: "The Google domain to search, such as google.com or google.co.id."},
					{
						Key: "device", Label: "Device", Kind: node.PropertyOptions, Default: "desktop",
						Description: "The device SerpAPI searches as.",
						Options: []node.PropertyOption{
							{Label: "Desktop", Value: "desktop"},
							{Label: "Mobile", Value: "mobile"},
							{Label: "Tablet", Value: "tablet"},
						},
					},
					{Key: "no_cache", Label: "No cache", Kind: node.PropertyBoolean, Default: false, Description: "Ask SerpAPI for a fresh search instead of a cached one. Every fresh search is billed."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     SerpAPIToolExecutorID,
		Validate:       validateSerpAPIToolConfiguration,
		Codex:          toolCodex(),
	}
}

func validateSerpAPIToolConfiguration(n workflow.Node) error {
	if err := validateToolNameAndDescription(n); err != nil {
		return err
	}
	options, _ := n.Parameters["options"].(map[string]any)
	if device, ok := options["device"].(string); ok && device != "" && !strings.HasPrefix(device, "=") {
		switch device {
		case "desktop", "mobile", "tablet":
		default:
			return fmt.Errorf("options.device must be desktop, mobile or tablet")
		}
	}
	return nil
}

// executeSerpAPITool emits a SerpAPI tool descriptor: the options and the
// credential reference, never the key, which the agent resolves at call time.
func executeSerpAPITool(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	options := map[string]any{}
	if raw, ok := ir.Parameters["options"].(map[string]any); ok {
		for _, key := range serpAPIOptionKeys {
			if value, present := raw[key]; present && value != nil {
				options[key] = value
			}
		}
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind":         toolKindSerpAPI,
		"name":         toolNameFor(ir),
		"description":  textValue(ir.Parameters["toolDescription"], ""),
		"nodeName":     ir.Name,
		"options":      options,
		"credentialId": ir.Credentials[SerpAPICredentialType],
	}}}}}, nil
}

// WithSerpAPIEndpoint points the SerpAPI tool at another search endpoint. A
// test server, or a proxy in front of SerpAPI.
func WithSerpAPIEndpoint(endpoint string) AgentOption {
	return func(executor *AgentExecutor) {
		executor.serpAPIEndpoint = endpoint
	}
}

// serpAPIToolFrom wraps a SerpAPI tool descriptor as a callable tool.
func (executor *AgentExecutor) serpAPIToolFrom(ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, error) {
	name := textValue(descriptor["name"], "")
	if name == "" {
		return nil, fmt.Errorf("node %q: a connected tool has no name", ir.Name)
	}
	nodeName := textValue(descriptor["nodeName"], name)
	credentialID := strings.TrimSpace(textValue(descriptor["credentialId"], ""))
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: tool %q has no SerpAPI credential attached", ir.Name, nodeName)
	}
	description := textValue(descriptor["description"], "")
	if strings.TrimSpace(description) == "" {
		description = DefaultSerpAPIToolDescription
	}
	endpoint := executor.serpAPIEndpoint
	if endpoint == "" {
		endpoint = DefaultSerpAPIEndpoint
	}
	options := url.Values{}
	if raw, ok := descriptor["options"].(map[string]any); ok {
		for _, key := range serpAPIOptionKeys {
			switch value := raw[key].(type) {
			case string:
				if strings.TrimSpace(value) != "" {
					options.Set(key, strings.TrimSpace(value))
				}
			case bool:
				if value {
					options.Set(key, "true")
				}
			}
		}
	}
	return &serpAPITool{
		name:         name,
		description:  description,
		endpoint:     endpoint,
		options:      options,
		credentialID: credentialID,
		agentNode:    ir.Name,
		request:      request,
		policy:       executor.httpTool.policy,
		client:       executor.httpTool.client,
	}, nil
}

type serpAPITool struct {
	name         string
	description  string
	endpoint     string
	options      url.Values
	credentialID string
	agentNode    string
	request      engine.Request
	policy       safehttp.Policy
	client       *http.Client
}

func (tool *serpAPITool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        tool.name,
		Description: tool.description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "The search query.",
				},
			},
			"required": []string{"query"},
		},
	}
}

func (tool *serpAPITool) fail(format string, args ...any) error {
	return fmt.Errorf("node %q: tool %q: %s", tool.agentNode, tool.name, fmt.Sprintf(format, args...))
}

// Invoke runs one Google search through SerpAPI and returns the answer
// LangChain's tool would: the answer box first, then the first of the
// specialised result blocks, then snippets from the knowledge graph and the
// top organic result.
func (tool *serpAPITool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	query := strings.TrimSpace(wikipediaQueryFrom(arguments))
	if query == "" {
		return "", tool.fail("the query is empty")
	}
	if tool.request.Credentials == nil {
		return "", tool.fail("credentials are not available in this runtime")
	}
	secret, err := tool.request.Credentials.ResolveCredential(ctx, tool.credentialID)
	if err != nil {
		return "", tool.fail("%v", err)
	}
	if secret.Type != "" && secret.Type != SerpAPICredentialType {
		return "", tool.fail("credential %q is a %s credential, not a SerpAPI one", secret.Name, secret.Type)
	}
	apiKey := strings.TrimSpace(secret.Fields["apiKey"])
	if apiKey == "" {
		return "", tool.fail("credential %q has no API key", secret.Name)
	}
	target, err := url.Parse(tool.endpoint)
	if err != nil || target.Host == "" {
		return "", tool.fail("the SerpAPI address is not valid")
	}
	if err := tool.policy.CheckURL(target); err != nil {
		return "", tool.fail("%v", err)
	}
	if !secret.AllowsHost(target.Host) {
		return "", tool.fail("credential %q is not allowed for host %q", secret.Name, target.Hostname())
	}
	ctx = safehttp.WithCredentialScope(ctx, secret.RedirectScope())
	values := url.Values{}
	for key, list := range tool.options {
		values[key] = list
	}
	values.Set("engine", "google")
	values.Set("q", query)
	values.Set("api_key", apiKey)
	target.RawQuery = values.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", tool.fail("the SerpAPI request could not be built")
	}
	request.Header.Set("Accept", "application/json")
	response, err := awaiting.Do(tool.client, request)
	if err != nil {
		// The key is in the URL, so the transport error is redacted and
		// the key scrubbed from whatever is left.
		return "", tool.fail("%s", strings.ReplaceAll(safehttp.RedactError(err).Error(), apiKey, "[redacted]"))
	}
	defer response.Body.Close()
	body, truncated, err := tool.policy.ReadResponse(response)
	if err != nil {
		return "", tool.fail("read the SerpAPI answer: %v", err)
	}
	if truncated {
		return "", tool.fail("the SerpAPI answer exceeds the configured size limit")
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		if response.StatusCode >= 400 {
			return "", tool.fail("SerpAPI answered %d", response.StatusCode)
		}
		return "", tool.fail("SerpAPI's answer was not the JSON expected")
	}
	if message, ok := result["error"].(string); ok && message != "" {
		return "", tool.fail("SerpAPI: %s", strings.ReplaceAll(message, apiKey, "[redacted]"))
	}
	if response.StatusCode >= 400 {
		return "", tool.fail("SerpAPI answered %d", response.StatusCode)
	}
	return truncateUTF8(SerpAPIAnswer(result), serpAPIMaxContent), nil
}

// SerpAPIAnswer reduces a SerpAPI Google result to the text LangChain's
// SerpAPI tool hands the model, in the same order of preference.
func SerpAPIAnswer(result map[string]any) string {
	answerBox, _ := result["answer_box"].(map[string]any)
	if list, ok := result["answer_box_list"].([]any); ok && len(list) > 0 {
		if first, ok := list[0].(map[string]any); ok {
			answerBox = first
		}
	}
	if answerBox != nil {
		for _, key := range []string{"result", "answer", "snippet"} {
			if text := serpScalar(answerBox[key]); text != "" {
				return text
			}
		}
		if words, ok := answerBox["snippet_highlighted_words"].([]any); ok && len(words) > 0 {
			return joinScalars(words, ",")
		}
		return marshalCompact(scalarFields(answerBox, nil))
	}
	for _, path := range [][]string{
		{"events_results"}, {"sports_results"}, {"top_stories"}, {"news_results"},
		{"jobs_results", "jobs"}, {"questions_and_answers"},
		{"popular_destinations", "destinations"}, {"top_sights", "sights"},
	} {
		if value, ok := dig(result, path); ok && value != nil {
			return marshalCompact(value)
		}
	}
	if images, ok := result["images_results"].([]any); ok && len(images) > 0 {
		if first, ok := images[0].(map[string]any); ok && serpScalar(first["thumbnail"]) != "" {
			thumbnails := []string{}
			for _, image := range images {
				if entry, ok := image.(map[string]any); ok {
					if thumbnail := serpScalar(entry["thumbnail"]); thumbnail != "" {
						thumbnails = append(thumbnails, thumbnail)
					}
				}
				if len(thumbnails) == 10 {
					break
				}
			}
			return strings.Join(thumbnails, ",")
		}
	}
	snippets := []any{}
	if graph, ok := result["knowledge_graph"].(map[string]any); ok {
		if description := serpScalar(graph["description"]); description != "" {
			snippets = append(snippets, description)
		}
		title := serpScalar(graph["title"])
		fields := scalarFields(graph, map[string]bool{"title": true, "description": true})
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			snippets = append(snippets, fmt.Sprintf("%s %s: %v", title, key, fields[key]))
		}
	}
	if organic, ok := result["organic_results"].([]any); ok && len(organic) > 0 {
		if first, ok := organic[0].(map[string]any); ok {
			switch {
			case serpScalar(first["snippet"]) != "":
				snippets = append(snippets, first["snippet"])
			case first["snippet_highlighted_words"] != nil:
				snippets = append(snippets, first["snippet_highlighted_words"])
			case first["rich_snippet"] != nil:
				snippets = append(snippets, first["rich_snippet"])
			case first["rich_snippet_table"] != nil:
				snippets = append(snippets, first["rich_snippet_table"])
			case serpScalar(first["link"]) != "":
				snippets = append(snippets, first["link"])
			}
		}
	}
	if guide, ok := result["buying_guide"]; ok && guide != nil {
		snippets = append(snippets, guide)
	}
	if places, ok := dig(result, []string{"local_results", "places"}); ok && places != nil {
		snippets = append(snippets, places)
	}
	if len(snippets) > 0 {
		return marshalCompact(snippets)
	}
	return "No good search result found"
}

// serpScalar is a string or number as text; anything else is "".
func serpScalar(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64, int, bool:
		return fmt.Sprint(typed)
	}
	return ""
}

func joinScalars(values []any, separator string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, serpScalar(value))
	}
	return strings.Join(parts, separator)
}

// scalarFields keeps the fields LangChain keeps from an answer box or a
// knowledge graph: no lists, no objects, and no bare links.
func scalarFields(object map[string]any, skip map[string]bool) map[string]any {
	kept := map[string]any{}
	for key, value := range object {
		if skip[key] {
			continue
		}
		switch typed := value.(type) {
		case []any, map[string]any, nil:
			continue
		case string:
			if strings.HasPrefix(typed, "http") {
				continue
			}
		}
		kept[key] = value
	}
	return kept
}

func dig(object map[string]any, path []string) (any, bool) {
	var current any = object
	for _, key := range path {
		asMap, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = asMap[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func marshalCompact(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}
