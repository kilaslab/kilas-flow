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

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Wikipedia tool: an AI Agent searches Wikipedia and reads the lead
// section of the best matches. It needs no credential and writes nothing.
// Every request goes through the deployment's outbound policy, the same gate
// an HTTP Request node passes, so an install that blocks the public internet
// blocks this tool too.
const (
	WikipediaToolExecutorID = "core.wikipediaTool"
	WikipediaToolNodeType   = "kilasflow.wikipediaTool"

	toolKindWikipedia = "wikipedia"
)

// DefaultWikipediaToolDescription is the wording n8n's Wikipedia tool gives
// the model (LangChain's), so an imported tool prompts the same way.
const DefaultWikipediaToolDescription = "A tool for interacting with and fetching data from the Wikipedia API. The input should always be a string query."

// DefaultWikipediaEndpoint is the MediaWiki API the tool calls, with the
// language code in place of %s.
const DefaultWikipediaEndpoint = "https://%s.wikipedia.org/w/api.php"

const (
	// wikipediaTopResults and wikipediaMaxContent are LangChain's defaults,
	// which n8n's tool uses: three pages, 4000 characters in all.
	wikipediaTopResults = 3
	wikipediaMaxContent = 4000
	// wikipediaUserAgent identifies the client, as Wikimedia's API policy
	// asks of every caller.
	wikipediaUserAgent = "KilasFlow/1 (https://github.com/kilaslab/kilas-flow) wikipedia-tool"
)

// wikipediaLanguage is a Wikipedia language code: "en", "id", "zh-yue",
// "be-tarask". Anything else would end up in a host name.
var wikipediaLanguage = regexp.MustCompile(`^[a-z]{2,3}(-[a-z]{2,8})*$`)

func wikipediaToolNode() node.Definition {
	description := toolDescriptionProperty()
	description.Default = DefaultWikipediaToolDescription
	return node.Definition{
		Type:        WikipediaToolNodeType,
		Version:     workflow.V(1),
		DisplayName: "Wikipedia Tool",
		Description: "Lets an AI Agent search Wikipedia and read the summaries of the best matches.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:book-open"},
		IconColor:   "#a855f7",
		Inputs:      nil,
		Outputs:     []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		Parameters: []node.PropertyDefinition{
			toolNameProperty(),
			description,
			{
				Key: "language", Label: "Language", Kind: node.PropertyString, Default: "en",
				Description: "The Wikipedia edition to search, by language code: en, id, de, ja.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     WikipediaToolExecutorID,
		Validate:       validateWikipediaToolConfiguration,
		Codex:          toolCodex(),
	}
}

func validateWikipediaToolConfiguration(n workflow.Node) error {
	if err := validateToolNameAndDescription(n); err != nil {
		return err
	}
	if language := statementText(n.Parameters, "language"); language != "" && !wikipediaLanguage.MatchString(language) {
		return fmt.Errorf("language must be a Wikipedia language code such as en or id")
	}
	return nil
}

// executeWikipediaTool emits a Wikipedia tool descriptor.
func executeWikipediaTool(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind":        toolKindWikipedia,
		"name":        toolNameFor(ir),
		"description": textValue(ir.Parameters["toolDescription"], ""),
		"nodeName":    ir.Name,
		"language":    textValue(ir.Parameters["language"], ""),
	}}}}}, nil
}

// WithWikipediaEndpoint points the Wikipedia tool at another MediaWiki API,
// with %s where the language code goes. A mirror, or a test server.
func WithWikipediaEndpoint(format string) AgentOption {
	return func(executor *AgentExecutor) {
		executor.wikipediaEndpoint = format
	}
}

// wikipediaToolFrom wraps a Wikipedia tool descriptor as a callable tool.
func (executor *AgentExecutor) wikipediaToolFrom(ir workflow.IRNode, descriptor map[string]any) (ai.Tool, error) {
	name := textValue(descriptor["name"], "")
	if name == "" {
		return nil, fmt.Errorf("node %q: a connected tool has no name", ir.Name)
	}
	language := strings.TrimSpace(textValue(descriptor["language"], ""))
	if language == "" {
		language = "en"
	}
	if !wikipediaLanguage.MatchString(language) {
		return nil, fmt.Errorf("node %q: tool %q: language %q is not a Wikipedia language code", ir.Name, name, language)
	}
	description := textValue(descriptor["description"], "")
	if strings.TrimSpace(description) == "" {
		description = DefaultWikipediaToolDescription
	}
	endpoint := executor.wikipediaEndpoint
	if endpoint == "" {
		endpoint = DefaultWikipediaEndpoint
	}
	return &wikipediaTool{
		name:        name,
		description: description,
		endpoint:    fmt.Sprintf(endpoint, language),
		agentNode:   ir.Name,
		policy:      executor.httpTool.policy,
		client:      executor.httpTool.client,
	}, nil
}

type wikipediaTool struct {
	name        string
	description string
	endpoint    string
	agentNode   string
	policy      safehttp.Policy
	client      *http.Client
}

func (tool *wikipediaTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        tool.name,
		Description: tool.description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "What to search Wikipedia for.",
				},
			},
			"required": []string{"query"},
		},
	}
}

// Invoke searches, then reads the lead section of the top matches, and
// answers in LangChain's "Page: / Summary:" layout, which is what a model
// prompted for n8n's tool expects back.
func (tool *wikipediaTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	query := strings.TrimSpace(wikipediaQueryFrom(arguments))
	if query == "" {
		return "", fmt.Errorf("node %q: tool %q: the query is empty", tool.agentNode, tool.name)
	}
	var search struct {
		Query struct {
			Search []struct {
				Title string `json:"title"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := tool.get(ctx, url.Values{
		"action": {"query"}, "list": {"search"}, "srsearch": {query},
		"srlimit": {fmt.Sprint(wikipediaTopResults)}, "format": {"json"}, "formatversion": {"2"},
	}, &search); err != nil {
		return "", err
	}
	if len(search.Query.Search) == 0 {
		return "No good Wikipedia Search Result was found", nil
	}
	titles := make([]string, 0, len(search.Query.Search))
	for _, hit := range search.Query.Search {
		titles = append(titles, hit.Title)
	}
	var pages struct {
		Query struct {
			Pages []struct {
				Title   string `json:"title"`
				Extract string `json:"extract"`
				Missing bool   `json:"missing"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := tool.get(ctx, url.Values{
		"action": {"query"}, "prop": {"extracts"}, "exintro": {"1"}, "explaintext": {"1"},
		"redirects": {"1"}, "titles": {strings.Join(titles, "|")},
		"format": {"json"}, "formatversion": {"2"},
	}, &pages); err != nil {
		return "", err
	}
	extracts := map[string]string{}
	for _, page := range pages.Query.Pages {
		if !page.Missing {
			extracts[page.Title] = strings.TrimSpace(page.Extract)
		}
	}
	// Keep the search's ranking: the extracts come back in title order.
	summaries := make([]string, 0, len(titles))
	for _, title := range titles {
		if extract, ok := extracts[title]; ok && extract != "" {
			summaries = append(summaries, "Page: "+title+"\nSummary: "+extract)
		}
	}
	if len(summaries) == 0 {
		return "No good Wikipedia Search Result was found", nil
	}
	return truncateUTF8(strings.Join(summaries, "\n\n"), wikipediaMaxContent), nil
}

func (tool *wikipediaTool) get(ctx context.Context, query url.Values, into any) error {
	target, err := url.Parse(tool.endpoint)
	if err != nil {
		return fmt.Errorf("node %q: tool %q: the Wikipedia address is not valid", tool.agentNode, tool.name)
	}
	target.RawQuery = query.Encode()
	if err := tool.policy.CheckURL(target); err != nil {
		return fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return fmt.Errorf("node %q: tool %q: the Wikipedia request could not be built", tool.agentNode, tool.name)
	}
	request.Header.Set("User-Agent", wikipediaUserAgent)
	request.Header.Set("Accept", "application/json")
	response, err := awaiting.Do(tool.client, request)
	if err != nil {
		return fmt.Errorf("node %q: tool %q: %w", tool.agentNode, tool.name, safehttp.RedactError(err))
	}
	defer response.Body.Close()
	body, truncated, err := tool.policy.ReadResponse(response)
	if err != nil {
		return fmt.Errorf("node %q: tool %q: read the Wikipedia answer: %w", tool.agentNode, tool.name, err)
	}
	if truncated {
		return fmt.Errorf("node %q: tool %q: the Wikipedia answer exceeds the configured size limit", tool.agentNode, tool.name)
	}
	if response.StatusCode >= 400 {
		return fmt.Errorf("node %q: tool %q: Wikipedia answered %d", tool.agentNode, tool.name, response.StatusCode)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("node %q: tool %q: Wikipedia's answer was not the JSON expected", tool.agentNode, tool.name)
	}
	return nil
}

// wikipediaQueryFrom reads the query the model sent: under "query", under
// "input" (LangChain's own key), or by itself. A model asked for a text still
// sends an order number or a year as a number now and then, and what is no
// text is handed on as it was written.
func wikipediaQueryFrom(arguments json.RawMessage) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(arguments, &fields) != nil {
		return queryText(arguments)
	}
	for _, key := range []string{"query", "input"} {
		if text := queryText(fields[key]); text != "" {
			return text
		}
	}
	return ""
}

// queryText is a JSON text's value, and any other value as JSON. Null, and what
// is no JSON, is no query.
func queryText(value json.RawMessage) string {
	var text *string
	if json.Unmarshal(value, &text) == nil {
		if text == nil {
			return ""
		}
		return *text
	}
	var compact bytes.Buffer
	if json.Compact(&compact, value) != nil {
		return ""
	}
	return compact.String()
}
