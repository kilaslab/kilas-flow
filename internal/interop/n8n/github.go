package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// GitHubNodeType is the GitHub node's canonical type, mirrored from the nodes
// package as every other type here is. TestGitHubImportAgreesWithTheNode
// keeps the two in step, and the operations and required fields below too.
const GitHubNodeType = "kilasflow.github"

// n8n's defaults for the GitHub node, which an export leaves out.
const (
	gitHubDefaultAuth     = "accessToken"
	gitHubOAuth2          = "oAuth2"
	gitHubDefaultResource = "issue"
	gitHubDefaultLimit    = 50
)

const gitHubRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not write to GitHub differently from how it was written"

var (
	// gitHubOperationsKnown lists each resource's operations, the first being
	// the one n8n runs when the document leaves the operation out.
	gitHubOperationsKnown = map[string][]string{
		"issue":        {"create", "createComment", "edit", "get", "lock"},
		"file":         {"create", "delete", "edit", "get", "list"},
		"repository":   {"getIssues", "get", "getLicense", "getProfile", "getPullRequests", "listPopularPaths", "listReferrers"},
		"release":      {"create", "delete", "get", "getAll", "update"},
		"review":       {"create", "get", "getAll", "update"},
		"user":         {"getRepositories", "invite"},
		"organization": {"getRepositories"},
	}

	// gitHubListings are the operations that take returnAll and limit.
	gitHubListings = map[string]bool{
		"repository:getIssues": true, "repository:getPullRequests": true, "release:getAll": true,
		"review:getAll": true, "user:getRepositories": true, "organization:getRepositories": true,
	}

	// gitHubRequiredFields are what each operation cannot run without, beside
	// the owner and the repository.
	gitHubRequiredFields = map[string][]string{
		"issue:create": {"title"}, "issue:createComment": {"issueNumber"}, "issue:edit": {"issueNumber"},
		"issue:get": {"issueNumber"}, "issue:lock": {"issueNumber"},
		"file:create": {"filePath", "commitMessage"}, "file:delete": {"filePath", "commitMessage"},
		"file:edit": {"filePath", "commitMessage"}, "file:get": {"filePath"},
		"release:create": {"releaseTag"}, "release:delete": {"release_id"}, "release:get": {"release_id"}, "release:update": {"release_id"},
		"review:create": {"pullRequestNumber"}, "review:get": {"pullRequestNumber", "reviewId"},
		"review:getAll": {"pullRequestNumber"}, "review:update": {"pullRequestNumber", "reviewId", "body"},
		"user:invite": {"organization", "email"},
	}

	// The parameters the node reads at its top level.
	gitHubTopLevel = map[string]bool{
		"authentication": true, "resource": true, "operation": true, "owner": true, "repository": true,
		"filePath": true, "binaryData": true, "fileContent": true, "asBinaryProperty": true, "binaryPropertyName": true,
		"commitMessage": true, "additionalParameters": true, "title": true, "body": true, "assignees": true, "labels": true,
		"issueNumber": true, "editFields": true, "lockReason": true, "releaseTag": true, "release_id": true,
		"pullRequestNumber": true, "event": true, "reviewId": true, "additionalFields": true, "organization": true,
		"email": true, "getRepositoryIssuesFilters": true, "getRepositoryPullRequestsFilters": true,
		"returnAll": true, "limit": true,
	}

	// The keys each collection may hold, by the operation that reads it.
	gitHubCollectionsKnown = map[string]map[string]map[string]bool{
		"additionalParameters": {
			"file:create": {"author": true, "branch": true, "committer": true},
			"file:edit":   {"author": true, "branch": true, "committer": true},
			"file:delete": {"author": true, "branch": true, "committer": true},
			"file:get":    {"reference": true},
		},
		"editFields": {
			"issue:edit": {"assignees": true, "labels": true, "title": true, "body": true, "state": true, "state_reason": true, "milestone": true},
		},
		"additionalFields": {
			"release:create": {"name": true, "body": true, "draft": true, "prerelease": true, "target_commitish": true},
			"release:update": {"name": true, "body": true, "draft": true, "prerelease": true, "target_commitish": true, "tag_name": true},
			"review:create":  {"commit_id": true},
		},
		"getRepositoryIssuesFilters": {
			"repository:getIssues": {"assignee": true, "creator": true, "mentioned": true, "labels": true, "since": true, "state": true, "sort": true, "direction": true},
		},
		"getRepositoryPullRequestsFilters": {
			"repository:getPullRequests": {"state": true, "head": true, "base": true, "sort": true, "direction": true},
		},
	}

	gitHubCollectionOrder = []string{"additionalFields", "additionalParameters", "editFields", "getRepositoryIssuesFilters", "getRepositoryPullRequestsFilters"}

	// The keys of the name, the email and the branch an author, a committer
	// or a branch row holds.
	gitHubRowKeys = map[string]map[string]bool{
		"author":    {"name": true, "email": true},
		"committer": {"name": true, "email": true},
		"branch":    {"branch": true},
	}

	// gitHubListRows are the fields n8n keeps as rows of one key, and the
	// native node as a list of text.
	gitHubListRows = map[string]string{"labels": "label", "assignees": "assignee"}
)

func gitHubDefaultOperation(resource string) string {
	if operations := gitHubOperationsKnown[resource]; len(operations) > 0 {
		return operations[0]
	}
	return ""
}

func gitHubKnows(resource, operation string) bool {
	for _, known := range gitHubOperationsKnown[resource] {
		if known == operation {
			return true
		}
	}
	return false
}

// refuseUnsupportedGitHub names what the native node does not do: a resource
// or an operation outside its list, a field in a collection it does not send,
// or a sign-in other than a token. Each arrives as the placeholder, because an
// issue or a commit written without one of its fields is worse than one that
// is not written. OAuth2 is not refused: GitHub's REST API is the same with a
// token, so the node imports with a blocking issue to attach one instead.
func refuseUnsupportedGitHub(node Node) string {
	const runs = "it works on issues, files, repositories, releases, reviews, users and organizations"
	authentication, authenticationIsExpression := chatSelector(node, "authentication", gitHubDefaultAuth)
	if authenticationIsExpression || (authentication != gitHubDefaultAuth && authentication != gitHubOAuth2) {
		return "this GitHub node signs in with " + defaultString(authentication, "an expression") +
			", and KilasFlow's GitHub node signs in with an access token (a githubApi credential)" + gitHubRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", gitHubDefaultResource)
	if resourceIsExpression {
		return ""
	}
	if gitHubOperationsKnown[resource] == nil {
		return fmt.Sprintf("this GitHub node works on the %s resource, which KilasFlow's GitHub node does not: %s", resource, runs) + gitHubRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", gitHubDefaultOperation(resource))
	if operationIsExpression {
		return ""
	}
	if !gitHubKnows(resource, operation) {
		return fmt.Sprintf("this GitHub node runs %s: %s, which KilasFlow's GitHub node does not: %s", resource, operation, runs) + gitHubRefusalTail
	}
	route := resource + ":" + operation
	for _, collection := range gitHubCollectionOrder {
		value, present := node.Parameters[collection]
		known := gitHubCollectionsKnown[collection][route]
		if !present || known == nil {
			continue
		}
		unknown := unknownKeys(value, known)
		fields, _ := value.(map[string]any)
		for _, row := range []string{"author", "branch", "committer"} {
			if !known[row] {
				continue
			}
			for _, key := range unknownKeys(fields[row], gitHubRowKeys[row]) {
				unknown = append(unknown, row+"."+key)
			}
		}
		if len(unknown) > 0 {
			return fmt.Sprintf("this GitHub node sets %s in %s, which KilasFlow's GitHub node does not send for %s: %s",
				strings.Join(unknown, ", "), collection, resource, operation) + gitHubRefusalTail
		}
	}
	return ""
}

// gitHubToKilas carries the parameters across under their own names, with
// every expression marked however deep it sits. The owner and the repository
// become locators whatever shape they came in (text at version 1, a locator
// from 1.1, n8n's list mode read as the name it holds); rows of labels and
// assignees become lists of text; and the defaults an export leaves out are
// written down so the native node never leans on sharing them.
func gitHubToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters)+4)
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		if !gitHubTopLevel[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("the GitHub node does not read a parameter named %s, so it was left behind", key),
			})
			continue
		}
		parameters[key] = fromN8NTree(node.Parameters[key])
	}

	if stringParameter(node.Parameters, "authentication") == gitHubOAuth2 {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "authentication",
			Reason: "this node signed in to GitHub with OAuth2 (githubOAuth2Api), which this server does not support: it signs in with an access token. " +
				"It was imported set to Access Token: create a fine-grained personal access token with access to the repositories this node uses, " +
				"attach it as a GitHub API credential, and check its server before activating.",
		})
	}
	parameters["authentication"] = gitHubDefaultAuth

	if _, present := parameters["resource"]; !present {
		parameters["resource"] = gitHubDefaultResource
	}
	resource, _ := parameters["resource"].(string)
	if _, present := parameters["operation"]; !present {
		if operation := gitHubDefaultOperation(resource); operation != "" {
			parameters["operation"] = operation
		}
	}
	operation, _ := parameters["operation"].(string)
	route := resource + ":" + operation

	for _, key := range []string{"owner", "repository"} {
		if value, present := node.Parameters[key]; present {
			parameters[key] = gitHubLocatorToKilas(value)
		}
	}
	gitHubRowsToLists(parameters)

	if gitHubListings[route] {
		if _, present := parameters["returnAll"]; !present {
			parameters["returnAll"] = false
		}
		if returnAll, _ := parameters["returnAll"].(bool); !returnAll {
			if _, present := parameters["limit"]; !present {
				parameters["limit"] = float64(gitHubDefaultLimit)
			}
		}
	}

	if resource != "" && operation != "" && !strings.HasPrefix(resource, "=") && !strings.HasPrefix(operation, "=") {
		issues = append(issues, gitHubMissing(node, resource, operation)...)
	}
	return parameters, issues
}

// gitHubMissing names the fields the operation cannot run without and the
// node does not set. n8n will not run such a node either; the import does not
// invent a value: the node is kept, and says what it needs.
func gitHubMissing(node Node, resource, operation string) []Unsupported {
	required := make([]string, 0, 4)
	if resource != "user" || operation != "invite" {
		required = append(required, "owner")
	}
	if resource != "user" && resource != "organization" {
		required = append(required, "repository")
	}
	required = append(required, gitHubRequiredFields[resource+":"+operation]...)
	issues := make([]Unsupported, 0)
	for _, key := range required {
		if !gitHubBlank(node.Parameters[key]) {
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: key,
			Reason: fmt.Sprintf("this GitHub %s: %s has no %s, which GitHub needs; set it before activating", resource, operation, key),
		})
	}
	return issues
}

// gitHubBlank reports a field that is absent, empty, or an expression or a
// locator with nothing in it.
func gitHubBlank(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(strings.TrimPrefix(typed, "=")) == ""
	case map[string]any:
		if typed[property.LocatorSentinel] == nil {
			return false
		}
		return gitHubBlank(typed["value"])
	}
	return false
}

// gitHubLocatorToKilas reads an owner or a repository as n8n saves it: text
// at version 1, a locator from 1.1. A locator in n8n's list mode holds the
// name it was picked by, which the native node reads in name mode; the cached
// display fields are left behind, as they name nothing the node resolves.
func gitHubLocatorToKilas(value any) any {
	switch typed := value.(type) {
	case string:
		return property.WriteLocator(property.Locator{Mode: "name", Value: fromN8NValue(typed)})
	case map[string]any:
		mode, _ := typed["mode"].(string)
		switch mode {
		case "url", "name":
		default:
			mode = "name"
		}
		return property.WriteLocator(property.Locator{Mode: mode, Value: fromN8NValue(typed["value"])})
	}
	return fromN8NTree(value)
}

// gitHubLocatorToN8N writes a locator back as n8n 1.1 saves it.
func gitHubLocatorToN8N(value any) any {
	locator, isLocator := property.ReadLocator(value)
	if !isLocator {
		return toN8NTree(value)
	}
	return map[string]any{
		property.LocatorSentinel: true,
		"mode":                   defaultString(locator.Mode, "name"),
		"value":                  toN8NValue(locator.Value),
	}
}

// gitHubListParents are the places labels and assignees sit: the top level
// for a new issue, editFields for an edit.
func gitHubListParents(parameters map[string]any) []map[string]any {
	parents := []map[string]any{parameters}
	if fields, isMap := parameters["editFields"].(map[string]any); isMap {
		parents = append(parents, fields)
	}
	return parents
}

// gitHubRowsToLists turns n8n's rows, [{"label": "bug"}], into the list of
// text the native node's field holds, ["bug"]. Only rows of that one key are
// rewritten, so the export can give them back exactly; anything else is left
// as it is, and the node reads rows as well.
func gitHubRowsToLists(parameters map[string]any) {
	for _, parent := range gitHubListParents(parameters) {
		for key, rowKey := range gitHubListRows {
			rows, isList := parent[key].([]any)
			if !isList {
				continue
			}
			list := make([]any, 0, len(rows))
			for _, row := range rows {
				fields, isMap := row.(map[string]any)
				value, present := fields[rowKey]
				if !isMap || len(fields) != 1 || !present {
					list = nil
					break
				}
				list = append(list, value)
			}
			if list != nil {
				parent[key] = list
			}
		}
	}
}

// gitHubListsToRows writes those lists back as n8n's rows.
func gitHubListsToRows(parameters map[string]any) {
	for _, parent := range gitHubListParents(parameters) {
		for key, rowKey := range gitHubListRows {
			list, isList := parent[key].([]any)
			if !isList {
				continue
			}
			rows := make([]any, 0, len(list))
			for _, entry := range list {
				if _, isRow := entry.(map[string]any); isRow {
					rows = append(rows, entry)
					continue
				}
				rows = append(rows, map[string]any{rowKey: entry})
			}
			parent[key] = rows
		}
	}
}

// gitHubToN8N writes the parameters back as n8n 1.1 saves them: expressions
// with their `=`, the owner and the repository as locators, labels and
// assignees as rows, and n8n's defaults left out, so a workflow that came in
// from n8n goes back out as it was.
func gitHubToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		switch key {
		case "owner", "repository":
			parameters[key] = gitHubLocatorToN8N(value)
		default:
			parameters[key] = toN8NTree(value)
		}
	}
	resource, _ := node.Parameters["resource"].(string)
	if resource == "" {
		resource = gitHubDefaultResource
	}
	if parameters["authentication"] == gitHubDefaultAuth {
		delete(parameters, "authentication")
	}
	if parameters["resource"] == gitHubDefaultResource {
		delete(parameters, "resource")
	}
	if operation := gitHubDefaultOperation(resource); operation != "" && parameters["operation"] == operation {
		delete(parameters, "operation")
	}
	if returnAll, isBool := parameters["returnAll"].(bool); isBool && !returnAll {
		delete(parameters, "returnAll")
	}
	if gitHubIsDefaultLimit(parameters["limit"]) {
		delete(parameters, "limit")
	}
	gitHubListsToRows(parameters)
	return parameters, nil
}

func gitHubIsDefaultLimit(value any) bool {
	switch typed := value.(type) {
	case float64:
		return typed == gitHubDefaultLimit
	case int:
		return typed == gitHubDefaultLimit
	case int64:
		return typed == gitHubDefaultLimit
	}
	return false
}
