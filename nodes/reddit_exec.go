package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Reddit's API limits that shape how the node calls it.
const (
	redditAPIRoot = "https://oauth.reddit.com"
	// redditPageSize is the most a listing returns to one request.
	redditPageSize = 100
	// redditDefaultLimit is n8n's own default for a listing's limit.
	redditDefaultLimit = 100
	// redditMaxPages bounds one listing. Reddit ends its own listings near
	// a thousand entries; a server that keeps handing out cursors cannot
	// hold a run, or its memory, forever.
	redditMaxPages = 100
	// redditMaxWait caps a rate-limit wait the node will honour.
	redditMaxWait = 60 * time.Second
)

var (
	// redditSubredditPattern is a subreddit name, or several joined with +
	// as Reddit reads a multireddit's listing.
	redditSubredditPattern = regexp.MustCompile(`^[A-Za-z0-9_]{2,21}(\+[A-Za-z0-9_]{2,21})*$`)
	// redditUserPattern is a username as Reddit allows one.
	redditUserPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,20}$`)
	// redditIDPattern is a post's or a comment's ID: base 36.
	redditIDPattern = regexp.MustCompile(`^[a-z0-9]{1,13}$`)
)

// RedditExecutor runs the Reddit node. Every request goes to one fixed API
// root through the instance's egress policy, carries the User-Agent Reddit
// asks for, and is signed with the attached redditOAuth2Api credential only
// after the credential's host scope has admitted the address. A request
// Reddit rate limits (429) is sent again after the reset its headers give, a
// bounded number of times, and a run that has spent its allowance waits for
// the reset before its next request.
type RedditExecutor struct {
	api *chatAPI
	// sleep is a seam so a test does not wait out a rate limit.
	sleep func(context.Context, time.Duration) error
	// retryWaits are the waits before each retry of a rate-limited request
	// whose answer named no reset; their count bounds the retries.
	retryWaits []time.Duration
	maxPages   int
}

// NewRedditExecutor builds the Reddit node over the egress policy.
func NewRedditExecutor(policy safehttp.Policy) *RedditExecutor {
	return newRedditExecutor(policy, redditAPIRoot)
}

func newRedditExecutor(policy safehttp.Policy, root string) *RedditExecutor {
	return &RedditExecutor{
		api:        newChatAPI("Reddit", strings.TrimRight(root, "/"), policy),
		sleep:      awaiting.Pause,
		retryWaits: []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second},
		maxPages:   redditMaxPages,
	}
}

// redditRun is one Execute call: the executor, the run's request, and the
// wait Reddit's headers asked for before the next request.
type redditRun struct {
	executor *RedditExecutor
	ctx      context.Context
	request  engine.Request
	pause    time.Duration
}

// redditCall is one item's work: the run and the credential it signs with.
type redditCall struct {
	*redditRun
	ir         workflow.IRNode
	credential engine.Credential
}

// Execute runs the operation once for each item, with that item's parameters
// resolved.
func (executor *RedditExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	run := &redditRun{executor: executor, ctx: ctx, request: request}
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		produced, err := run.item(resolved)
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

func (run *redditRun) item(ir workflow.IRNode) ([]workflow.Item, error) {
	if err := run.ctx.Err(); err != nil {
		return nil, err
	}
	resource, operation := chatOperation(ir, RedditDefaultResource, "")
	if operation == "" {
		operation = redditDefaultOperation[resource]
	}
	if !RedditSupports(resource, operation) {
		return nil, unsupportedChatOperation(ir, "Reddit", resource, operation)
	}
	credential, err := run.credential(ir)
	if err != nil {
		return nil, err
	}
	call := &redditCall{redditRun: run, ir: ir, credential: credential}
	switch resource + "." + operation {
	case "post.create":
		return call.createPost()
	case "post.delete":
		return call.deleteThing("postId", "t3", "post")
	case "post.get":
		return call.getPost()
	case "post.getAll":
		return call.listPosts()
	case "post.search":
		return call.searchPosts()
	case "postComment.create":
		return call.comment("postId", "t3", "post", "commentText")
	case "postComment.reply":
		return call.comment("commentId", "t1", "comment", "replyText")
	case "postComment.delete":
		return call.deleteThing("commentId", "t1", "comment")
	case "postComment.getAll":
		return call.listComments()
	case "profile.get":
		return call.getProfile()
	case "subreddit.get":
		return call.getSubreddit()
	case "subreddit.getAll":
		return call.listSubreddits()
	case "user.get":
		return call.getUser()
	}
	return nil, unsupportedChatOperation(ir, "Reddit", resource, operation)
}

// credential resolves the node's Reddit credential, refreshing its token when
// it is about to expire, and checks that it is connected.
func (run *redditRun) credential(ir workflow.IRNode) (engine.Credential, error) {
	credential, found, err := run.request.ResolveAttachedCredential(run.ctx, ir, RedditCredentialType)
	if err != nil {
		return engine.Credential{}, err
	}
	if !found {
		return engine.Credential{}, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, RedditCredentialType)
	}
	if err := credential.CheckType(RedditCredentialType); err != nil {
		return engine.Credential{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if strings.TrimSpace(credential.Fields["access_token"]) == "" {
		return engine.Credential{}, fmt.Errorf("node %q: the Reddit credential is not connected: open it and press Connect", ir.Name)
	}
	return credential, nil
}

// --- Requests ---------------------------------------------------------------

// redditError is a request Reddit refused, with the explanation it gave.
type redditError struct {
	node, action, code, message string
	status, retries             int
}

func (failure *redditError) Error() string {
	text := fmt.Sprintf("node %q: Reddit answered %d to %s", failure.node, failure.status, failure.action)
	if failure.status < 300 {
		text = fmt.Sprintf("node %q: Reddit refused to %s", failure.node, failure.action)
	}
	if failure.code != "" {
		text += ": " + failure.code
		if failure.message != "" {
			text += ", " + failure.message
		}
	} else if failure.message != "" {
		text += ": " + failure.message
	}
	if failure.status == http.StatusTooManyRequests {
		text += fmt.Sprintf(" (still rate limited after %d retries; Reddit allows each app about 100 requests a minute)", failure.retries)
	}
	return text
}

// ItemErrorFields is what an error item carries beside the message, in the
// shape the HTTP Request node uses, so a flow can branch on httpCode.
func (failure *redditError) ItemErrorFields() map[string]any {
	return map[string]any{"httpCode": strconv.Itoa(failure.status), "description": failure.message, "errorType": failure.code}
}

// failure reads Reddit's error answer. Reddit explains a refusal in one of a
// few shapes: {"message", "error"}, with "explanation" and "reason" for a
// subreddit that is private or banned, or, for a form call, the errors list
// read by formErrors. Whatever is kept is scrubbed of any secret the run
// knows before it is trimmed.
func (call *redditCall) failure(action string, status int, contents []byte) *redditError {
	failure := &redditError{node: call.ir.Name, action: action, status: status}
	var answer map[string]any
	if json.Unmarshal(contents, &answer) == nil && answer != nil {
		if code, message := redditFormErrors(answer); code != "" {
			failure.code, failure.message = code, message
		} else {
			parts := []string{}
			for _, key := range []string{"message", "explanation", "reason"} {
				if text := strings.TrimSpace(textValue(answer[key], "")); text != "" {
					parts = append(parts, text)
				}
			}
			failure.message = strings.Join(parts, ": ")
		}
	} else if text := strings.TrimSpace(string(contents)); text != "" && !strings.HasPrefix(text, "<") {
		failure.message = text
	}
	failure.message = truncateUTF8(strings.TrimSpace(call.request.Scrub(failure.message)), 500)
	if failure.message == "" || strings.EqualFold(failure.message, http.StatusText(status)) {
		switch status {
		case http.StatusUnauthorized:
			failure.message = "the access token was refused: open the Reddit credential and press Connect again"
		case http.StatusForbidden:
			failure.message = "the signed-in account may not do this, or the credential was connected without the scope it needs"
		case http.StatusNotFound:
			failure.message = "it does not exist, or it is not visible to the signed-in account"
		}
	}
	return failure
}

// redditFormErrors reads the errors list a form call answers with, even with
// a 200: {"json": {"errors": [["CODE", "message", "field"], ...]}}. It
// returns the first error's code and its message, with any others counted.
func redditFormErrors(answer map[string]any) (string, string) {
	errorsList, _ := mapValue(answer["json"])["errors"].([]any)
	if len(errorsList) == 0 {
		return "", ""
	}
	first, _ := errorsList[0].([]any)
	code, message := "", ""
	if len(first) > 0 {
		code = textValue(first[0], "")
	}
	if len(first) > 1 {
		message = textValue(first[1], "")
	}
	if len(first) > 2 {
		if field := textValue(first[2], ""); field != "" {
			message += " (" + field + ")"
		}
	}
	if code == "" {
		code = "ERROR"
	}
	if len(errorsList) > 1 {
		message += fmt.Sprintf("; and %d more", len(errorsList)-1)
	}
	return code, message
}

// send makes one request, with form as its body when it has one, waiting out
// a rate limit a bounded number of times, and decodes Reddit's JSON answer,
// an object or, for a post and its comments, a list.
func (call *redditCall) send(action, method, path string, query url.Values, form url.Values) (any, error) {
	executor := call.executor
	for attempt := 0; ; attempt++ {
		if err := call.ctx.Err(); err != nil {
			return nil, err
		}
		if call.pause > 0 {
			wait := call.pause
			call.pause = 0
			if err := executor.sleep(call.ctx, wait); err != nil {
				return nil, err
			}
		}
		httpRequest, err := call.build(method, path, query, form)
		if err != nil {
			return nil, err
		}
		contents, response, err := executor.api.send(call.ir, httpRequest)
		if err != nil {
			return nil, err
		}
		reset, spent := redditRateLimit(response.Header)
		if response.StatusCode == http.StatusTooManyRequests && attempt < len(executor.retryWaits) {
			wait := executor.retryWaits[attempt]
			if reset > 0 {
				wait = reset
			} else if after := redditSeconds(response.Header.Get("Retry-After")); after > 0 {
				wait = after
			}
			if err := executor.sleep(call.ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		if spent && reset > 0 {
			// The allowance is spent: the next request of this run waits
			// for it to come back rather than being refused.
			call.pause = reset
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			failure := call.failure(action, response.StatusCode, contents)
			failure.retries = attempt
			return nil, failure
		}
		if len(bytes.TrimSpace(contents)) == 0 {
			return map[string]any{}, nil
		}
		var decoded any
		if err := json.Unmarshal(contents, &decoded); err != nil {
			return nil, fmt.Errorf("node %q: Reddit's answer to %s is not JSON", call.ir.Name, action)
		}
		if object, isObject := decoded.(map[string]any); isObject {
			if code, _ := redditFormErrors(object); code != "" {
				return nil, call.failure(action, response.StatusCode, contents)
			}
		}
		return decoded, nil
	}
}

// build makes one request to the API root after the egress policy has
// admitted it, and signs it with the credential once the credential's host
// scope has.
func (call *redditCall) build(method, path string, query url.Values, form url.Values) (*http.Request, error) {
	api := call.executor.api
	target, err := url.Parse(api.root + path)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Reddit address could not be built", call.ir.Name)
	}
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	if err := api.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", call.ir.Name, safehttp.RedactError(err))
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	httpRequest, err := http.NewRequestWithContext(call.ctx, method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Reddit request could not be built", call.ir.Name)
	}
	if form != nil {
		httpRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("User-Agent", credentials.RedditUserAgent)
	if err := call.credential.ScopeRequest(httpRequest); err != nil {
		return nil, fmt.Errorf("node %q: %w", call.ir.Name, err)
	}
	if err := credentials.Apply(httpRequest, call.credential.Type, call.credential.Fields); err != nil {
		return nil, fmt.Errorf("node %q: %w", call.ir.Name, err)
	}
	return httpRequest, nil
}

// redditRateLimit reads Reddit's rate-limit headers: how long until the
// allowance resets, capped, and whether it is spent.
func redditRateLimit(header http.Header) (time.Duration, bool) {
	reset := redditSeconds(header.Get("X-Ratelimit-Reset"))
	remaining, err := strconv.ParseFloat(strings.TrimSpace(header.Get("X-Ratelimit-Remaining")), 64)
	spent := err == nil && remaining < 1
	return reset, spent
}

// redditSeconds reads a number of seconds, capped at redditMaxWait; zero when
// it is not one.
func redditSeconds(raw string) time.Duration {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	wait := time.Duration(seconds * float64(time.Second))
	if wait > redditMaxWait {
		return redditMaxWait
	}
	return wait
}

// object sends a request whose answer must be a JSON object.
func (call *redditCall) object(action, method, path string, query, form url.Values) (map[string]any, error) {
	answer, err := call.send(action, method, path, query, form)
	if err != nil {
		return nil, err
	}
	object, isObject := answer.(map[string]any)
	if !isObject {
		return nil, fmt.Errorf("node %q: Reddit did not answer %s with a JSON object", call.ir.Name, action)
	}
	return object, nil
}

// listing reads a Reddit listing a page at a time, following its after
// cursor, up to the limit (0 for all) or the page bound, and returns the data
// of each entry.
func (call *redditCall) listing(action, path string, query url.Values, limit int) ([]map[string]any, error) {
	collected := []map[string]any{}
	seen := map[string]bool{}
	after := ""
	for page := 0; ; page++ {
		if page >= call.executor.maxPages {
			return nil, fmt.Errorf("node %q: %s passed %d pages of %d, the most one run of this node reads; set a limit",
				call.ir.Name, action, call.executor.maxPages, redditPageSize)
		}
		size := redditPageSize
		if limit > 0 && limit-len(collected) < size {
			size = limit - len(collected)
		}
		paged := url.Values{}
		for key, values := range query {
			paged[key] = append([]string(nil), values...)
		}
		paged.Set("limit", strconv.Itoa(size))
		if after != "" {
			paged.Set("after", after)
		}
		answer, err := call.object(action, http.MethodGet, path, paged, nil)
		if err != nil {
			return nil, err
		}
		data := mapValue(answer["data"])
		children, _ := data["children"].([]any)
		for _, child := range children {
			if entry := mapValue(mapValue(child)["data"]); entry != nil {
				collected = append(collected, entry)
			}
		}
		if limit > 0 && len(collected) >= limit {
			return collected[:limit], nil
		}
		next := strings.TrimSpace(textValue(data["after"], ""))
		if next == "" || len(children) == 0 || seen[next] {
			return collected, nil
		}
		seen[next] = true
		after = next
	}
}

// --- Parameters -------------------------------------------------------------

// subreddit reads a subreddit's name, with an r/ before it read as well.
func (call *redditCall) subreddit() (string, error) {
	name := strings.TrimSpace(textValue(call.ir.Parameters["subreddit"], ""))
	name = strings.TrimPrefix(strings.TrimPrefix(name, "/"), "r/")
	name = strings.TrimSuffix(name, "/")
	if name == "" {
		return "", fmt.Errorf("node %q: name the subreddit", call.ir.Name)
	}
	if !redditSubredditPattern.MatchString(name) {
		return "", fmt.Errorf("node %q: %q is not a subreddit's name", call.ir.Name, truncateUTF8(name, 40))
	}
	return name, nil
}

// username reads a user's name, with a u/ before it read as well.
func (call *redditCall) username() (string, error) {
	name := strings.TrimSpace(textValue(call.ir.Parameters["username"], ""))
	name = strings.TrimPrefix(name, "/")
	for _, prefix := range []string{"u/", "user/"} {
		name = strings.TrimPrefix(name, prefix)
	}
	name = strings.TrimSuffix(name, "/")
	if name == "" {
		return "", fmt.Errorf("node %q: name the user", call.ir.Name)
	}
	if !redditUserPattern.MatchString(name) {
		return "", fmt.Errorf("node %q: %q is not a Reddit username", call.ir.Name, truncateUTF8(name, 40))
	}
	return name, nil
}

// thingID reads a post's or a comment's ID from key, with its kind's prefix
// (t3_ for a post, t1_ for a comment) read as well.
func (call *redditCall) thingID(key, kind, noun string) (string, error) {
	id := strings.ToLower(strings.TrimSpace(textValue(call.ir.Parameters[key], "")))
	id = strings.TrimPrefix(id, kind+"_")
	if id == "" {
		return "", fmt.Errorf("node %q: name the %s by its ID", call.ir.Name, noun)
	}
	if !redditIDPattern.MatchString(id) {
		return "", fmt.Errorf("node %q: %q is not a Reddit %s ID", call.ir.Name, truncateUTF8(id, 40), noun)
	}
	return id, nil
}

// choice reads one of a choice parameter's values, its default when unset.
func (call *redditCall) choice(parameters map[string]any, key, fallback, resource string) (string, error) {
	value := strings.TrimSpace(textValue(parameters[key], ""))
	if value == "" {
		value = fallback
	}
	if !RedditSupportsChoice(resource, key, value) {
		return "", fmt.Errorf("node %q: %s %q is not one this node runs", call.ir.Name, key, truncateUTF8(value, 40))
	}
	return value, nil
}

// redditOne is one item of an object Reddit answered with, empty when the
// answer held none where it should have.
func redditOne(object map[string]any) []workflow.Item {
	if object == nil {
		object = map[string]any{}
	}
	return []workflow.Item{{JSON: object}}
}

func redditItems(entries []map[string]any) []workflow.Item {
	items := make([]workflow.Item, 0, len(entries))
	for _, entry := range entries {
		items = append(items, workflow.Item{JSON: entry})
	}
	return items
}

// redditObjects keeps the objects of a list.
func redditObjects(raw any) []map[string]any {
	list, _ := raw.([]any)
	objects := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if object := mapValue(entry); object != nil {
			objects = append(objects, object)
		}
	}
	return objects
}

// --- Posts ------------------------------------------------------------------

func (call *redditCall) createPost() ([]workflow.Item, error) {
	subreddit, err := call.subreddit()
	if err != nil {
		return nil, err
	}
	kind, err := call.choice(call.ir.Parameters, "kind", "self", RedditResourcePost)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(textValue(call.ir.Parameters["title"], ""))
	if title == "" {
		return nil, fmt.Errorf("node %q: a post needs a title", call.ir.Name)
	}
	form := url.Values{"api_type": {"json"}, "sr": {subreddit}, "kind": {kind}, "title": {title}}
	if kind == "link" {
		link := strings.TrimSpace(textValue(call.ir.Parameters["url"], ""))
		if link == "" {
			return nil, fmt.Errorf("node %q: a link post needs a URL", call.ir.Name)
		}
		form.Set("url", link)
		if outlookTruthy(call.ir.Parameters["resubmit"]) {
			form.Set("resubmit", "true")
		}
	} else {
		form.Set("text", textValue(call.ir.Parameters["text"], ""))
	}
	answer, err := call.object("create the post", http.MethodPost, "/api/submit", nil, form)
	if err != nil {
		return nil, err
	}
	return redditOne(mapValue(mapValue(answer["json"])["data"])), nil
}

// deleteThing deletes a post or a comment and outputs n8n's {success: true}.
func (call *redditCall) deleteThing(key, kind, noun string) ([]workflow.Item, error) {
	id, err := call.thingID(key, kind, noun)
	if err != nil {
		return nil, err
	}
	if _, err := call.send("delete the "+noun, http.MethodPost, "/api/del", nil, url.Values{"id": {kind + "_" + id}}); err != nil {
		return nil, err
	}
	return outlookSuccess(), nil
}

// postAndComments reads a post's page: a list of two listings, the post and
// its comments.
func (call *redditCall) postAndComments(action string, query url.Values) ([]any, error) {
	subreddit, err := call.subreddit()
	if err != nil {
		return nil, err
	}
	id, err := call.thingID("postId", "t3", "post")
	if err != nil {
		return nil, err
	}
	answer, err := call.send(action, http.MethodGet, "/r/"+url.PathEscape(subreddit)+"/comments/"+id, query, nil)
	if err != nil {
		return nil, err
	}
	listings, isList := answer.([]any)
	if !isList || len(listings) < 2 {
		return nil, fmt.Errorf("node %q: Reddit did not answer %s with a post and its comments", call.ir.Name, action)
	}
	return listings, nil
}

func (call *redditCall) getPost() ([]workflow.Item, error) {
	listings, err := call.postAndComments("read the post", nil)
	if err != nil {
		return nil, err
	}
	children, _ := mapValue(mapValue(listings[0])["data"])["children"].([]any)
	if len(children) == 0 {
		return nil, fmt.Errorf("node %q: Reddit answered with no post", call.ir.Name)
	}
	return redditOne(mapValue(mapValue(children[0])["data"])), nil
}

func (call *redditCall) listPosts() ([]workflow.Item, error) {
	subreddit, err := call.subreddit()
	if err != nil {
		return nil, err
	}
	limit, err := outlookLimit(call.ir)
	if err != nil {
		return nil, err
	}
	path := "/r/" + url.PathEscape(subreddit)
	filters := mapValue(call.ir.Parameters["filters"])
	if category := strings.TrimSpace(textValue(filters["category"], "")); category != "" {
		if !redditPostCategories[category] {
			return nil, fmt.Errorf("node %q: category %q is not one of hot, new, rising or top", call.ir.Name, truncateUTF8(category, 40))
		}
		path += "/" + category
	}
	entries, err := call.listing("list the posts", path, nil, limit)
	if err != nil {
		return nil, err
	}
	return redditItems(entries), nil
}

func (call *redditCall) searchPosts() ([]workflow.Item, error) {
	location, err := call.choice(call.ir.Parameters, "location", "subreddit", RedditResourcePost)
	if err != nil {
		return nil, err
	}
	keyword := strings.TrimSpace(textValue(call.ir.Parameters["keyword"], ""))
	if keyword == "" {
		return nil, fmt.Errorf("node %q: name the keyword to search for", call.ir.Name)
	}
	limit, err := outlookLimit(call.ir)
	if err != nil {
		return nil, err
	}
	query := url.Values{"q": {keyword}}
	if sort := strings.TrimSpace(textValue(mapValue(call.ir.Parameters["additionalFields"])["sort"], "")); sort != "" {
		if !redditSearchSorts[sort] {
			return nil, fmt.Errorf("node %q: sort %q is not one of comments, hot, new, relevance or top", call.ir.Name, truncateUTF8(sort, 40))
		}
		query.Set("sort", sort)
	}
	path := "/search"
	if location == "subreddit" {
		subreddit, err := call.subreddit()
		if err != nil {
			return nil, err
		}
		path = "/r/" + url.PathEscape(subreddit) + "/search"
		query.Set("restrict_sr", "true")
	}
	entries, err := call.listing("search the posts", path, query, limit)
	if err != nil {
		return nil, err
	}
	return redditItems(entries), nil
}

// --- Comments ---------------------------------------------------------------

// comment writes a comment on a post (t3) or a reply to a comment (t1) and
// outputs the comment Reddit made.
func (call *redditCall) comment(key, kind, noun, textKey string) ([]workflow.Item, error) {
	id, err := call.thingID(key, kind, noun)
	if err != nil {
		return nil, err
	}
	text := textValue(call.ir.Parameters[textKey], "")
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("node %q: the comment has no text", call.ir.Name)
	}
	action := "comment on the post"
	if kind == "t1" {
		action = "reply to the comment"
	}
	form := url.Values{"api_type": {"json"}, "thing_id": {kind + "_" + id}, "text": {text}}
	answer, err := call.object(action, http.MethodPost, "/api/comment", nil, form)
	if err != nil {
		return nil, err
	}
	things, _ := mapValue(mapValue(answer["json"])["data"])["things"].([]any)
	if len(things) == 0 {
		return nil, fmt.Errorf("node %q: Reddit did not answer with the comment it made", call.ir.Name)
	}
	return redditOne(mapValue(mapValue(things[0])["data"])), nil
}

// listComments outputs a post's comments, top-level and replies as Reddit
// nests them, without the "load more" placeholders Reddit adds to a long
// thread. Reddit answers a post's comments in one request, which the limit
// bounds.
func (call *redditCall) listComments() ([]workflow.Item, error) {
	limit, err := outlookLimit(call.ir)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	listings, err := call.postAndComments("read the post's comments", query)
	if err != nil {
		return nil, err
	}
	children, _ := mapValue(mapValue(listings[1])["data"])["children"].([]any)
	comments := []map[string]any{}
	for _, child := range children {
		object := mapValue(child)
		if textValue(object["kind"], "") != "t1" {
			continue
		}
		if entry := mapValue(object["data"]); entry != nil {
			comments = append(comments, entry)
		}
		if limit > 0 && len(comments) >= limit {
			break
		}
	}
	return redditItems(comments), nil
}

// --- Profile, subreddits and users -------------------------------------------

func (call *redditCall) getProfile() ([]workflow.Item, error) {
	details, err := call.choice(call.ir.Parameters, "details", "identity", RedditResourceProfile)
	if err != nil {
		return nil, err
	}
	path := "/api/v1/me"
	if details != "identity" {
		path += "/" + details
	}
	answer, err := call.object("read the profile's "+details, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	switch details {
	case "karma":
		return redditItems(redditObjects(answer["data"])), nil
	case "trophies":
		trophies := []map[string]any{}
		for _, trophy := range redditObjects(mapValue(answer["data"])["trophies"]) {
			if entry := mapValue(trophy["data"]); entry != nil {
				trophies = append(trophies, entry)
			}
		}
		return redditItems(trophies), nil
	}
	return redditOne(answer), nil
}

func (call *redditCall) getSubreddit() ([]workflow.Item, error) {
	content, err := call.choice(call.ir.Parameters, "content", "about", RedditResourceSubreddit)
	if err != nil {
		return nil, err
	}
	subreddit, err := call.subreddit()
	if err != nil {
		return nil, err
	}
	path := "/r/" + url.PathEscape(subreddit) + "/about"
	if content == "rules" {
		answer, err := call.object("read the subreddit's rules", http.MethodGet, path+"/rules", nil, nil)
		if err != nil {
			return nil, err
		}
		return redditItems(redditObjects(answer["rules"])), nil
	}
	answer, err := call.object("read the subreddit", http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	return redditOne(mapValue(answer["data"])), nil
}

func (call *redditCall) listSubreddits() ([]workflow.Item, error) {
	if outlookTruthy(call.ir.Parameters["trending"]) {
		answer, err := call.object("list the trending subreddits", http.MethodGet, "/api/trending_subreddits", nil, nil)
		if err != nil {
			return nil, err
		}
		names, _ := answer["subreddit_names"].([]any)
		items := make([]workflow.Item, 0, len(names))
		for _, name := range names {
			if text := textValue(name, ""); text != "" {
				items = append(items, workflow.Item{JSON: map[string]any{"name": text}})
			}
		}
		return items, nil
	}
	limit, err := outlookLimit(call.ir)
	if err != nil {
		return nil, err
	}
	path, query := "/subreddits/popular", url.Values{}
	if keyword := strings.TrimSpace(textValue(mapValue(call.ir.Parameters["filters"])["keyword"], "")); keyword != "" {
		path = "/subreddits/search"
		query.Set("q", keyword)
	}
	entries, err := call.listing("list the subreddits", path, query, limit)
	if err != nil {
		return nil, err
	}
	return redditItems(entries), nil
}

func (call *redditCall) getUser() ([]workflow.Item, error) {
	username, err := call.username()
	if err != nil {
		return nil, err
	}
	details, err := call.choice(call.ir.Parameters, "details", "about", RedditResourceUser)
	if err != nil {
		return nil, err
	}
	path := "/user/" + url.PathEscape(username) + "/" + details
	if details == "about" {
		answer, err := call.object("read the user", http.MethodGet, path, nil, nil)
		if err != nil {
			return nil, err
		}
		return redditOne(mapValue(answer["data"])), nil
	}
	limit, err := outlookLimit(call.ir)
	if err != nil {
		return nil, err
	}
	entries, err := call.listing("list the user's "+details, path, nil, limit)
	if err != nil {
		return nil, err
	}
	return redditItems(entries), nil
}
