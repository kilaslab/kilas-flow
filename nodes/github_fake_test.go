package nodes_test

// An in-process GitHub: a REST API stand-in that checks the token header,
// keeps a repository's files on branches with blob SHAs, pages its listings
// with a Link header as GitHub does, answers writes the way GitHub's
// endpoints do and refuses with GitHub's error shape.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const ghToken = "ghp_TESTTOKEN0123456789"

// ghCall is one request the stand-in received.
type ghCall struct {
	Method     string
	Path       string
	Query      url.Values
	Auth       string
	Accept     string
	APIVersion string
	Body       map[string]any
}

type ghFile struct {
	content []byte
	sha     string
}

// fakeGitHub is GitHub's REST API under prefix: "" for api.github.com's
// shape, "/api/v3" for GitHub Enterprise Server's.
type fakeGitHub struct {
	*httptest.Server
	prefix string

	mu    sync.Mutex
	calls []ghCall
	// files holds octo/hello's files by branch, then path.
	files map[string]map[string]*ghFile
	shas  int
	// empty makes octo/hello a repository with no commits.
	empty bool
	// inlineLimit is the size above which a file's content is not inline,
	// as GitHub leaves out a file over 1 MB.
	inlineLimit int
	// lists holds how many entries each listing route has.
	lists map[string]int
	// override answers a request instead of the stand-in when it returns
	// true.
	override func(w http.ResponseWriter, r *http.Request, call ghCall) bool
}

func newFakeGitHub(t *testing.T, prefix string) *fakeGitHub {
	t.Helper()
	fake := &fakeGitHub{prefix: prefix, files: map[string]map[string]*ghFile{"main": {}}, inlineLimit: 1 << 20, lists: map[string]int{}}
	fake.Server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.Close)
	return fake
}

func (fake *fakeGitHub) put(branch, path string, content string) string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.putLocked(branch, path, []byte(content))
}

func (fake *fakeGitHub) putLocked(branch, path string, content []byte) string {
	if fake.files[branch] == nil {
		fake.files[branch] = map[string]*ghFile{}
	}
	fake.shas++
	sha := fmt.Sprintf("sha%04d", fake.shas)
	fake.files[branch][path] = &ghFile{content: content, sha: sha}
	return sha
}

func (fake *fakeGitHub) file(branch, path string) *ghFile {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.files[branch][path]
}

func (fake *fakeGitHub) received() []ghCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]ghCall(nil), fake.calls...)
}

// policy is the default egress policy with the stand-in granted, never
// allow_private_networks.
func (fake *fakeGitHub) policy(t *testing.T, others ...string) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = append([]string{strings.TrimPrefix(fake.URL, "http://")}, others...)
	return policy
}

func (fake *fakeGitHub) server() string { return fake.URL + fake.prefix }

func ghRefuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message, "documentation_url": "https://docs.github.com/rest"})
}

func ghAnswer(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (fake *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	call := ghCall{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Auth: r.Header.Get("Authorization"),
		Accept: r.Header.Get("Accept"), APIVersion: r.Header.Get("X-GitHub-Api-Version"),
	}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		_ = json.Unmarshal(raw, &call.Body)
	}
	fake.mu.Lock()
	fake.calls = append(fake.calls, call)
	fake.mu.Unlock()

	if fake.override != nil && fake.override(w, r, call) {
		return
	}
	if call.Auth != "token "+ghToken {
		ghRefuse(w, http.StatusUnauthorized, "Bad credentials")
		return
	}
	route, found := strings.CutPrefix(call.Path, fake.prefix+"/")
	if !found {
		ghRefuse(w, http.StatusNotFound, "Not Found")
		return
	}
	parts := strings.Split(route, "/")

	switch {
	case len(parts) >= 3 && parts[0] == "users" && parts[2] == "repos" && r.Method == http.MethodGet,
		len(parts) >= 3 && parts[0] == "orgs" && parts[2] == "repos" && r.Method == http.MethodGet:
		fake.list(w, r, route)
		return
	case len(parts) == 3 && parts[0] == "orgs" && parts[2] == "invitations" && r.Method == http.MethodPost:
		ghAnswer(w, http.StatusCreated, map[string]any{"id": 7.0, "email": call.Body["email"], "role": "direct_member"})
		return
	}
	if len(parts) < 3 || parts[0] != "repos" || parts[1] != "octo" || parts[2] != "hello" {
		ghRefuse(w, http.StatusNotFound, "Not Found")
		return
	}
	rest := parts[3:]
	switch {
	case len(rest) == 0 && r.Method == http.MethodGet:
		ghAnswer(w, http.StatusOK, map[string]any{"id": 1.0, "full_name": "octo/hello"})
	case len(rest) >= 1 && rest[0] == "contents":
		fake.contents(w, r, call, strings.Join(rest[1:], "/"))
	case len(rest) == 1 && rest[0] == "license" && r.Method == http.MethodGet:
		ghAnswer(w, http.StatusOK, map[string]any{"license": map[string]any{"spdx_id": "Apache-2.0"}})
	case len(rest) == 2 && rest[0] == "community" && rest[1] == "profile" && r.Method == http.MethodGet:
		ghAnswer(w, http.StatusOK, map[string]any{"health_percentage": 80.0})
	case len(rest) == 3 && rest[0] == "traffic" && rest[1] == "popular" && r.Method == http.MethodGet:
		ghAnswer(w, http.StatusOK, []any{map[string]any{"path": "/octo/hello", "count": 3.0}, map[string]any{"path": "/octo/hello/issues", "count": 1.0}})
	case len(rest) == 1 && (rest[0] == "issues" || rest[0] == "pulls" || rest[0] == "releases") && r.Method == http.MethodGet:
		fake.list(w, r, route)
	case len(rest) == 3 && rest[0] == "pulls" && rest[2] == "reviews" && r.Method == http.MethodGet:
		fake.list(w, r, route)
	case len(rest) == 3 && rest[0] == "issues" && rest[2] == "lock" && r.Method == http.MethodPut:
		w.WriteHeader(http.StatusNoContent)
	case len(rest) == 2 && rest[0] == "releases" && r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet:
		id, _ := strconv.Atoi(rest[len(rest)-1])
		ghAnswer(w, http.StatusOK, map[string]any{"id": float64(id), "route": route})
	default:
		// A write: answered with what it sent and an id.
		answer := map[string]any{"id": 42.0, "route": route}
		for key, value := range call.Body {
			answer[key] = value
		}
		status := http.StatusOK
		if r.Method == http.MethodPost {
			status = http.StatusCreated
		}
		ghAnswer(w, status, answer)
	}
}

// list answers one page of a listing as GitHub does: per_page and page in
// the query, and a Link header naming the next and last pages.
func (fake *fakeGitHub) list(w http.ResponseWriter, r *http.Request, route string) {
	fake.mu.Lock()
	total := fake.lists[route]
	fake.mu.Unlock()
	perPage, err := strconv.Atoi(r.URL.Query().Get("per_page"))
	if err != nil || perPage < 1 || perPage > 100 {
		perPage = 30
	}
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		page, _ = strconv.Atoi(raw)
	}
	start := min((page-1)*perPage, total)
	end := min(start+perPage, total)
	entries := make([]any, 0, end-start)
	for index := start; index < end; index++ {
		entries = append(entries, map[string]any{"id": float64(index + 1)})
	}
	pages := (total + perPage - 1) / perPage
	link := func(page int, rel string) string {
		query := r.URL.Query()
		query.Set("page", strconv.Itoa(page))
		target := url.URL{Scheme: "http", Host: r.Host, Path: r.URL.Path, RawQuery: query.Encode()}
		return fmt.Sprintf(`<%s>; rel="%s"`, target.String(), rel)
	}
	var links []string
	if page < pages {
		links = append(links, link(page+1, "next"), link(pages, "last"))
	}
	if page > 1 {
		links = append(links, link(1, "first"), link(page-1, "prev"))
	}
	if len(links) > 0 {
		w.Header().Set("Link", strings.Join(links, ", "))
	}
	ghAnswer(w, http.StatusOK, entries)
}

func (fake *fakeGitHub) entry(path string, file *ghFile, withContent bool) map[string]any {
	answer := map[string]any{
		"type": "file", "name": path[strings.LastIndex(path, "/")+1:], "path": path, "sha": file.sha, "size": float64(len(file.content)),
	}
	if withContent {
		if len(file.content) > fake.inlineLimit {
			answer["content"], answer["encoding"] = "", "none"
		} else {
			// GitHub wraps the base64 at 60 columns.
			encoded := base64.StdEncoding.EncodeToString(file.content)
			var wrapped strings.Builder
			for len(encoded) > 60 {
				wrapped.WriteString(encoded[:60] + "\n")
				encoded = encoded[60:]
			}
			wrapped.WriteString(encoded + "\n")
			answer["content"], answer["encoding"] = wrapped.String(), "base64"
		}
	}
	return answer
}

func (fake *fakeGitHub) contents(w http.ResponseWriter, r *http.Request, call ghCall, path string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	branch := "main"
	if ref := call.Query.Get("ref"); ref != "" {
		branch = ref
	}
	if text, _ := call.Body["branch"].(string); text != "" {
		branch = text
	}
	files, branchExists := fake.files[branch]
	if fake.empty && r.Method != http.MethodPut {
		ghRefuse(w, http.StatusNotFound, "This repository is empty.")
		return
	}
	if !branchExists {
		ghRefuse(w, http.StatusNotFound, "No commit found for the ref "+branch)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if file := files[path]; file != nil {
			if strings.Contains(call.Accept, "raw") {
				w.Header().Set("Content-Type", "application/vnd.github.raw")
				_, _ = w.Write(file.content)
				return
			}
			ghAnswer(w, http.StatusOK, fake.entry(path, file, true))
			return
		}
		var entries []map[string]any
		prefix := path
		if prefix != "" {
			prefix += "/"
		}
		seen := map[string]bool{}
		for name, file := range files {
			rest, inside := strings.CutPrefix(name, prefix)
			if !inside {
				continue
			}
			if child, _, nested := strings.Cut(rest, "/"); nested {
				if !seen[child] {
					seen[child] = true
					entries = append(entries, map[string]any{"type": "dir", "name": child, "path": prefix + child})
				}
				continue
			}
			entries = append(entries, fake.entry(name, file, false))
		}
		if len(entries) == 0 {
			ghRefuse(w, http.StatusNotFound, "Not Found")
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i]["path"].(string) < entries[j]["path"].(string) })
		ghAnswer(w, http.StatusOK, entries)
	case http.MethodPut:
		sha, _ := call.Body["sha"].(string)
		current := files[path]
		switch {
		case current != nil && sha == "":
			ghRefuse(w, http.StatusUnprocessableEntity, "Invalid request.\n\n\"sha\" wasn't supplied.")
			return
		case current != nil && sha != current.sha:
			ghRefuse(w, http.StatusConflict, fmt.Sprintf("%s does not match %s", path, sha))
			return
		case current == nil && sha != "":
			ghRefuse(w, http.StatusNotFound, "Not Found")
			return
		}
		content, err := base64.StdEncoding.DecodeString(fmt.Sprint(call.Body["content"]))
		if err != nil {
			ghRefuse(w, http.StatusUnprocessableEntity, "content is not valid Base64")
			return
		}
		newSHA := fake.putLocked(branch, path, content)
		status := http.StatusOK
		if current == nil {
			status = http.StatusCreated
		}
		ghAnswer(w, status, map[string]any{
			"content": map[string]any{"path": path, "sha": newSHA},
			"commit":  map[string]any{"sha": "commit-" + newSHA, "message": call.Body["message"]},
		})
	case http.MethodDelete:
		sha, _ := call.Body["sha"].(string)
		current := files[path]
		switch {
		case current == nil:
			ghRefuse(w, http.StatusNotFound, "Not Found")
		case sha != current.sha:
			ghRefuse(w, http.StatusConflict, fmt.Sprintf("%s does not match %s", path, sha))
		default:
			delete(files, path)
			ghAnswer(w, http.StatusOK, map[string]any{"content": nil, "commit": map[string]any{"message": call.Body["message"]}})
		}
	default:
		ghRefuse(w, http.StatusNotFound, "Not Found")
	}
}

// ghCredentials resolves "gh" to a GitHub credential for the server given,
// with no domains of its own: the scope comes from the server field.
func ghCredentials(server string) chatCredentials {
	return chatCredentials{"gh": {Name: "GitHub", Type: nodes.GitHubCredentialType, Fields: map[string]string{
		"server": server, "user": "octo", "accessToken": ghToken,
	}}}
}

func ghIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "gh", Name: "GitHub", Type: nodes.GitHubNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.GitHubCredentialType: "gh"},
	}
}

// ghRepo is the locator pair for octo/hello, by name.
func ghRepo(parameters map[string]any) map[string]any {
	if _, set := parameters["owner"]; !set {
		parameters["owner"] = map[string]any{"__rl": true, "mode": "name", "value": "octo"}
	}
	if _, set := parameters["repository"]; !set {
		parameters["repository"] = map[string]any{"__rl": true, "mode": "name", "value": "hello"}
	}
	return parameters
}

type ghRun struct {
	request engine.Request
	input   workflow.NodeInput
	policy  *safehttp.Policy
}

func runGitHub(t *testing.T, fake *fakeGitHub, parameters map[string]any, options ...func(*ghRun)) ([]workflow.Item, error) {
	t.Helper()
	run := ghRun{request: engine.Request{Credentials: ghCredentials(fake.server())}, input: oneItem()}
	for _, option := range options {
		option(&run)
	}
	policy := fake.policy(t)
	if run.policy != nil {
		policy = *run.policy
	}
	output, err := nodes.NewGitHubExecutor(policy).Execute(context.Background(), ghIR(parameters), run.input, run.request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func ghExpr(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}
