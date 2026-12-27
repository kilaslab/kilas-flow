package nodes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// gitHubDefaultServer is the public REST API, which a credential whose
	// server field is empty names.
	gitHubDefaultServer = "https://api.github.com"
	// gitHubPageSize is GitHub's own ceiling for per_page.
	gitHubPageSize = 100
	// gitHubMaxPages bounds a listing, so a repository with a vast history,
	// or a server that keeps linking a next page, cannot hold a run for
	// ever or spend the token's hourly allowance on one node: 10,000 results.
	gitHubMaxPages = 100
	// gitHubMaxUpload bounds a binary file committed in one request. The
	// contents API takes the whole file base64-encoded in a JSON body.
	gitHubMaxUpload = 25 << 20
	// gitHubCopies is how large a file is as base64, which is the one copy a commit has.
	gitHubCopies = 1.4
	// gitHubAPIVersion pins the REST API's shape the node was written
	// against; GitHub keeps a dated version stable.
	gitHubAPIVersion = "2022-11-28"
	gitHubUserAgent  = "KilasFlow-GitHub-Node"
)

// gitHubName is what GitHub allows in a login and a repository name. Anything
// else is refused before it becomes part of a request path.
var gitHubName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// GitHubExecutor runs the GitHub node. Every request goes through the
// instance's egress policy, to the host the credential's server names, and
// the credential's scope is checked before the token is placed.
type GitHubExecutor struct {
	policy safehttp.Policy
	// client follows a read's redirects within the policy and the
	// credential's scope. writing follows only a redirect that keeps the
	// method and body (307 and 308, which GitHub answers a write to a
	// renamed repository with); a 301 or 302 would turn the write into a
	// read and report it done.
	client  *http.Client
	writing *http.Client
}

// NewGitHubExecutor builds the GitHub node over the egress policy.
func NewGitHubExecutor(policy safehttp.Policy) *GitHubExecutor {
	client := safehttp.NewClient(policy)
	writing := *client
	check := client.CheckRedirect
	writing.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if request.Response == nil || (request.Response.StatusCode != http.StatusTemporaryRedirect && request.Response.StatusCode != http.StatusPermanentRedirect) {
			return http.ErrUseLastResponse
		}
		return check(request, via)
	}
	return &GitHubExecutor{policy: policy, client: client, writing: &writing}
}

// gitHubSite is the API one item's requests go to and the credential that
// signs them.
type gitHubSite struct {
	api        *url.URL
	credential engine.Credential
	token      string
}

// gitHubCall is one item's resolved node, with what its requests share.
type gitHubCall struct {
	executor  *GitHubExecutor
	ctx       context.Context
	ir        workflow.IRNode
	request   engine.Request
	site      gitHubSite
	resource  string
	operation string
	// files is the memory of the file that a commit sends.
	files engine.HeldFiles
}

func (executor *GitHubExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		return executor.runItem(ctx, resolved, item, request)
	})
}

func (executor *GitHubExecutor) runItem(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	authentication := strings.TrimSpace(textValue(ir.Parameters["authentication"], GitHubAccessToken))
	if authentication != GitHubAccessToken {
		return nil, fmt.Errorf("node %q: authentication %q is not supported: this node signs in with a personal access token (accessToken) in a githubApi credential", ir.Name, authentication)
	}
	resource := strings.TrimSpace(textValue(ir.Parameters["resource"], GitHubResourceIssue))
	operation := strings.TrimSpace(textValue(ir.Parameters["operation"], GitHubDefaultOperation(resource)))
	if !GitHubSupports(authentication, resource, operation) {
		return nil, unsupportedChatOperation(ir, "GitHub", resource, operation)
	}
	site, err := executor.site(ctx, ir, request)
	if err != nil {
		return nil, err
	}
	call := &gitHubCall{executor: executor, ctx: ctx, ir: ir, request: request, site: site, resource: resource, operation: operation}
	defer call.files.Release(ctx)
	if resource == GitHubResourceFile && operation == "get" && gitHubFlag(ir.Parameters["asBinaryProperty"], true) {
		produced, err := call.fileToBinary(item)
		if err != nil {
			return nil, err
		}
		return []workflow.Item{produced}, nil
	}
	answers, err := call.run(item)
	if err != nil {
		return nil, err
	}
	produced := make([]workflow.Item, 0, len(answers))
	for _, answer := range answers {
		produced = append(produced, workflow.Item{JSON: answer, Paired: item.Paired})
	}
	return produced, nil
}

// site resolves the node's credential and the API address its server names.
func (executor *GitHubExecutor) site(ctx context.Context, ir workflow.IRNode, request engine.Request) (gitHubSite, error) {
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, GitHubCredentialType)
	if err != nil {
		return gitHubSite{}, err
	}
	if !found {
		return gitHubSite{}, fmt.Errorf("node %q: no %s credential is attached to it; attach a GitHub credential holding a personal access token", ir.Name, GitHubCredentialType)
	}
	if err := credential.CheckType(GitHubCredentialType); err != nil {
		return gitHubSite{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	token := strings.TrimSpace(credential.Fields["accessToken"])
	if token == "" {
		return gitHubSite{}, fmt.Errorf("node %q: the GitHub credential has no access token", ir.Name)
	}
	api, err := gitHubAPIBase(credential.Fields["server"])
	if err != nil {
		return gitHubSite{}, fmt.Errorf("node %q: the GitHub credential's server %w", ir.Name, err)
	}
	return gitHubSite{api: api, credential: credential, token: token}, nil
}

// gitHubAPIBase reads the credential's server: the REST API's base URL, which
// is https://api.github.com unless it names a GitHub Enterprise Server's
// (https://github.example.com/api/v3). A trailing slash is the same server.
func gitHubAPIBase(raw string) (*url.URL, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		text = gitHubDefaultServer
	}
	parsed, err := url.Parse(text)
	if err != nil {
		return nil, errors.New("is not a URL")
	}
	switch {
	case parsed.Scheme != "http" && parsed.Scheme != "https":
		return nil, errors.New("must start with https://")
	case parsed.Host == "":
		return nil, errors.New("has no host")
	case parsed.User != nil:
		return nil, errors.New("must not carry a user name or password: the token is the credential's own field")
	case parsed.RawQuery != "" || parsed.Fragment != "":
		return nil, errors.New("must be the REST API's base URL, with no query or fragment")
	case parsed.Scheme == "http" && !wordPressLoopback(parsed.Hostname()):
		return nil, errors.New("must start with https://: over http:// the access token would cross the network unencrypted (http:// is accepted only for a server on this machine, such as localhost)")
	}
	base := *parsed
	base.Path = strings.TrimRight(parsed.Path, "/")
	base.RawPath = ""
	return &base, nil
}

// --- The operations ----------------------------------------------------------

func (call *gitHubCall) run(item workflow.Item) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	switch call.resource {
	case GitHubResourceUser:
		if call.operation == "invite" {
			organization, err := gitHubSegment("organization", textValue(parameters["organization"], ""))
			if err != nil {
				return nil, call.fail(err)
			}
			email := strings.TrimSpace(textValue(parameters["email"], ""))
			if email == "" {
				return nil, call.fail(errors.New("email is empty: say whom to invite"))
			}
			return call.object(http.MethodPost, "/orgs/"+organization+"/invitations", nil, map[string]any{"email": email}, "inviting "+email+" to "+organization)
		}
		owner, err := gitHubOwner(parameters["owner"])
		if err != nil {
			return nil, call.fail(err)
		}
		return call.list("/users/"+owner+"/repos", url.Values{}, "listing the repositories of "+owner)
	case GitHubResourceOrganization:
		owner, err := gitHubOwner(parameters["owner"])
		if err != nil {
			return nil, call.fail(err)
		}
		return call.list("/orgs/"+owner+"/repos", url.Values{}, "listing the repositories of "+owner)
	}

	owner, err := gitHubOwner(parameters["owner"])
	if err != nil {
		return nil, call.fail(err)
	}
	repository, err := gitHubRepository(parameters["repository"])
	if err != nil {
		return nil, call.fail(err)
	}
	repo := "/repos/" + owner + "/" + repository
	named := owner + "/" + repository

	switch call.resource {
	case GitHubResourceIssue:
		return call.issue(repo, named)
	case GitHubResourceFile:
		return call.file(repo, named, item)
	case GitHubResourceRelease:
		return call.release(repo, named)
	case GitHubResourceReview:
		return call.review(repo, named)
	default:
		return call.repository(repo, named)
	}
}

func (call *gitHubCall) issue(repo, named string) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	if call.operation == "create" {
		title := textValue(parameters["title"], "")
		if strings.TrimSpace(title) == "" {
			return nil, call.fail(errors.New("the title is empty, and GitHub opens no issue without one"))
		}
		body := map[string]any{"title": title}
		if text := textValue(parameters["body"], ""); text != "" {
			body["body"] = text
		}
		for _, key := range []string{"labels", "assignees"} {
			if list := gitHubStrings(parameters[key]); len(list) > 0 {
				body[key] = list
			}
		}
		return call.object(http.MethodPost, repo+"/issues", nil, body, "opening an issue in "+named)
	}
	number, err := gitHubNumber("issueNumber", parameters["issueNumber"])
	if err != nil {
		return nil, call.fail(err)
	}
	issue := repo + "/issues/" + number
	action := "issue #" + number + " in " + named
	switch call.operation {
	case "createComment":
		return call.object(http.MethodPost, issue+"/comments", nil, map[string]any{"body": textValue(parameters["body"], "")}, "commenting on "+action)
	case "edit":
		body, err := gitHubIssueEdit(mapValue(parameters["editFields"]))
		if err != nil {
			return nil, call.fail(err)
		}
		return call.object(http.MethodPatch, issue, nil, body, "editing "+action)
	case "get":
		return call.object(http.MethodGet, issue, nil, nil, "getting "+action)
	default: // lock
		reason := strings.TrimSpace(textValue(parameters["lockReason"], "resolved"))
		return call.object(http.MethodPut, issue+"/lock", nil, map[string]any{"lock_reason": reason}, "locking "+action)
	}
}

// gitHubIssueEdit builds an edit's body from Edit Fields. A field is sent
// when it is there, as n8n sends it; an assignee or label list that is there
// and empty clears them. Nothing there sends an empty change, which GitHub
// answers with the issue as it is.
func gitHubIssueEdit(fields map[string]any) (map[string]any, error) {
	body := map[string]any{}
	for _, key := range []string{"title", "body", "state", "state_reason"} {
		if value, present := fields[key]; present && value != nil {
			text := textValue(value, "")
			if key == "title" || key == "body" || strings.TrimSpace(text) != "" {
				body[key] = text
			}
		}
	}
	for _, key := range []string{"labels", "assignees"} {
		if value, present := fields[key]; present {
			body[key] = gitHubStrings(value)
		}
	}
	if value := fields["milestone"]; wordPressTruthy(value) {
		number, _, err := wordPressInteger(value)
		if err != nil || number < 1 {
			return nil, fmt.Errorf("editFields.milestone must be a milestone's number, a whole number of at least 1, got %s", wordPressShow(value))
		}
		body["milestone"] = number
	}
	return body, nil
}

func (call *gitHubCall) release(repo, named string) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	if call.operation == "getAll" {
		return call.list(repo+"/releases", url.Values{}, "listing the releases of "+named)
	}
	if call.operation == "create" {
		tag := strings.TrimSpace(textValue(parameters["releaseTag"], ""))
		if tag == "" {
			return nil, call.fail(errors.New("the tag is empty, and GitHub makes no release without one"))
		}
		body := gitHubReleaseBody(mapValue(parameters["additionalFields"]), false)
		body["tag_name"] = tag
		return call.object(http.MethodPost, repo+"/releases", nil, body, "creating release "+tag+" in "+named)
	}
	id, err := gitHubNumber("release_id", parameters["release_id"])
	if err != nil {
		return nil, call.fail(err)
	}
	release := repo + "/releases/" + id
	action := "release " + id + " of " + named
	switch call.operation {
	case "delete":
		return call.object(http.MethodDelete, release, nil, nil, "deleting "+action)
	case "get":
		return call.object(http.MethodGet, release, nil, nil, "getting "+action)
	default: // update
		body := gitHubReleaseBody(mapValue(parameters["additionalFields"]), true)
		return call.object(http.MethodPatch, release, nil, body, "updating "+action)
	}
}

// gitHubReleaseBody sends the release fields that hold something: text that
// is not empty and a switch that is set either way.
func gitHubReleaseBody(fields map[string]any, update bool) map[string]any {
	body := map[string]any{}
	text := []string{"name", "body", "target_commitish"}
	if update {
		text = append(text, "tag_name")
	}
	for _, key := range text {
		if value := textValue(fields[key], ""); strings.TrimSpace(value) != "" {
			body[key] = value
		}
	}
	for _, key := range []string{"draft", "prerelease"} {
		if value, present := fields[key]; present && value != nil {
			body[key] = gitHubFlag(value, false)
		}
	}
	return body
}

func (call *gitHubCall) review(repo, named string) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	number, err := gitHubNumber("pullRequestNumber", parameters["pullRequestNumber"])
	if err != nil {
		return nil, call.fail(err)
	}
	reviews := repo + "/pulls/" + number + "/reviews"
	action := "pull request #" + number + " in " + named
	switch call.operation {
	case "getAll":
		return call.list(reviews, url.Values{}, "listing the reviews of "+action)
	case "create":
		body := map[string]any{}
		event := strings.TrimSpace(textValue(parameters["event"], "approve"))
		events := map[string]string{"approve": "APPROVE", "requestChanges": "REQUEST_CHANGES", "comment": "COMMENT", "pending": ""}
		sent, known := events[event]
		if !known {
			return nil, call.fail(fmt.Errorf("event %q is not one of approve, requestChanges, comment and pending", event))
		}
		// GitHub leaves a review pending when it is given no event.
		if sent != "" {
			body["event"] = sent
		}
		text := textValue(parameters["body"], "")
		if text != "" {
			body["body"] = text
		} else if event == "requestChanges" || event == "comment" {
			return nil, call.fail(fmt.Errorf("the body is empty, and a review that %s needs one", map[string]string{"requestChanges": "requests changes", "comment": "comments"}[event]))
		}
		if commit := strings.TrimSpace(textValue(mapValue(parameters["additionalFields"])["commit_id"], "")); commit != "" {
			body["commit_id"] = commit
		}
		return call.object(http.MethodPost, reviews, nil, body, "reviewing "+action)
	}
	id, err := gitHubNumber("reviewId", parameters["reviewId"])
	if err != nil {
		return nil, call.fail(err)
	}
	if call.operation == "get" {
		return call.object(http.MethodGet, reviews+"/"+id, nil, nil, "getting review "+id+" of "+action)
	}
	text := textValue(parameters["body"], "")
	if strings.TrimSpace(text) == "" {
		return nil, call.fail(errors.New("the body is empty: an update replaces the review's comment, so it needs the new one"))
	}
	return call.object(http.MethodPut, reviews+"/"+id, nil, map[string]any{"body": text}, "updating review "+id+" of "+action)
}

func (call *gitHubCall) repository(repo, named string) ([]map[string]any, error) {
	switch call.operation {
	case "get":
		return call.object(http.MethodGet, repo, nil, nil, "getting "+named)
	case "getLicense":
		return call.object(http.MethodGet, repo+"/license", nil, nil, "getting the license of "+named)
	case "getProfile":
		return call.object(http.MethodGet, repo+"/community/profile", nil, nil, "getting the community profile of "+named)
	case "listPopularPaths":
		return call.object(http.MethodGet, repo+"/traffic/popular/paths", nil, nil, "listing the popular paths of "+named)
	case "listReferrers":
		return call.object(http.MethodGet, repo+"/traffic/popular/referrers", nil, nil, "listing the referrers of "+named)
	case "getPullRequests":
		query := gitHubFilters(mapValue(call.ir.Parameters["getRepositoryPullRequestsFilters"]))
		return call.list(repo+"/pulls", query, "listing the pull requests of "+named)
	default: // getIssues
		query := gitHubFilters(mapValue(call.ir.Parameters["getRepositoryIssuesFilters"]))
		return call.list(repo+"/issues", query, "listing the issues of "+named)
	}
}

// gitHubFilters puts a listing's filters on the query under their own names,
// which are GitHub's, leaving out the ones that hold nothing.
func gitHubFilters(filters map[string]any) url.Values {
	query := url.Values{}
	for key, value := range filters {
		if text := strings.TrimSpace(textValue(value, "")); text != "" {
			query.Set(key, text)
		}
	}
	return query
}

// --- Files -------------------------------------------------------------------

func (call *gitHubCall) file(repo, named string, item workflow.Item) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	raw := textValue(parameters["filePath"], "")
	filePath, err := gitHubFilePath(raw, call.operation == "list")
	if err != nil {
		return nil, call.fail(err)
	}
	contents := repo + "/contents"
	if filePath != "" {
		contents += "/" + filePath
	}
	extra := mapValue(parameters["additionalParameters"])
	switch call.operation {
	case "list":
		answers, err := call.object(http.MethodGet, contents, nil, nil, "listing "+gitHubShowPath(filePath)+" in "+named)
		var refused *gitHubRefusal
		if errors.As(err, &refused) && refused.status == http.StatusNotFound && strings.Contains(strings.ToLower(refused.message), "repository is empty") {
			// An empty repository has nothing to list, which is an answer.
			return []map[string]any{}, nil
		}
		return answers, err
	case "get":
		query := url.Values{}
		if reference := strings.TrimSpace(textValue(extra["reference"], "")); reference != "" {
			query.Set("ref", reference)
		}
		return call.object(http.MethodGet, contents, query, nil, "getting "+filePath+" from "+named)
	}

	message := textValue(parameters["commitMessage"], "")
	if strings.TrimSpace(message) == "" {
		return nil, call.fail(errors.New("the commit message is empty: GitHub records every change to a file as a commit, which needs one"))
	}
	body := map[string]any{"message": message}
	for _, key := range []string{"author", "committer"} {
		person := mapValue(extra[key])
		name, email := strings.TrimSpace(textValue(person["name"], "")), strings.TrimSpace(textValue(person["email"], ""))
		switch {
		case name == "" && email == "":
		case name == "" || email == "":
			return nil, call.fail(fmt.Errorf("additionalParameters.%s needs both a name and an email, as GitHub does", key))
		default:
			body[key] = map[string]any{"name": name, "email": email}
		}
	}
	branch := strings.TrimSpace(textValue(mapValue(extra["branch"])["branch"], ""))
	if branch != "" {
		body["branch"] = branch
	}

	if call.operation == "create" || call.operation == "edit" {
		content, err := call.fileContent(item)
		if err != nil {
			return nil, err
		}
		body["content"] = gitHubContent(content)
	}
	if call.operation == "edit" || call.operation == "delete" {
		sha, err := call.currentSHA(contents, branch, filePath, named)
		if err != nil {
			return nil, err
		}
		body["sha"] = sha
	}
	switch call.operation {
	case "create":
		return call.object(http.MethodPut, contents, nil, body, "creating "+filePath+" in "+named)
	case "edit":
		return call.object(http.MethodPut, contents, nil, body, "editing "+filePath+" in "+named)
	default: // delete
		return call.object(http.MethodDelete, contents, nil, body, "deleting "+filePath+" from "+named)
	}
}

// currentSHA reads the blob SHA an edit or a delete must name, on the branch
// it commits to: GitHub refuses either without it, so a change is never
// written over a file the node has not seen.
func (call *gitHubCall) currentSHA(contents, branch, filePath, named string) (string, error) {
	query := url.Values{}
	if branch != "" {
		query.Set("ref", branch)
	}
	where := named
	if branch != "" {
		where += " on branch " + branch
	}
	answers, err := call.object(http.MethodGet, contents, query, nil, "reading the current version of "+filePath+" in "+where)
	if err != nil {
		var refused *gitHubRefusal
		if errors.As(err, &refused) && refused.status == http.StatusNotFound && strings.Contains(refused.message, "No commit found") {
			return "", call.fail(fmt.Errorf("branch %s does not exist in %s, so %s cannot be %s there", branch, named, filePath,
				map[string]string{"edit": "edited", "delete": "deleted"}[call.operation]))
		}
		if errors.As(err, &refused) && refused.status == http.StatusNotFound {
			return "", call.fail(fmt.Errorf("%s does not exist in %s, so it cannot be %s; use the Create operation to add it", filePath, where,
				map[string]string{"edit": "edited", "delete": "deleted"}[call.operation]))
		}
		return "", err
	}
	if gitHubIsListing(answers, filePath) || textValue(answers[0]["type"], "file") != "file" {
		return "", call.fail(fmt.Errorf("%s in %s is a folder, not a file", filePath, where))
	}
	sha := strings.TrimSpace(textValue(answers[0]["sha"], ""))
	if sha == "" {
		return "", call.fail(fmt.Errorf("GitHub's answer for %s in %s carries no sha", filePath, where))
	}
	return sha, nil
}

// gitHubIsListing reports whether a contents answer is a folder's listing
// rather than the file asked for. A folder holding exactly one file lists one
// entry of type "file", so the entry's own path must also be the path asked
// for: a file's answer names itself, a listing entry names a child.
func gitHubIsListing(answers []map[string]any, filePath string) bool {
	if len(answers) != 1 {
		return true
	}
	answered := strings.Trim(textValue(answers[0]["path"], ""), "/")
	return answered != "" && answered != strings.Trim(filePath, "/")
}

// fileContent is the new file, base64-encoded as the contents API takes it:
// the text typed in File Content, sent as UTF-8, or the bytes of a binary
// field.
func (call *gitHubCall) fileContent(item workflow.Item) (string, error) {
	parameters := call.ir.Parameters
	if !gitHubFlag(parameters["binaryData"], false) {
		return base64.StdEncoding.EncodeToString([]byte(textValue(parameters["fileContent"], ""))), nil
	}
	field := strings.TrimSpace(textValue(parameters["binaryPropertyName"], "data"))
	if field == "" {
		field = "data"
	}
	reference, found := item.Binary[field]
	if !found {
		return "", call.fail(fmt.Errorf("the item has no binary field %q to commit; name the field that holds the file in Binary property", field))
	}
	if call.request.Binaries == nil {
		return "", call.fail(fmt.Errorf("commits binary field %q, but this run has no binary store", field))
	}
	tooLarge := func(size int64) error {
		return call.fail(fmt.Errorf("binary field %q is %d bytes, more than the %d MiB the node commits in one request", field, size, gitHubMaxUpload>>20))
	}
	if reference.Size > gitHubMaxUpload {
		return "", tooLarge(reference.Size)
	}
	if err := call.files.Hold(call.ctx, call.request.Binaries, gitHubCopies, gitHubMaxUpload, reference); err != nil {
		return "", call.fail(fmt.Errorf("read binary field %q: %w", field, err))
	}
	stored, resolved, err := call.request.Binaries.Get(reference.ID)
	if err != nil {
		return "", call.fail(fmt.Errorf("read binary field %q: %w", field, err))
	}
	defer stored.Close()
	var content strings.Builder
	content.Grow(base64.StdEncoding.EncodedLen(int(max(0, min(resolved.Size, gitHubMaxUpload)))))
	encoder := base64.NewEncoder(base64.StdEncoding, &content)
	size, err := io.Copy(encoder, io.LimitReader(stored, gitHubMaxUpload+1))
	if err != nil {
		return "", call.fail(fmt.Errorf("read binary field %q: %w", field, err))
	}
	if size > gitHubMaxUpload {
		return "", tooLarge(size)
	}
	_ = encoder.Close()
	return content.String(), nil
}

// fileToBinary reads a file into a binary field of the item, keeping the
// item's own JSON and binary fields, as n8n's node does.
func (call *gitHubCall) fileToBinary(item workflow.Item) (workflow.Item, error) {
	parameters := call.ir.Parameters
	owner, err := gitHubOwner(parameters["owner"])
	if err != nil {
		return workflow.Item{}, call.fail(err)
	}
	repository, err := gitHubRepository(parameters["repository"])
	if err != nil {
		return workflow.Item{}, call.fail(err)
	}
	filePath, err := gitHubFilePath(textValue(parameters["filePath"], ""), false)
	if err != nil {
		return workflow.Item{}, call.fail(err)
	}
	field := strings.TrimSpace(textValue(parameters["binaryPropertyName"], "data"))
	if field == "" {
		field = "data"
	}
	if call.request.Binaries == nil {
		return workflow.Item{}, call.fail(fmt.Errorf("reads %s into binary field %q, but this run has no binary store", filePath, field))
	}
	named := owner + "/" + repository
	contents := "/repos/" + owner + "/" + repository + "/contents/" + filePath
	query := url.Values{}
	if reference := strings.TrimSpace(textValue(mapValue(parameters["additionalParameters"])["reference"], "")); reference != "" {
		query.Set("ref", reference)
	}
	action := "getting " + filePath + " from " + named
	answers, err := call.object(http.MethodGet, contents, query, nil, action)
	if err != nil {
		return workflow.Item{}, err
	}
	if gitHubIsListing(answers, filePath) {
		return workflow.Item{}, call.fail(fmt.Errorf("%s in %s is a folder, not a file; use the List operation to read what it holds", filePath, named))
	}
	answer := answers[0]
	if kind := textValue(answer["type"], "file"); kind != "file" {
		return workflow.Item{}, call.fail(fmt.Errorf("%s in %s is a %s, not a file", filePath, named, kind))
	}
	var data []byte
	encoded := textValue(answer["content"], "")
	size, _, _ := wordPressInteger(answer["size"])
	if textValue(answer["encoding"], "base64") == "base64" && (encoded != "" || size == 0) {
		// GitHub wraps the base64 at 60 columns.
		data, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
		if err != nil {
			return workflow.Item{}, call.fail(fmt.Errorf("GitHub's answer for %s is not valid base64", filePath))
		}
	} else {
		// A file over 1 MB comes with no content inline; the raw media type
		// gives its bytes, up to the policy's response limit.
		target := call.endpoint(contents, query)
		raw, response, err := call.send(http.MethodGet, target, nil, "application/vnd.github.raw+json")
		if err != nil {
			return workflow.Item{}, err
		}
		if response.StatusCode >= 300 {
			return workflow.Item{}, call.statusError(action, response, raw)
		}
		data = raw
	}
	name := path.Base(textValue(answer["path"], filePath))
	reference, err := call.request.Binaries.Put(name, gitHubMediaType(name), bytes.NewReader(data))
	if err != nil {
		return workflow.Item{}, call.fail(fmt.Errorf("store %s: %w", filePath, err))
	}
	produced := workflow.Item{JSON: item.JSON, Binary: map[string]workflow.BinaryRef{}, Paired: item.Paired}
	if produced.JSON == nil {
		produced.JSON = map[string]any{}
	}
	maps.Copy(produced.Binary, item.Binary)
	produced.Binary[field] = reference
	return produced, nil
}

func gitHubMediaType(name string) string {
	return mediaTypeByName(name)
}

// --- Parameters --------------------------------------------------------------

// gitHubLocatorText is a locator's mode and value as text. A bare string, as
// an older document holds, has no mode.
func gitHubLocatorText(raw any) (mode, value string) {
	if locator, ok := property.ReadLocator(raw); ok {
		return locator.Mode, strings.TrimSpace(textValue(locator.Value, ""))
	}
	return "", strings.TrimSpace(textValue(raw, ""))
}

// gitHubURLSegments reads the path of a link on GitHub. A value in URL mode
// is one, and so is a value in name mode that starts with http:// or
// https://, which a pasted link does.
func gitHubURLSegments(mode, value string) ([]string, bool, error) {
	lower := strings.ToLower(value)
	if mode != "url" && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return nil, false, nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, true, fmt.Errorf("%q is not a link to GitHub, such as https://github.com/octocat/hello-world", gitHubClip(value))
	}
	segments := make([]string, 0, 2)
	for _, segment := range strings.Split(parsed.Path, "/") {
		if segment != "" {
			segments = append(segments, segment)
		}
	}
	return segments, true, nil
}

// gitHubOwner reads the owner locator: a login, or a link to the owner or to
// one of their repositories.
func gitHubOwner(raw any) (string, error) {
	mode, value := gitHubLocatorText(raw)
	if value == "" {
		return "", errors.New("the repository owner is not set")
	}
	segments, isURL, err := gitHubURLSegments(mode, value)
	if err != nil {
		return "", fmt.Errorf("owner: %w", err)
	}
	if isURL {
		if len(segments) == 0 {
			return "", fmt.Errorf("owner: %q names no user or organization", gitHubClip(value))
		}
		value = segments[0]
	}
	return gitHubSegment("owner", value)
}

// gitHubRepository reads the repository locator: its name, or a link to it.
func gitHubRepository(raw any) (string, error) {
	mode, value := gitHubLocatorText(raw)
	if value == "" {
		return "", errors.New("the repository is not set")
	}
	segments, isURL, err := gitHubURLSegments(mode, value)
	if err != nil {
		return "", fmt.Errorf("repository: %w", err)
	}
	if isURL {
		if len(segments) < 2 {
			return "", fmt.Errorf("repository: %q names no repository; a repository's link reads https://github.com/owner/name", gitHubClip(value))
		}
		value = strings.TrimSuffix(segments[1], ".git")
	} else if strings.Contains(value, "/") {
		return "", fmt.Errorf("repository %q holds a slash: give the repository's name alone and its owner in Repository owner", gitHubClip(value))
	}
	return gitHubSegment("repository", value)
}

// gitHubSegment refuses a name that is not one GitHub could have, before it
// becomes part of a request path.
func gitHubSegment(what, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is empty", what)
	}
	if value == "." || value == ".." || !gitHubName.MatchString(value) {
		return "", fmt.Errorf("%s %q is not a GitHub name: a login or repository name holds only letters, digits, hyphens, underscores and dots", what, gitHubClip(value))
	}
	return value, nil
}

// gitHubFilePath reads a path in a repository. Each part is kept as it is and
// escaped when the request is built; a part that is . or .., or an empty part
// between two slashes, is refused, since it would point the request at
// another route.
func gitHubFilePath(raw string, folder bool) (string, error) {
	text := strings.Trim(strings.TrimSpace(raw), "/")
	if text == "" {
		if folder {
			return "", nil
		}
		return "", errors.New("the file path is empty")
	}
	for _, part := range strings.Split(text, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("the file path %q has an empty, . or .. part; write it from the top of the repository, such as docs/README.md", gitHubClip(raw))
		}
	}
	return text, nil
}

func gitHubShowPath(filePath string) string {
	if filePath == "" {
		return "the top of the repository"
	}
	return filePath
}

// gitHubNumber reads a number GitHub puts in a path: an issue, a pull
// request, a release or a review, a whole number of at least 1.
func gitHubNumber(key string, value any) (string, error) {
	number, present, err := wordPressInteger(value)
	if err != nil || !present || number < 1 {
		return "", fmt.Errorf("%s must be a whole number of at least 1, got %s", key, wordPressShow(value))
	}
	return strconv.FormatInt(number, 10), nil
}

// gitHubStrings reads a list of names: a list, whose entries may themselves
// be lists an expression gave, or n8n's rows ({label} or {assignee}). Blank
// entries are left out.
func gitHubStrings(value any) []string {
	out := make([]string, 0)
	var add func(any)
	add = func(entry any) {
		switch typed := entry.(type) {
		case nil:
		case []any:
			for _, nested := range typed {
				add(nested)
			}
		case []string:
			for _, nested := range typed {
				add(nested)
			}
		case map[string]any:
			for _, key := range []string{"label", "assignee", "value", "name"} {
				if nested, present := typed[key]; present {
					add(nested)
					return
				}
			}
		default:
			if text := strings.TrimSpace(textValue(typed, "")); text != "" {
				out = append(out, text)
			}
		}
	}
	add(value)
	return out
}

// gitHubFlag reads a switch written as a boolean or as text.
func gitHubFlag(value any, fallback bool) bool {
	switch typed := value.(type) {
	case nil:
		return fallback
	case bool:
		return typed
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return fallback
		}
		return strings.EqualFold(text, "true")
	}
	return wordPressTruthy(value)
}

func gitHubClip(text string) string {
	if cut := truncateUTF8(text, 80); cut != text {
		return cut + "…"
	}
	return text
}

// --- Requests ----------------------------------------------------------------

func (call *gitHubCall) fail(err error) error {
	return fmt.Errorf("node %q: %w", call.ir.Name, err)
}

// endpoint is a route under the API's base, with its query.
func (call *gitHubCall) endpoint(route string, query url.Values) *url.URL {
	target := *call.site.api
	target.Path = call.site.api.Path + route
	target.RawPath = ""
	target.RawQuery = ""
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	return &target
}

// object performs a request and returns what GitHub answered: one object, or
// each object of a list. An answer with no content (a lock, a delete) is
// reported as {success: true}.
func (call *gitHubCall) object(method, route string, query url.Values, body any, action string) ([]map[string]any, error) {
	contents, response, err := call.send(method, call.endpoint(route, query), body, "")
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		return nil, call.statusError(action, response, contents)
	}
	trimmed := bytes.TrimSpace(contents)
	if len(trimmed) == 0 {
		return []map[string]any{{"success": true}}, nil
	}
	answers, err := gitHubDecode(trimmed)
	if err != nil {
		return nil, call.fail(fmt.Errorf("GitHub did not answer %s with JSON; check that the credential's server is the REST API's base URL (for GitHub Enterprise Server, https://<host>/api/v3)", action))
	}
	return answers, nil
}

func gitHubDecode(contents []byte) ([]map[string]any, error) {
	if contents[0] == '[' {
		var list []map[string]any
		if err := json.Unmarshal(contents, &list); err != nil {
			return nil, err
		}
		answers := make([]map[string]any, 0, len(list))
		for _, entry := range list {
			if entry != nil {
				answers = append(answers, entry)
			}
		}
		return answers, nil
	}
	var answer map[string]any
	if err := json.Unmarshal(contents, &answer); err != nil || answer == nil {
		return nil, errors.New("not an object")
	}
	return []map[string]any{answer}, nil
}

// list reads a listing a page at a time, following GitHub's Link header, up
// to the limit or, with Return All, to the end.
func (call *gitHubCall) list(route string, query url.Values, action string) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	returnAll := gitHubFlag(parameters["returnAll"], false)
	limit := int64(0)
	pageSize := int64(gitHubPageSize)
	if !returnAll {
		value, present, err := wordPressInteger(parameters["limit"])
		switch {
		case !present:
			value = GitHubDefaultLimit
		case err != nil || value < 1:
			return nil, call.fail(fmt.Errorf("limit must be a whole number of at least 1, got %s", wordPressShow(parameters["limit"])))
		}
		limit = value
		pageSize = min(limit, gitHubPageSize)
	}
	query.Set("per_page", strconv.FormatInt(pageSize, 10))
	target := call.endpoint(route, query)

	collected := make([]map[string]any, 0)
	for page := 1; ; page++ {
		if page > gitHubMaxPages {
			return nil, call.fail(fmt.Errorf("%s reached more than %d results; narrow it with its filters, or set a limit", action, gitHubMaxPages*gitHubPageSize))
		}
		contents, response, err := call.send(http.MethodGet, target, nil, "")
		if err != nil {
			return nil, err
		}
		if response.StatusCode >= 300 {
			return nil, call.statusError(action, response, contents)
		}
		var batch []map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(contents), &batch); err != nil {
			return nil, call.fail(fmt.Errorf("GitHub did not answer %s with a list in JSON", action))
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
		next, err := call.nextPage(response.Header.Get("Link"), target)
		if err != nil {
			return nil, err
		}
		if next == nil || len(batch) == 0 {
			return collected, nil
		}
		target = next
	}
}

// gitHubNextLink finds rel="next" in a Link header.
var gitHubNextLink = regexp.MustCompile(`<([^>]*)>\s*;[^,]*\brel="?next"?`)

// nextPage is the next page's address, which must be on the API's own
// scheme, host and base path: the token is never sent where a header from
// the answer points elsewhere.
func (call *gitHubCall) nextPage(header string, current *url.URL) (*url.URL, error) {
	match := gitHubNextLink.FindStringSubmatch(header)
	if match == nil {
		return nil, nil
	}
	next, err := current.Parse(strings.TrimSpace(match[1]))
	if err != nil {
		return nil, call.fail(errors.New("GitHub's link to the next page could not be read"))
	}
	base := call.site.api
	if !strings.EqualFold(next.Scheme, base.Scheme) || !strings.EqualFold(next.Host, base.Host) ||
		(base.Path != "" && next.Path != base.Path && !strings.HasPrefix(next.Path, base.Path+"/")) {
		shown := url.URL{Scheme: next.Scheme, Host: next.Host}
		return nil, call.fail(fmt.Errorf("the link to the next page points at %s, outside the credential's server %s; the token was not sent there", shown.String(), (&url.URL{Scheme: base.Scheme, Host: base.Host}).String()))
	}
	return next, nil
}

// send performs one request to the API, signed with the credential and
// admitted by the egress policy, and returns the answer.
func (call *gitHubCall) send(method string, target *url.URL, body any, accept string) ([]byte, *http.Response, error) {
	if err := call.executor.policy.CheckURL(target); err != nil {
		return nil, nil, call.fail(safehttp.RedactError(err))
	}
	request, err := http.NewRequestWithContext(call.ctx, method, target.String(), nil)
	if err != nil {
		return nil, nil, call.fail(errors.New("the GitHub request could not be built"))
	}
	if body != nil {
		if err := setGitHubBody(request, body); err != nil {
			return nil, nil, call.fail(fmt.Errorf("the GitHub request could not be encoded: %w", err))
		}
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("X-GitHub-Api-Version", gitHubAPIVersion)
	request.Header.Set("User-Agent", gitHubUserAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	// The host check and the redirect bound come before the token is placed.
	if err := call.site.credential.ScopeRequest(request); err != nil {
		return nil, nil, call.fail(err)
	}
	if err := credentials.Apply(request, call.site.credential.Type, call.site.credential.Fields); err != nil {
		return nil, nil, call.fail(err)
	}
	client := call.executor.client
	writes := method != http.MethodGet && method != http.MethodHead
	if writes {
		client = call.executor.writing
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, nil, call.fail(fmt.Errorf("GitHub could not be reached: %w", safehttp.RedactError(err)))
	}
	contents, truncated, err := call.executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, call.fail(fmt.Errorf("read GitHub's answer: %w", err))
	}
	if truncated {
		return nil, response, call.fail(errors.New("GitHub's answer exceeds the configured response size limit"))
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		shown := "an address that could not be read"
		if location, err := request.URL.Parse(strings.TrimSpace(response.Header.Get("Location"))); err == nil && location.Host != "" {
			shown = (&url.URL{Scheme: location.Scheme, Host: location.Host, Path: location.Path}).String()
		}
		return nil, response, call.fail(fmt.Errorf("GitHub answered %s with %d, a redirect to %s, which was not followed: a write is repeated only through a redirect that keeps it a write, "+
			"and the token only goes to the credential's server. If the repository was renamed or moved, give its new owner and name", method, response.StatusCode, shown))
	}
	return contents, response, nil
}

// gitHubContent is a file as base64, which JSON holds as it is.
type gitHubContent string

// setGitHubBody gives a request its JSON. A file goes from where it is, since encoding
// the object with it would copy it several times.
func setGitHubBody(request *http.Request, body any) error {
	fields, _ := body.(map[string]any)
	content, sendsFile := fields["content"].(gitHubContent)
	if sendsFile {
		fields = maps.Clone(fields)
		delete(fields, "content")
		body = fields
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	open := func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(encoded)), nil }
	request.ContentLength = int64(len(encoded))
	if sendsFile {
		// A commit always has a message, so there is a field before this one.
		before, after := encoded[:len(encoded)-1], `"}`
		const key = `,"content":"`
		open = func() (io.ReadCloser, error) {
			return io.NopCloser(io.MultiReader(bytes.NewReader(before), strings.NewReader(key), strings.NewReader(string(content)), strings.NewReader(after))), nil
		}
		request.ContentLength = int64(len(before) + len(key) + len(content) + len(after))
	}
	request.GetBody = open
	request.Body, err = open()
	return err
}

// gitHubRefusal is GitHub's answer to a request it refused, kept so a caller
// can tell a missing file from any other failure.
type gitHubRefusal struct {
	status  int
	message string
	text    string
}

func (refusal *gitHubRefusal) Error() string { return refusal.text }

// statusError describes a refused request by GitHub's own message, with what
// the status usually means and, for a rate limit, when it lifts. The token
// never appears in it.
func (call *gitHubCall) statusError(action string, response *http.Response, contents []byte) error {
	var answer struct {
		Message string `json:"message"`
		Errors  []struct {
			Resource string `json:"resource"`
			Field    string `json:"field"`
			Code     string `json:"code"`
			Message  string `json:"message"`
		} `json:"errors"`
	}
	detail := ""
	if json.Unmarshal(bytes.TrimSpace(contents), &answer) == nil && answer.Message != "" {
		detail = strings.TrimSpace(answer.Message)
		parts := make([]string, 0, len(answer.Errors))
		for _, problem := range answer.Errors {
			switch {
			case problem.Message != "":
				parts = append(parts, problem.Message)
			case problem.Field != "" || problem.Code != "":
				parts = append(parts, strings.TrimSpace(problem.Field+" "+problem.Code))
			}
		}
		if len(parts) > 0 {
			detail += " (" + strings.Join(parts, "; ") + ")"
		}
	} else {
		detail = strings.Join(strings.Fields(string(contents)), " ")
	}
	detail = call.scrub(detail)
	if cut := truncateUTF8(detail, 300); cut != detail {
		detail = cut + "…"
	}
	status := response.StatusCode
	message := fmt.Sprintf("GitHub answered %d to %s", status, action)
	if detail != "" {
		message += ": " + detail
	}
	remaining := strings.TrimSpace(response.Header.Get("X-RateLimit-Remaining"))
	switch {
	case status == http.StatusUnauthorized:
		message += "; check the GitHub credential's access token, which may be wrong, expired or revoked"
	case (status == http.StatusForbidden || status == http.StatusTooManyRequests) && remaining == "0":
		message += "; the token's API rate limit is used up"
		if reset, err := strconv.ParseInt(strings.TrimSpace(response.Header.Get("X-RateLimit-Reset")), 10, 64); err == nil {
			at := time.Unix(reset, 0).UTC()
			message += " until " + at.Format(time.RFC3339)
			if wait := time.Until(at).Round(time.Minute); wait > 0 {
				message += " (in about " + wait.String() + ")"
			}
		}
	case status == http.StatusForbidden || status == http.StatusTooManyRequests:
		if retry := strings.TrimSpace(response.Header.Get("Retry-After")); retry != "" {
			message += "; GitHub's secondary rate limit refused it: wait " + retry + " seconds before running again"
		} else if status == http.StatusForbidden {
			message += "; the token lacks the permission this needs"
			if wanted := strings.TrimSpace(response.Header.Get("X-Accepted-GitHub-Permissions")); wanted != "" {
				message += " (GitHub accepts " + call.scrub(wanted) + ")"
			} else if scopes := strings.TrimSpace(response.Header.Get("X-Accepted-OAuth-Scopes")); scopes != "" {
				message += " (GitHub accepts the scopes " + call.scrub(scopes) + ")"
			}
		}
	case status == http.StatusNotFound:
		message += "; the owner, repository or item does not exist, or the token cannot see it: GitHub answers 404, not 403, for a private repository the token has no access to"
	case status == http.StatusConflict:
		message += "; the branch moved on since the file's version was read, or another change is being written to it: run the node again"
	case status == http.StatusUnprocessableEntity && call.resource == GitHubResourceFile && call.operation == "create" && strings.Contains(detail, `"sha"`):
		message += "; the file already exists: use the Edit operation to change it"
	}
	return &gitHubRefusal{status: status, message: answer.Message, text: call.fail(errors.New(message)).Error()}
}

// scrub removes the token, and the request's own secrets, from text.
func (call *gitHubCall) scrub(text string) string {
	text = call.request.Scrub(text)
	if call.site.token != "" {
		text = strings.ReplaceAll(text, call.site.token, "[redacted]")
	}
	return text
}
