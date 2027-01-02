package nodes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// wordPressAPIPath is where the REST API's core routes live under the
	// address WordPress is installed at.
	wordPressAPIPath = "/wp-json/wp/v2"
	// wordPressPageSize is how many a listing asks for at a time: WordPress's
	// own ceiling for per_page.
	wordPressPageSize = 100
	// wordPressMaxPages bounds a Return All listing, so a site that keeps
	// answering full pages cannot hold a run forever.
	wordPressMaxPages = 1000
)

// WordPressExecutor runs the WordPress node. Every request goes through the
// instance's egress policy, to the host the credential's site URL names.
type WordPressExecutor struct {
	policy safehttp.Policy
	// client follows a read's redirects within the policy and the
	// credential's scope. stopping never follows one: it is the same client,
	// on the same policy-checked transport, with the redirect handed back.
	client   *http.Client
	stopping *http.Client
}

// NewWordPressExecutor builds the WordPress node over the egress policy.
func NewWordPressExecutor(policy safehttp.Policy) *WordPressExecutor {
	client := safehttp.NewClient(policy)
	stopping := *client
	stopping.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &WordPressExecutor{policy: policy, client: client, stopping: &stopping}
}

// wordPressSite is one site as an item's requests see it: where its REST API
// is, and the credential that signs every request to it.
type wordPressSite struct {
	api        *url.URL
	credential engine.Credential
	// secrets are the forms the application password could take in an
	// answer, removed from any error text before it is returned.
	secrets []string
}

func (executor *WordPressExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		answers, err := executor.runItem(ctx, resolved, request)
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

// runItem performs one item's operation and returns what WordPress answered,
// one object per post or page.
func (executor *WordPressExecutor) runItem(ctx context.Context, ir workflow.IRNode, request engine.Request) ([]map[string]any, error) {
	authentication := strings.TrimSpace(textValue(ir.Parameters["authType"], WordPressBasicAuth))
	resource := strings.TrimSpace(textValue(ir.Parameters["resource"], WordPressResourcePost))
	operation := strings.TrimSpace(textValue(ir.Parameters["operation"], WordPressOperationCreate))
	if authentication != WordPressBasicAuth {
		return nil, fmt.Errorf("node %q: authentication %q is not supported: this node signs in with an application password (basicAuth)", ir.Name, authentication)
	}
	if !WordPressSupports(authentication, resource, operation) {
		return nil, unsupportedChatOperation(ir, "WordPress", resource, operation)
	}
	site, err := executor.site(ctx, ir, request)
	if err != nil {
		return nil, err
	}
	collection := "/posts"
	if resource == WordPressResourcePage {
		collection = "/pages"
	}

	switch operation {
	case WordPressOperationCreate:
		title := textValue(ir.Parameters["title"], "")
		if strings.TrimSpace(title) == "" {
			return nil, fmt.Errorf("node %q: the title is empty, and a %s cannot be created without one", ir.Name, resource)
		}
		body, err := wordPressBody(ir, resource, mapValue(ir.Parameters["additionalFields"]), false)
		if err != nil {
			return nil, err
		}
		body["title"] = title
		answer, err := executor.object(ctx, ir, request, site, http.MethodPost, collection, nil, body, resource, "creating a "+resource)
		return wordPressOne(answer), err
	case WordPressOperationUpdate:
		id, err := wordPressObjectID(ir, resource)
		if err != nil {
			return nil, err
		}
		body, err := wordPressBody(ir, resource, mapValue(ir.Parameters["updateFields"]), true)
		if err != nil {
			return nil, err
		}
		answer, err := executor.object(ctx, ir, request, site, http.MethodPost, collection+"/"+id, nil, body, resource, "updating "+resource+" "+id)
		return wordPressOne(answer), err
	case WordPressOperationGet:
		id, err := wordPressObjectID(ir, resource)
		if err != nil {
			return nil, err
		}
		options := mapValue(ir.Parameters["options"])
		query := url.Values{}
		wordPressSetText(query, "password", options["password"])
		wordPressSetText(query, "context", options["context"])
		answer, err := executor.object(ctx, ir, request, site, http.MethodGet, collection+"/"+id, query, nil, resource, "getting "+resource+" "+id)
		return wordPressOne(answer), err
	case WordPressOperationDelete:
		id, err := wordPressObjectID(ir, resource)
		if err != nil {
			return nil, err
		}
		query := url.Values{}
		if wordPressTruthy(mapValue(ir.Parameters["options"])["force"]) {
			query.Set("force", "true")
		}
		answer, err := executor.object(ctx, ir, request, site, http.MethodDelete, collection+"/"+id, query, nil, resource, "deleting "+resource+" "+id)
		return wordPressOne(answer), err
	default:
		return executor.list(ctx, ir, request, site, resource, collection)
	}
}

func wordPressOne(answer map[string]any) []map[string]any {
	if answer == nil {
		return nil
	}
	return []map[string]any{answer}
}

// site resolves the node's credential and the REST API address its site URL
// names.
func (executor *WordPressExecutor) site(ctx context.Context, ir workflow.IRNode, request engine.Request) (wordPressSite, error) {
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, WordPressCredentialType)
	if err != nil {
		return wordPressSite{}, err
	}
	if !found {
		return wordPressSite{}, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, WordPressCredentialType)
	}
	if err := credential.CheckType(WordPressCredentialType); err != nil {
		return wordPressSite{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	api, err := wordPressAPIBase(credential.Fields["url"])
	if err != nil {
		return wordPressSite{}, fmt.Errorf("node %q: the WordPress credential's site URL %w", ir.Name, err)
	}
	site := wordPressSite{api: api, credential: credential}
	if password := credential.Fields["password"]; password != "" {
		pair := credential.Fields["username"] + ":" + password
		site.secrets = []string{password, pair, base64.StdEncoding.EncodeToString([]byte(pair))}
		// An application password is shown with spaces and accepted without
		// them, so either form could come back.
		if compact := strings.ReplaceAll(password, " ", ""); compact != password && compact != "" {
			site.secrets = append(site.secrets, compact)
		}
	}
	return site, nil
}

// wordPressAPIBase turns the site URL into the REST API's address. The site
// may live in a subdirectory, and a trailing slash is the same site.
func wordPressAPIBase(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("is not a URL")
	}
	switch {
	case parsed.Scheme != "http" && parsed.Scheme != "https":
		return nil, errors.New("must start with https:// (or http://)")
	case parsed.Host == "":
		return nil, errors.New("has no host")
	case parsed.User != nil:
		return nil, errors.New("must not carry a user name or password: put those in the credential's own fields")
	case parsed.RawQuery != "" || parsed.Fragment != "":
		return nil, errors.New("must be the address WordPress is installed at, with no query or fragment")
	case parsed.Scheme == "http" && !wordPressLoopback(parsed.Hostname()):
		// Basic auth puts the application password on every request, so over
		// plain HTTP it crosses the network readable by anyone on the path.
		return nil, errors.New("must start with https://: over http:// the application password would cross the network unencrypted (http:// is accepted only for a site on this machine, such as localhost)")
	}
	base := *parsed
	base.Path = strings.TrimRight(parsed.Path, "/") + wordPressAPIPath
	base.RawPath = ""
	return &base, nil
}

// wordPressLoopback reports a host that never leaves this machine: localhost,
// a name under .localhost, or a loopback address.
func wordPressLoopback(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// wordPressObjectID reads the ID of the post or page an operation acts on.
// WordPress numbers them, so anything but a whole number is refused before it
// can become part of a request path.
func wordPressObjectID(ir workflow.IRNode, resource string) (string, error) {
	key := wordPressIDKey(resource)
	value, present, err := wordPressInteger(ir.Parameters[key])
	if err != nil || !present || value < 1 {
		return "", fmt.Errorf("node %q: %s must be the %s's numeric ID, got %s", ir.Name, key, resource, wordPressShow(ir.Parameters[key]))
	}
	return strconv.FormatInt(value, 10), nil
}

// wordPressShow renders a parameter for an error message.
func wordPressShow(value any) string {
	text := strings.TrimSpace(textValue(value, ""))
	if text == "" {
		return "nothing"
	}
	if cut := truncateUTF8(text, 60); cut != text {
		text = cut + "…"
	}
	return strconv.Quote(text)
}

// wordPressTruthy is n8n's test for whether a field was given: empty text,
// zero, false and an empty list are not sent.
func wordPressTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	case bool:
		return typed
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case json.Number:
		parsed, err := typed.Float64()
		return err != nil || parsed != 0
	case []any:
		return len(typed) > 0
	case []string:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}
	return true
}

// wordPressInteger reads a whole number written as a number or as text.
// present is false for a value that is not given at all.
func wordPressInteger(value any) (number int64, present bool, err error) {
	switch typed := value.(type) {
	case nil:
		return 0, false, nil
	case float64:
		if typed != math.Trunc(typed) || math.Abs(typed) > 1<<53 {
			return 0, true, errors.New("not a whole number")
		}
		return int64(typed), true, nil
	case int:
		return int64(typed), true, nil
	case int64:
		return typed, true, nil
	case json.Number:
		parsed, err := strconv.ParseInt(typed.String(), 10, 64)
		return parsed, true, err
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return 0, false, nil
		}
		parsed, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return 0, true, errors.New("not a whole number")
		}
		return parsed, true, nil
	}
	return 0, true, errors.New("not a whole number")
}

// wordPressIDList reads term or user IDs: a list, or text with the IDs
// separated by commas, as an expression is apt to give them.
func wordPressIDList(value any) ([]int64, error) {
	var entries []any
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case []any:
		entries = typed
	case []string:
		for _, entry := range typed {
			entries = append(entries, entry)
		}
	case string:
		for _, part := range strings.Split(typed, ",") {
			entries = append(entries, part)
		}
	default:
		entries = []any{typed}
	}
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		id, present, err := wordPressInteger(entry)
		if err != nil || (present && id < 1) {
			return nil, fmt.Errorf("%s is not an ID", wordPressShow(entry))
		}
		if present {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// wordPressBody builds what a create or an update sends from n8n's field
// collection, under the REST API's own names. A field is sent only when it
// holds something, as n8n's node does.
func wordPressBody(ir workflow.IRNode, resource string, fields map[string]any, update bool) (map[string]any, error) {
	body := map[string]any{}
	text := map[string]string{"content": "content", "slug": "slug", "password": "password", "status": "status",
		"commentStatus": "comment_status", "pingStatus": "ping_status"}
	integers := map[string]string{"authorId": "author"}
	templateKey := "postTemplate"
	if update {
		text["title"] = "title"
	}
	if resource == WordPressResourcePost {
		text["format"] = "format"
		text["date"] = "date"
	} else {
		integers["parent"] = "parent"
		integers["menuOrder"] = "menu_order"
		integers["featuredMediaId"] = "featured_media"
		templateKey = "pageTemplate"
	}
	for key, name := range text {
		if value := fields[key]; wordPressTruthy(value) {
			body[name] = textValue(value, "")
		}
	}
	for key, name := range integers {
		value := fields[key]
		if !wordPressTruthy(value) {
			continue
		}
		number, present, err := wordPressInteger(value)
		if err != nil {
			return nil, fmt.Errorf("node %q: %s must be a whole number, got %s", ir.Name, key, wordPressShow(value))
		}
		// An author, a parent page and a featured image are named by ID, and
		// WordPress numbers from 1. A menu order is a position, and may be
		// zero or below.
		if present && number < 1 && key != "menuOrder" {
			return nil, fmt.Errorf("node %q: %s must be an ID, a whole number of at least 1, got %s", ir.Name, key, wordPressShow(value))
		}
		if present {
			body[name] = number
		}
	}
	if resource == WordPressResourcePost {
		if wordPressTruthy(fields["sticky"]) {
			sticky, isBool := fields["sticky"].(bool)
			if !isBool {
				sticky = strings.EqualFold(strings.TrimSpace(textValue(fields["sticky"], "")), "true")
			}
			if sticky {
				body["sticky"] = true
			}
		}
		for _, key := range []string{"categories", "tags"} {
			if !wordPressTruthy(fields[key]) {
				continue
			}
			ids, err := wordPressIDList(fields[key])
			if err != nil {
				return nil, fmt.Errorf("node %q: %s must be IDs: %w", ir.Name, key, err)
			}
			if len(ids) > 0 {
				body[key] = ids
			}
		}
	}
	// The template is sent whenever its collection is there, even empty, as
	// n8n's node sends it: an empty template is WordPress's way back to the
	// theme's default. The switch beside it only chose how the editor asked.
	if chosen, isMap := fields[templateKey].(map[string]any); isMap {
		body["template"] = textValue(mapValue(chosen["values"])["template"], "")
	}
	return body, nil
}

// wordPressSetText puts an option on the query when it holds something.
func wordPressSetText(query url.Values, name string, value any) {
	if wordPressTruthy(value) {
		query.Set(name, textValue(value, ""))
	}
}

// wordPressSetIDs puts a list of IDs on the query, comma-separated, which the
// REST API reads as the list.
func wordPressSetIDs(ir workflow.IRNode, query url.Values, name, key string, value any) error {
	if !wordPressTruthy(value) {
		return nil
	}
	ids, err := wordPressIDList(value)
	if err != nil {
		return fmt.Errorf("node %q: options.%s must be IDs: %w", ir.Name, key, err)
	}
	if len(ids) == 0 {
		return nil
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	query.Set(name, strings.Join(parts, ","))
	return nil
}

// list reads posts or pages, a page of results at a time, and returns each as
// one object.
func (executor *WordPressExecutor) list(ctx context.Context, ir workflow.IRNode, request engine.Request, site wordPressSite, resource, collection string) ([]map[string]any, error) {
	options := mapValue(ir.Parameters["options"])
	query := url.Values{}
	for key, name := range map[string]string{"context": "context", "orderBy": "orderby", "order": "order", "search": "search",
		"before": "before", "after": "after", "status": "status"} {
		wordPressSetText(query, name, options[key])
	}
	ids := map[string]string{"author": "author"}
	if resource == WordPressResourcePost {
		ids["categories"] = "categories"
		ids["excludedCategories"] = "categories_exclude"
		ids["tags"] = "tags"
		ids["excludedTags"] = "tags_exclude"
		if wordPressTruthy(options["sticky"]) {
			query.Set("sticky", "true")
		}
	} else {
		for key, name := range map[string]string{"parent": "parent", "menuOrder": "menu_order"} {
			if !wordPressTruthy(options[key]) {
				continue
			}
			number, _, err := wordPressInteger(options[key])
			if err != nil {
				return nil, fmt.Errorf("node %q: options.%s must be a whole number, got %s", ir.Name, key, wordPressShow(options[key]))
			}
			if key == "parent" && number < 1 {
				return nil, fmt.Errorf("node %q: options.parent must be a page ID, a whole number of at least 1, got %s", ir.Name, wordPressShow(options[key]))
			}
			query.Set(name, strconv.FormatInt(number, 10))
		}
	}
	for key, name := range ids {
		if err := wordPressSetIDs(ir, query, name, key, options[key]); err != nil {
			return nil, err
		}
	}

	returnAll := wordPressTruthy(ir.Parameters["returnAll"])
	if text, isText := ir.Parameters["returnAll"].(string); isText {
		returnAll = strings.EqualFold(strings.TrimSpace(text), "true")
	}
	limit := int64(0)
	pageSize := int64(wordPressPageSize)
	first := int64(1)
	if !returnAll {
		value, present, err := wordPressInteger(ir.Parameters["limit"])
		switch {
		case !present:
			value = 5
		case err != nil || value < 1:
			return nil, fmt.Errorf("node %q: limit must be a whole number of at least 1, got %s", ir.Name, wordPressShow(ir.Parameters["limit"]))
		}
		limit = value
		pageSize = min(limit, wordPressPageSize)
		if resource == WordPressResourcePage && wordPressTruthy(options["page"]) {
			start, _, err := wordPressInteger(options["page"])
			if err != nil || start < 1 {
				return nil, fmt.Errorf("node %q: options.page must be a whole number of at least 1, got %s", ir.Name, wordPressShow(options["page"]))
			}
			first = start
		}
	}
	query.Set("per_page", strconv.FormatInt(pageSize, 10))

	collected := make([]map[string]any, 0)
	for page := first; ; page++ {
		if page-first >= wordPressMaxPages {
			return nil, fmt.Errorf("node %q: the site has more than %d %ss to list; narrow the listing with its options", ir.Name, wordPressMaxPages*wordPressPageSize, resource)
		}
		query.Set("page", strconv.FormatInt(page, 10))
		contents, response, err := executor.call(ctx, ir, request, site, http.MethodGet, collection, query, nil)
		if err != nil {
			return nil, err
		}
		if response.StatusCode >= 300 {
			// Past the last page WordPress answers 400. Without a page count to
			// say where the last one was, that answer is the end of the list.
			if page > first && response.StatusCode == http.StatusBadRequest && strings.Contains(string(contents), "invalid_page_number") {
				break
			}
			return nil, executor.statusError(ir, request, site, "listing "+resource+"s", response, contents)
		}
		var batch []map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(contents), &batch); err != nil {
			return nil, executor.notJSON(ir, "a list of "+resource+"s")
		}
		for _, entry := range batch {
			if entry == nil {
				continue
			}
			collected = append(collected, entry)
			if !returnAll && int64(len(collected)) >= limit {
				return collected, nil
			}
		}
		// The page count comes first: WordPress leaves an entry the account may
		// not read out of its page, so a short page need not be the last.
		if total, err := strconv.ParseInt(strings.TrimSpace(response.Header.Get("X-WP-TotalPages")), 10, 64); err == nil {
			if page >= total {
				break
			}
		} else if int64(len(batch)) < pageSize {
			break
		}
	}
	return collected, nil
}

// object performs a request whose answer is one object.
func (executor *WordPressExecutor) object(ctx context.Context, ir workflow.IRNode, request engine.Request, site wordPressSite, method, path string, query url.Values, body any, resource, action string) (map[string]any, error) {
	contents, response, err := executor.call(ctx, ir, request, site, method, path, query, body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		return nil, executor.statusError(ir, request, site, action, response, contents)
	}
	var answer map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(contents), &answer); err != nil || answer == nil {
		return nil, executor.notJSON(ir, "a "+resource)
	}
	return answer, nil
}

// notJSON explains an answer that is not the REST API's JSON: most often the
// site URL is not where WordPress is installed, or its REST API is turned
// off, and the site answered with a web page.
func (executor *WordPressExecutor) notJSON(ir workflow.IRNode, want string) error {
	return fmt.Errorf("node %q: WordPress did not answer with %s in JSON; check that the credential's site URL is the address WordPress is installed at and that its REST API is enabled", ir.Name, want)
}

// call sends one request to the site's REST API, signed with the credential
// and admitted by the egress policy, and returns the answer.
func (executor *WordPressExecutor) call(ctx context.Context, ir workflow.IRNode, request engine.Request, site wordPressSite, method, path string, query url.Values, body any) ([]byte, *http.Response, error) {
	target := *site.api
	target.Path = site.api.Path + path
	target.RawPath = ""
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	if err := executor.policy.CheckURL(&target); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: the WordPress request could not be encoded: %w", ir.Name, err)
		}
		payload = bytes.NewReader(encoded)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the WordPress request could not be built", ir.Name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	if body != nil {
		httpRequest.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if method != http.MethodGet && method != http.MethodHead {
		// A page cache in front of WordPress can answer a write with a stored
		// read of the same address, which would report a post as created when
		// nothing was. Asking past the cache keeps writes honest.
		httpRequest.Header.Set("Cache-Control", "no-cache")
	}
	// The host check and redirect bound come before the password is placed.
	if err := site.credential.ScopeRequest(httpRequest); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := credentials.Apply(httpRequest, site.credential.Type, site.credential.Fields); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// A read may follow the site's redirects. A write may not: Go repeats a
	// POST or a DELETE answered 301 or 302 as a GET, which reads the post and
	// reports the update or the delete as done when nothing changed.
	client := executor.client
	writes := method != http.MethodGet && method != http.MethodHead
	if writes {
		client = executor.stopping
	}
	response, err := awaiting.Do(client, httpRequest)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the WordPress site could not be reached: %w", ir.Name, safehttp.RedactError(err))
	}
	contents, truncated, err := executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: read the WordPress answer: %w", ir.Name, err)
	}
	if truncated {
		return nil, response, fmt.Errorf("node %q: the WordPress answer exceeds the configured size limit", ir.Name)
	}
	if writes && response.StatusCode >= 300 && response.StatusCode < 400 {
		if location := response.Header.Get("Location"); location != "" {
			return nil, response, executor.redirected(ir, request, site, method, httpRequest.URL, response.StatusCode, location)
		}
	}
	return contents, response, nil
}

// redirected explains a write the site answered with a redirect, which is
// not followed. Most often the site URL names the host without the www the
// site moved to, or the wrong directory, so the message names where
// the site pointed and, when that is the REST API, the site URL to set. The
// query, the fragment and any user name are left out of what it shows, and
// the application password is scrubbed from the rest.
func (executor *WordPressExecutor) redirected(ir workflow.IRNode, request engine.Request, site wordPressSite, method string, from *url.URL, status int, location string) error {
	message := fmt.Sprintf("node %q: WordPress answered %s with %d, a redirect; the request was not sent again to the new address, because following a redirect can turn a write into a read that changes nothing", ir.Name, method, status)
	target, err := from.Parse(strings.TrimSpace(location))
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return errors.New(message + "; the site pointed to an address that could not be read")
	}
	shown := url.URL{Scheme: target.Scheme, Host: target.Host, Path: target.Path}
	message += "; the site pointed to " + shown.String()
	if index := strings.Index(target.Path, "/wp-json/"); index >= 0 {
		suggestion := url.URL{Scheme: target.Scheme, Host: target.Host, Path: target.Path[:index]}
		message += ": set the WordPress credential's site URL to " + suggestion.String()
	} else {
		message += ": set the WordPress credential's site URL to the address WordPress answers at"
	}
	return errors.New(site.scrub(request.Scrub(message)))
}

// statusError describes a refused request by WordPress's own code and
// message when it gave them, and by a scrubbed piece of the answer when it
// did not. The application password never appears in it.
func (executor *WordPressExecutor) statusError(ir workflow.IRNode, request engine.Request, site wordPressSite, action string, response *http.Response, contents []byte) error {
	var refusal struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	detail := ""
	if json.Unmarshal(bytes.TrimSpace(contents), &refusal) == nil && (refusal.Code != "" || refusal.Message != "") {
		detail = strings.TrimSpace(refusal.Message)
		if refusal.Code != "" {
			detail = strings.TrimSpace(detail + " (" + refusal.Code + ")")
		}
	} else {
		detail = strings.Join(strings.Fields(string(contents)), " ")
	}
	detail = site.scrub(request.Scrub(detail))
	if cut := truncateUTF8(detail, 300); cut != detail {
		detail = cut + "…"
	}
	message := fmt.Sprintf("node %q: WordPress answered %d to %s", ir.Name, response.StatusCode, action)
	if response.StatusCode == http.StatusUnauthorized && detail == "" {
		detail = "check the credential's username and application password"
	}
	if detail != "" {
		message += ": " + detail
	}
	return errors.New(message)
}

// scrub removes every form of the application password from text.
func (site wordPressSite) scrub(text string) string {
	for _, secret := range site.secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}
