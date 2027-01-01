package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Hacker News node reads stories, comments and users from the public
// Hacker News search API that Algolia hosts. It needs no credential.
//
// Its parameters carry n8n's keys and option values, and its defaults are
// n8n's, so an imported node that left a parameter out of the file reads it
// the way n8n would have. Every request goes to one fixed address; a
// parameter supplies only an item ID, a user name or query values.
const (
	HackerNewsExecutorID = "core.hackerNews"
	HackerNewsNodeType   = "kilasflow.hackerNews"
	// hackerNewsAPIRoot is the only address the node calls.
	hackerNewsAPIRoot = "https://hn.algolia.com/api/v1"
)

// The node's resources and operations, by n8n's values, and its limits.
const (
	HackerNewsResourceAll     = "all"
	HackerNewsResourceArticle = "article"
	HackerNewsResourceUser    = "user"

	HackerNewsOperationGet    = "get"
	HackerNewsOperationGetAll = "getAll"

	// HackerNewsDefaultResource is the resource a node that names none reads:
	// n8n's editor starts on an article.
	HackerNewsDefaultResource = HackerNewsResourceArticle
	// HackerNewsDefaultLimit is how many results a search returns when it
	// does not return all of them.
	HackerNewsDefaultLimit = 100
	// hackerNewsMaxHitsPerPage is the most results the search API hands back
	// to one request; a larger limit is read as this many.
	hackerNewsMaxHitsPerPage = 1000
	// hackerNewsPageSize is the page size Return All reads with.
	hackerNewsPageSize = 100
	// HackerNewsMaxPages bounds one Return All search. The API itself stops
	// paging well before this, so the bound only guards against an answer
	// that keeps promising more pages.
	HackerNewsMaxPages = 50
)

// hackerNewsDefaultOperation is the operation each resource runs when the
// node names none. Each resource has exactly one.
var hackerNewsDefaultOperation = map[string]string{
	HackerNewsResourceAll:     HackerNewsOperationGetAll,
	HackerNewsResourceArticle: HackerNewsOperationGet,
	HackerNewsResourceUser:    HackerNewsOperationGet,
}

// hackerNewsTagOptions are the item kinds a search can be narrowed to, by the
// tag names the search API reads.
var hackerNewsTagOptions = []node.PropertyOption{
	{Label: "Ask HN", Value: "ask_hn"},
	{Label: "Comment", Value: "comment"},
	{Label: "Front page", Value: "front_page"},
	{Label: "Poll", Value: "poll"},
	{Label: "Show HN", Value: "show_hn"},
	{Label: "Story", Value: "story"},
}

// hackerNewsItemID is an item's ID as the API numbers them.
var hackerNewsItemID = regexp.MustCompile(`^[0-9]{1,15}$`)

// HackerNewsSupports reports whether the node runs an operation of a
// resource. The importer asks it before mapping a node.
func HackerNewsSupports(resource, operation string) bool {
	return hackerNewsDefaultOperation[resource] == operation
}

// HackerNewsDefaultOperation is the operation a resource runs when the node
// names none, or "" for a resource the node does not have.
func HackerNewsDefaultOperation(resource string) string {
	return hackerNewsDefaultOperation[resource]
}

// HackerNewsTagValues are the tags a search can be narrowed to.
func HackerNewsTagValues() []string {
	values := make([]string, 0, len(hackerNewsTagOptions))
	for _, option := range hackerNewsTagOptions {
		values = append(values, option.Value)
	}
	return values
}

// HackerNewsParameters are the top-level parameter keys the node reads for a
// resource, beside resource and operation, and HackerNewsAdditionalFields the
// keys it reads inside additionalFields; both nil for an unknown resource.
func HackerNewsParameters(resource string) []string {
	switch resource {
	case HackerNewsResourceAll:
		return []string{"returnAll", "limit", "additionalFields"}
	case HackerNewsResourceArticle:
		return []string{"articleId", "additionalFields"}
	case HackerNewsResourceUser:
		return []string{"username"}
	}
	return nil
}

// HackerNewsAdditionalFields: see HackerNewsParameters.
func HackerNewsAdditionalFields(resource string) []string {
	switch resource {
	case HackerNewsResourceAll:
		return []string{"keyword", "tags"}
	case HackerNewsResourceArticle:
		return []string{"includeComments"}
	}
	return nil
}

func hackerNewsNode() node.Definition {
	all := []string{HackerNewsResourceAll}
	articles := []string{HackerNewsResourceArticle}
	users := []string{HackerNewsResourceUser}
	return node.Definition{
		Type:        HackerNewsNodeType,
		Version:     workflow.V(1),
		DisplayName: "Hacker News",
		Description: "Searches Hacker News, or reads one item with its comments or one user's profile, through the public search API. No credential is needed.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "builtin:arrow-big-up"},
		IconColor:   "#ff6600",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: HackerNewsDefaultResource,
				Options: []node.PropertyOption{
					{Label: "All", Value: HackerNewsResourceAll},
					{Label: "Article", Value: HackerNewsResourceArticle},
					{Label: "User", Value: HackerNewsResourceUser},
				},
				Description: "Search across every item, read one item by its ID, or read one user's profile.",
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: HackerNewsOperationGet,
				Options: offeredBy(map[string][]string{
					HackerNewsResourceAll:     {HackerNewsOperationGetAll},
					HackerNewsResourceArticle: {HackerNewsOperationGet},
					HackerNewsResourceUser:    {HackerNewsOperationGet},
				}, []node.PropertyOption{
					{Label: "Get", Value: HackerNewsOperationGet},
					{Label: "Get many", Value: HackerNewsOperationGetAll},
				}),
			},
			{
				Key: "articleId", Label: "Article ID", Kind: node.PropertyString, Required: true,
				Description:    "The item's numeric ID: the number after id= in its address on news.ycombinator.com. Comments are items too.",
				DisplayOptions: outlookShown(articles),
			},
			{
				Key: "username", Label: "Username", Kind: node.PropertyString, Required: true,
				Description:    "The user's Hacker News name, as on their profile page.",
				DisplayOptions: outlookShown(users),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				Description: fmt.Sprintf("Read every result, %d to a request, instead of stopping at the limit. "+
					"The search API stops paging on its own after its first thousand results; a search also stops after %d pages.",
					hackerNewsPageSize, HackerNewsMaxPages),
				DisplayOptions: outlookShown(all),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: HackerNewsDefaultLimit,
				Description: fmt.Sprintf("The most results to return, from 1; the API returns at most %d to one search.", hackerNewsMaxHitsPerPage),
				DisplayOptions: node.Visibility{Show: append(outlookShown(all).Show,
					node.Condition{Key: "returnAll", Values: []any{false}})},
			},
			{
				Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
				DisplayOptions: outlookShown([]string{HackerNewsResourceAll, HackerNewsResourceArticle}),
				Fields: []node.PropertyDefinition{
					{
						Key: "keyword", Label: "Keyword", Kind: node.PropertyString, Default: "",
						Description:    "Words to search for. Empty matches every item.",
						DisplayOptions: outlookShown(all),
					},
					{
						Key: "tags", Label: "Tags", Kind: node.PropertyMultiOptions, Options: slices.Clone(hackerNewsTagOptions),
						Description:    "Only items that carry every one of these tags, such as a story that is also on the front page. Empty matches every kind.",
						DisplayOptions: outlookShown(all),
					},
					{
						Key: "includeComments", Label: "Include comments", Kind: node.PropertyBoolean, Default: false,
						Description:    "Keep the item's comment tree in children. Off, children is left out.",
						DisplayOptions: outlookShown(articles),
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     HackerNewsExecutorID,
		Validate:       validateHackerNews,
	}
}

// hackerNewsSelection reads the resource and operation with n8n's defaults
// for one that was left out.
func hackerNewsSelection(parameters map[string]any) (resource, operation string) {
	resource = strings.TrimSpace(textValue(parameters["resource"], HackerNewsDefaultResource))
	operation = strings.TrimSpace(textValue(parameters["operation"], hackerNewsDefaultOperation[resource]))
	return resource, operation
}

// validateHackerNews refuses a literal resource or operation the node does not
// run, and an article or user read with no literal ID or name. A value that
// is an expression, or a plain string holding `{{`, is judged per item when
// the node runs.
func validateHackerNews(n workflow.Node) error {
	resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", HackerNewsDefaultResource)
	if !resourceLiteral {
		return nil
	}
	if hackerNewsDefaultOperation[resource] == "" {
		return fmt.Errorf("the Hacker News node has no resource %q; it reads all (a search), article or user", resource)
	}
	operation, operationLiteral := outlookLiteral(n.Parameters, "operation", hackerNewsDefaultOperation[resource])
	if !operationLiteral {
		return nil
	}
	if !HackerNewsSupports(resource, operation) {
		return fmt.Errorf("the Hacker News node runs %s on resource %s, not %q", hackerNewsDefaultOperation[resource], resource, operation)
	}
	switch resource {
	case HackerNewsResourceArticle:
		id, literal := hackerNewsLiteralText(n.Parameters["articleId"])
		if !literal {
			return nil
		}
		if id == "" {
			return fmt.Errorf("articleId is required: the ID of the item to read")
		}
		if !hackerNewsItemID.MatchString(id) {
			return fmt.Errorf("the article ID %q is not a number; an item's ID is the number after id= in its address", id)
		}
	case HackerNewsResourceUser:
		name, literal := hackerNewsLiteralText(n.Parameters["username"])
		if literal && name == "" {
			return fmt.Errorf("username is required: the name of the user to read")
		}
	}
	return nil
}

// hackerNewsLiteralText reads a parameter as written, trimmed, reporting
// false for one that is an expression or that is neither text nor a number.
func hackerNewsLiteralText(raw any) (string, bool) {
	switch typed := raw.(type) {
	case nil:
		return "", true
	case string:
		if strings.Contains(typed, "{{") || strings.HasPrefix(strings.TrimSpace(typed), "=") {
			return "", false
		}
		return strings.TrimSpace(typed), true
	case float64, int, int64, json.Number:
		return strings.TrimSpace(textValue(typed, "")), true
	}
	return "", false
}

// HackerNewsExecutor runs the Hacker News node.
type HackerNewsExecutor struct {
	// root is the API address requests go to, with no trailing slash.
	root   string
	policy safehttp.Policy
	client *http.Client
}

// NewHackerNewsExecutor builds the node over the egress policy.
func NewHackerNewsExecutor(policy safehttp.Policy) *HackerNewsExecutor {
	return &HackerNewsExecutor{root: hackerNewsAPIRoot, policy: policy, client: safehttp.NewClient(policy)}
}

// Execute runs the node once per input item, with that item's parameters
// resolved. A search emits one item per result, a read one item. A failure
// fails the item it belongs to; the runner keeps the others when the node
// continues on failure.
func (executor *HackerNewsExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		resource, operation := hackerNewsSelection(resolved.Parameters)
		if hackerNewsDefaultOperation[resource] == "" {
			return nil, fmt.Errorf("node %q: the resource %q is not one this node reads: use all, article or user", resolved.Name, resource)
		}
		if !HackerNewsSupports(resource, operation) {
			return nil, fmt.Errorf("node %q: the operation %q is not one resource %s runs: use %s", resolved.Name, operation, resource, hackerNewsDefaultOperation[resource])
		}
		var (
			answers []map[string]any
			err     error
		)
		switch resource {
		case HackerNewsResourceAll:
			answers, err = executor.search(ctx, resolved)
		case HackerNewsResourceArticle:
			var answer map[string]any
			answer, err = executor.article(ctx, resolved)
			answers = []map[string]any{answer}
		case HackerNewsResourceUser:
			var answer map[string]any
			answer, err = executor.user(ctx, resolved)
			answers = []map[string]any{answer}
		}
		if err != nil {
			return nil, err
		}
		produced := make([]workflow.Item, 0, len(answers))
		for _, answer := range answers {
			produced = append(produced, workflow.Item{JSON: answer, Paired: item.Paired})
		}
		return produced, nil
	})
}

// search reads a search's results, one page at most unless Return All is on.
func (executor *HackerNewsExecutor) search(ctx context.Context, ir workflow.IRNode) ([]map[string]any, error) {
	query, err := hackerNewsSearchQuery(ir.Parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	returnAll, err := hackerNewsFlag(ir.Parameters["returnAll"], "returnAll")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !returnAll {
		limit, err := hackerNewsLimit(ir.Parameters["limit"])
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		query.Set("hitsPerPage", strconv.Itoa(min(limit, hackerNewsMaxHitsPerPage)))
		answer, err := executor.read(ctx, ir, "search", query, "a search")
		if err != nil {
			return nil, err
		}
		hits := hackerNewsHits(answer)
		if len(hits) > limit {
			hits = hits[:limit]
		}
		return hits, nil
	}
	query.Set("hitsPerPage", strconv.Itoa(hackerNewsPageSize))
	var hits []map[string]any
	for page := 0; page < HackerNewsMaxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		query.Set("page", strconv.Itoa(page))
		answer, err := executor.read(ctx, ir, "search", query, "a search")
		if err != nil {
			return nil, err
		}
		found := hackerNewsHits(answer)
		hits = append(hits, found...)
		pages := numberValue(answer["nbPages"])
		if len(found) == 0 || float64(page+1) >= pages {
			break
		}
	}
	return hits, nil
}

// hackerNewsSearchQuery builds a search's keyword and tags.
func hackerNewsSearchQuery(parameters map[string]any) (url.Values, error) {
	query := url.Values{}
	fields, err := hackerNewsFields(parameters)
	if err != nil {
		return nil, err
	}
	switch keyword := fields["keyword"].(type) {
	case nil:
	case string:
		if text := strings.TrimSpace(keyword); text != "" {
			query.Set("query", text)
		}
	case float64, int, int64, json.Number, bool:
		query.Set("query", textValue(keyword, ""))
	default:
		return nil, fmt.Errorf("the keyword is not a single value: pick one field in the expression")
	}
	tags, err := hackerNewsTags(fields["tags"])
	if err != nil {
		return nil, err
	}
	if len(tags) > 0 {
		// A plain comma list makes the search API keep only hits that carry
		// every tag, as n8n's Hacker News node asks for them.
		query.Set("tags", strings.Join(tags, ","))
	}
	return query, nil
}

// hackerNewsFields reads the additionalFields collection, absent being empty.
func hackerNewsFields(parameters map[string]any) (map[string]any, error) {
	switch fields := parameters["additionalFields"].(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return fields, nil
	}
	return nil, fmt.Errorf("additionalFields is not a set of fields")
}

// hackerNewsTags reads the tags as a list, or as the comma-separated text an
// expression may produce, refusing a tag the search API does not have.
func hackerNewsTags(raw any) ([]string, error) {
	var listed []string
	switch typed := raw.(type) {
	case nil:
	case string:
		listed = strings.Split(typed, ",")
	case []string:
		listed = typed
	case []any:
		for _, entry := range typed {
			text, isText := entry.(string)
			if !isText {
				return nil, fmt.Errorf("the tags hold %v, which is not a tag name", entry)
			}
			listed = append(listed, text)
		}
	default:
		return nil, fmt.Errorf("the tags are not a list of tag names")
	}
	tags := make([]string, 0, len(listed))
	for _, tag := range listed {
		tag = strings.TrimSpace(tag)
		if tag == "" || slices.Contains(tags, tag) {
			continue
		}
		if !slices.Contains(HackerNewsTagValues(), tag) {
			return nil, fmt.Errorf("the tag %q is not one the search reads: use %s", tag, strings.Join(HackerNewsTagValues(), ", "))
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

// hackerNewsLimit reads the limit as a whole number from 1, absent being the
// default.
func hackerNewsLimit(raw any) (int, error) {
	var value float64
	switch typed := raw.(type) {
	case nil:
		return HackerNewsDefaultLimit, nil
	case float64:
		value = typed
	case int:
		value = float64(typed)
	case int64:
		value = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, fmt.Errorf("the limit %q is not a number", typed.String())
		}
		value = parsed
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return HackerNewsDefaultLimit, nil
		}
		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, fmt.Errorf("the limit %q is not a number", text)
		}
		value = parsed
	default:
		return 0, fmt.Errorf("the limit is not a number")
	}
	if math.IsNaN(value) || value < 1 || value != math.Trunc(value) {
		return 0, fmt.Errorf("the limit %s is not a whole number from 1", strconv.FormatFloat(value, 'f', -1, 64))
	}
	return int(min(value, math.MaxInt32)), nil
}

// hackerNewsFlag reads a switch, from a boolean or the text an expression
// produced, absent being off.
func hackerNewsFlag(raw any, name string) (bool, error) {
	switch typed := raw.(type) {
	case nil:
		return false, nil
	case bool:
		return typed, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "", "false":
			return false, nil
		case "true":
			return true, nil
		}
	}
	return false, fmt.Errorf("%s is %v, not true or false", name, raw)
}

// hackerNewsHits are a search answer's results that are objects.
func hackerNewsHits(answer map[string]any) []map[string]any {
	list, _ := answer["hits"].([]any)
	hits := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if hit, isObject := entry.(map[string]any); isObject {
			hits = append(hits, hit)
		}
	}
	return hits
}

// article reads one item, without its comment tree unless asked.
func (executor *HackerNewsExecutor) article(ctx context.Context, ir workflow.IRNode) (map[string]any, error) {
	id, err := hackerNewsResolvedText(ir.Parameters["articleId"], "article ID")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !hackerNewsItemID.MatchString(id) {
		return nil, fmt.Errorf("node %q: the article ID %q is not a number", ir.Name, id)
	}
	fields, err := hackerNewsFields(ir.Parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	comments, err := hackerNewsFlag(fields["includeComments"], "includeComments")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	answer, err := executor.read(ctx, ir, "items/"+id, nil, "item "+id)
	if err != nil {
		return nil, err
	}
	if !comments {
		delete(answer, "children")
	}
	return answer, nil
}

// user reads one user's profile.
func (executor *HackerNewsExecutor) user(ctx context.Context, ir workflow.IRNode) (map[string]any, error) {
	name, err := hackerNewsResolvedText(ir.Parameters["username"], "username")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// A dot segment would leave the users path once the URL is resolved.
	if name == "." || name == ".." {
		return nil, fmt.Errorf("node %q: %q is not a username", ir.Name, name)
	}
	return executor.read(ctx, ir, "users/"+url.PathEscape(name), nil, "user "+name)
}

// hackerNewsResolvedText reads an ID or name after resolution: text or a
// number, not empty.
func hackerNewsResolvedText(raw any, name string) (string, error) {
	switch raw.(type) {
	case nil, string, float64, int, int64, json.Number:
	case []any:
		return "", fmt.Errorf("the %s is a list, not a single value: pick one element in the expression", name)
	default:
		return "", fmt.Errorf("the %s is not a single value", name)
	}
	text := strings.TrimSpace(textValue(raw, ""))
	if text == "" {
		return "", fmt.Errorf("the %s is empty", name)
	}
	return text, nil
}

// read sends one GET to the API and returns its answer, which must be a JSON
// object. what names the read in an error.
func (executor *HackerNewsExecutor) read(ctx context.Context, ir workflow.IRNode, path string, query url.Values, what string) (map[string]any, error) {
	target, err := url.Parse(executor.root + "/" + path)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Hacker News address could not be built", ir.Name)
	}
	if query != nil {
		target.RawQuery = query.Encode()
	}
	if err := executor.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Hacker News request could not be built", ir.Name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	response, err := awaiting.Do(executor.client, httpRequest)
	if err != nil {
		return nil, fmt.Errorf("node %q: Hacker News could not be reached: %w", ir.Name, safehttp.RedactError(err))
	}
	contents, truncated, err := executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("node %q: read the Hacker News answer: %w", ir.Name, err)
	}
	if truncated {
		return nil, fmt.Errorf("node %q: the Hacker News answer exceeds the configured size limit", ir.Name)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, hackerNewsStatusError(ir, what, response.StatusCode, contents)
	}
	var answer map[string]any
	if err := json.Unmarshal(contents, &answer); err != nil || answer == nil {
		return nil, fmt.Errorf("node %q: Hacker News answered %d to a read of %s with something other than a JSON object", ir.Name, response.StatusCode, what)
	}
	return answer, nil
}

// hackerNewsStatusError describes a refused read by its status and the API's
// own message, which it puts in an error or message field.
func hackerNewsStatusError(ir workflow.IRNode, what string, status int, contents []byte) error {
	detail := ""
	var refusal map[string]any
	if json.Unmarshal(contents, &refusal) == nil && refusal != nil {
		detail = strings.TrimSpace(textValue(refusal["error"], textValue(refusal["message"], "")))
	} else {
		detail = strings.TrimSpace(string(contents))
	}
	if len(detail) > 300 {
		detail = truncateUTF8(detail, 300) + "…"
	}
	var hint string
	switch {
	case status == http.StatusNotFound:
		hint = "; check that it exists"
	case status == http.StatusTooManyRequests:
		hint = "; the search API limits how often one address may call it, so try again later"
	case status >= 500:
		hint = "; the search API is having trouble, so try again later"
	}
	if detail == "" {
		return fmt.Errorf("node %q: Hacker News answered %d to a read of %s%s", ir.Name, status, what, hint)
	}
	return fmt.Errorf("node %q: Hacker News answered %d to a read of %s: %s%s", ir.Name, status, what, detail, hint)
}
