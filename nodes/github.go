package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The GitHub node. It calls GitHub's REST API, or a GitHub Enterprise
// Server's, with a personal access token from a githubApi credential, and the
// token goes only to the host the credential's server field names. Parameter
// names, option values and collection shapes are those of n8n's GitHub node
// at versions 1 and 1.1, so an imported workflow runs with its parameters as
// they were written.
const (
	GitHubExecutorID = "core.github"
	GitHubNodeType   = "kilasflow.github"
	// GitHubCredentialType is n8n's credential name, so an import asks for a
	// credential of the name it was authored against.
	GitHubCredentialType = "githubApi"
	// GitHubAccessToken is the one authentication the node signs in with.
	// n8n's other choice, OAuth2 (githubOAuth2Api), has no credential type
	// here.
	GitHubAccessToken = "accessToken"
)

// The resources, by n8n's value strings.
const (
	GitHubResourceFile         = "file"
	GitHubResourceIssue        = "issue"
	GitHubResourceOrganization = "organization"
	GitHubResourceRelease      = "release"
	GitHubResourceRepository   = "repository"
	GitHubResourceReview       = "review"
	GitHubResourceUser         = "user"
)

// gitHubOperations lists each resource's operations, the first being the one
// n8n runs when the export leaves the operation out.
var gitHubOperations = map[string][]string{
	GitHubResourceIssue:        {"create", "createComment", "edit", "get", "lock"},
	GitHubResourceFile:         {"create", "delete", "edit", "get", "list"},
	GitHubResourceRepository:   {"getIssues", "get", "getLicense", "getProfile", "getPullRequests", "listPopularPaths", "listReferrers"},
	GitHubResourceRelease:      {"create", "delete", "get", "getAll", "update"},
	GitHubResourceReview:       {"create", "get", "getAll", "update"},
	GitHubResourceUser:         {"getRepositories", "invite"},
	GitHubResourceOrganization: {"getRepositories"},
}

// GitHubDefaultOperation is the operation n8n runs for a resource whose node
// leaves the operation out, or "" for a resource the node does not have.
func GitHubDefaultOperation(resource string) string {
	if operations := gitHubOperations[resource]; len(operations) > 0 {
		return operations[0]
	}
	return ""
}

// GitHubSupports reports whether the node runs an authentication, resource
// and operation. The importer asks before it maps a node here.
func GitHubSupports(authentication, resource, operation string) bool {
	if authentication != GitHubAccessToken {
		return false
	}
	for _, known := range gitHubOperations[resource] {
		if known == operation {
			return true
		}
	}
	return false
}

// gitHubListings are the operations that page through a list, and so take
// Return All and Limit.
var gitHubListings = map[string]bool{
	"repository:getIssues": true, "repository:getPullRequests": true, "release:getAll": true,
	"review:getAll": true, "user:getRepositories": true, "organization:getRepositories": true,
}

// GitHubIsListing reports whether resource:operation pages through a list.
func GitHubIsListing(resource, operation string) bool {
	return gitHubListings[resource+":"+operation]
}

// GitHubDefaultLimit is n8n's limit for a listing whose node leaves it out.
const GitHubDefaultLimit = 50

// gitHubShown is a rule that shows a property for some resources and
// operations; an empty list leaves that key unconstrained.
func gitHubShown(resources []string, operations ...string) node.Visibility {
	conditions := make([]node.Condition, 0, 2)
	if len(resources) > 0 {
		values := make([]any, 0, len(resources))
		for _, resource := range resources {
			values = append(values, resource)
		}
		conditions = append(conditions, node.Condition{Key: "resource", Values: values})
	}
	if len(operations) > 0 {
		values := make([]any, 0, len(operations))
		for _, operation := range operations {
			values = append(values, operation)
		}
		conditions = append(conditions, node.Condition{Key: "operation", Values: values})
	}
	return node.Visibility{Show: conditions}
}

func gitHubOne(resource string) []string { return []string{resource} }

// gitHubLocator is the owner or repository picker. There is no list mode: a
// name is typed, or a link to it on GitHub is pasted. An imported locator in
// n8n's list mode arrives in name mode, since what the list picked is the
// name.
func gitHubLocator(key, label, description, namePlaceholder, urlPlaceholder string, hide node.Visibility) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyResourceLocator, Required: true,
		Description: description,
		Modes: []node.PropertyMode{
			{Name: "name", Label: "By Name", Kind: node.PropertyString, Placeholder: namePlaceholder},
			{
				Name: "url", Label: "By URL", Kind: node.PropertyString, Placeholder: urlPlaceholder,
				Pattern: `^https?://[^/\s]+/[^/\s]+`, PatternHint: "A link on GitHub, such as " + urlPlaceholder,
			},
		},
		DisplayOptions: hide,
	}
}

// gitHubPeople are the person fields a file commit names for its author or
// committer.
func gitHubPeople(key, label, description string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyCollection, Description: description,
		Fields: []node.PropertyDefinition{
			{Key: "name", Label: "Name", Kind: node.PropertyString, Default: ""},
			{Key: "email", Label: "Email", Kind: node.PropertyString, Default: ""},
		},
		DisplayOptions: gitHubShown(nil, "create", "delete", "edit"),
	}
}

func gitHubListingFields() []node.PropertyDefinition {
	listing := []string{"getIssues", "getPullRequests", "getAll", "getRepositories"}
	return []node.PropertyDefinition{
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
			Description:    "Read every page, a hundred to a request, instead of stopping at the limit. A listing stops with an error past 10,000 results.",
			DisplayOptions: gitHubShown(nil, listing...),
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: GitHubDefaultLimit,
			Description: "The most to return.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "operation", Values: []any{"getIssues", "getPullRequests", "getAll", "getRepositories"}},
				{Key: "returnAll", Values: []any{false}},
			}},
		},
	}
}

func gitHubNode() node.Definition {
	// issueLists are the assignee and label lists an issue create sends at
	// its top level and an edit sends among its Edit Fields.
	issueLists := func(shown node.Visibility) []node.PropertyDefinition {
		return []node.PropertyDefinition{
			{
				Key: "assignees", Label: "Assignees", Kind: node.PropertyString,
				TypeOptions:    &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add assignee"},
				Description:    "GitHub logins to assign, one per entry. An entry may be an expression that gives a list.",
				DisplayOptions: shown,
			},
			{
				Key: "labels", Label: "Labels", Kind: node.PropertyString,
				TypeOptions:    &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add label"},
				Description:    "Label names, one per entry. An entry may be an expression that gives a list.",
				DisplayOptions: shown,
			},
		}
	}
	editFields := append(issueLists(node.Visibility{}),
		node.PropertyDefinition{Key: "title", Label: "Title", Kind: node.PropertyString, Default: ""},
		node.PropertyDefinition{Key: "body", Label: "Body", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 5}},
		node.PropertyDefinition{
			Key: "state", Label: "State", Kind: node.PropertyOptions, Default: "open",
			Options: []node.PropertyOption{{Label: "Closed", Value: "closed"}, {Label: "Open", Value: "open"}},
		},
		node.PropertyDefinition{
			Key: "state_reason", Label: "State Reason", Kind: node.PropertyOptions, Default: "completed",
			Options: []node.PropertyOption{
				{Label: "Completed", Value: "completed"}, {Label: "Not Planned", Value: "not_planned"}, {Label: "Reopened", Value: "reopened"},
			},
			Description: "Why the state changed. GitHub reads it only beside a state.",
		},
		node.PropertyDefinition{
			Key: "milestone", Label: "Milestone Number", Kind: node.PropertyNumber,
			Description: "The number of the milestone to put the issue in.",
		},
	)
	file := gitHubOne(GitHubResourceFile)
	issue := gitHubOne(GitHubResourceIssue)
	release := gitHubOne(GitHubResourceRelease)
	review := gitHubOne(GitHubResourceReview)
	repository := gitHubOne(GitHubResourceRepository)

	parameters := []node.PropertyDefinition{
		{
			Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: GitHubAccessToken,
			Options:     []node.PropertyOption{{Label: "Access Token", Value: GitHubAccessToken}},
			Description: "A personal access token in a GitHub credential. OAuth2 sign-in is not supported.",
		},
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: GitHubResourceIssue,
			Options: []node.PropertyOption{
				{Label: "File", Value: GitHubResourceFile}, {Label: "Issue", Value: GitHubResourceIssue},
				{Label: "Organization", Value: GitHubResourceOrganization}, {Label: "Release", Value: GitHubResourceRelease},
				{Label: "Repository", Value: GitHubResourceRepository}, {Label: "Review", Value: GitHubResourceReview},
				{Label: "User", Value: GitHubResourceUser},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "create",
			Options: []node.PropertyOption{
				{Label: "Create", Value: "create"},
				{Label: "Create Comment (issue)", Value: "createComment"},
				{Label: "Delete (file, release)", Value: "delete"},
				{Label: "Edit (issue, file)", Value: "edit"},
				{Label: "Get", Value: "get"},
				{Label: "Get Many (release, review)", Value: "getAll"},
				{Label: "Get Issues (repository)", Value: "getIssues"},
				{Label: "Get License (repository)", Value: "getLicense"},
				{Label: "Get Profile (repository)", Value: "getProfile"},
				{Label: "Get Pull Requests (repository)", Value: "getPullRequests"},
				{Label: "Get Repositories (user, organization)", Value: "getRepositories"},
				{Label: "Invite (user)", Value: "invite"},
				{Label: "List (file)", Value: "list"},
				{Label: "List Popular Paths (repository)", Value: "listPopularPaths"},
				{Label: "List Referrers (repository)", Value: "listReferrers"},
				{Label: "Lock (issue)", Value: "lock"},
				{Label: "Update (release, review)", Value: "update"},
			},
			Description: "What to do. Each resource offers some of these; the resource in brackets says which.",
		},
		gitHubLocator("owner", "Repository Owner",
			"The user or organization that owns the repository; for Get Repositories, the user or organization whose repositories to list.",
			"octocat", "https://github.com/octocat",
			node.Visibility{Hide: []node.Condition{{Key: "operation", Values: []any{"invite"}}}}),
		gitHubLocator("repository", "Repository Name", "The repository's name, without its owner.",
			"hello-world", "https://github.com/octocat/hello-world",
			node.Visibility{Hide: []node.Condition{
				{Key: "resource", Values: []any{GitHubResourceUser, GitHubResourceOrganization}},
				{Key: "operation", Values: []any{"invite"}},
			}}),

		// Files.
		{
			Key: "filePath", Label: "File Path", Kind: node.PropertyString, Default: "",
			Description:    "The file's path in the repository, such as docs/README.md, with no leading slash. For List, the folder to list; empty lists the top of the repository.",
			DisplayOptions: gitHubShown(file),
		},
		{
			Key: "binaryData", Label: "Binary File", Kind: node.PropertyBoolean, Default: false,
			Description:    "Commit the file held in one of the item's binary fields instead of text typed here.",
			DisplayOptions: gitHubShown(file, "create", "edit"),
		},
		{
			Key: "fileContent", Label: "File Content", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 5},
			Description: "The file's whole new content, as text. It is sent as UTF-8.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{GitHubResourceFile}},
				{Key: "operation", Values: []any{"create", "edit"}},
				{Key: "binaryData", Values: []any{false}},
			}},
		},
		{
			Key: "asBinaryProperty", Label: "As Binary Property", Kind: node.PropertyBoolean, Default: true,
			Description:    "Put the file in a binary field of the item, keeping the item's own JSON, instead of returning GitHub's answer with the content in base64.",
			DisplayOptions: gitHubShown(file, "get"),
		},
		{
			Key: "binaryPropertyName", Label: "Binary Property", Kind: node.PropertyString, Default: "data",
			Description: "The binary field that holds the file to commit, or that receives the file read.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{GitHubResourceFile}},
				{Key: "operation", Values: []any{"create", "edit", "get"}},
			}},
		},
		{
			Key: "commitMessage", Label: "Commit Message", Kind: node.PropertyString, Default: "",
			DisplayOptions: gitHubShown(file, "create", "delete", "edit"),
		},
		{
			Key: "additionalParameters", Label: "Additional Parameters", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				gitHubPeople("author", "Author", "Who wrote the change. GitHub uses the committer, or the token's user, when it is not set."),
				{
					Key: "branch", Label: "Branch", Kind: node.PropertyCollection,
					Fields:         []node.PropertyDefinition{{Key: "branch", Label: "Branch", Kind: node.PropertyString, Default: ""}},
					Description:    "The branch to commit to. The repository's default branch when it is not set.",
					DisplayOptions: gitHubShown(nil, "create", "delete", "edit"),
				},
				gitHubPeople("committer", "Committer", "Who committed the change. The token's user when it is not set."),
				{
					Key: "reference", Label: "Reference", Kind: node.PropertyString, Default: "",
					Description:    "The branch, tag or commit SHA to read the file at. The repository's default branch when it is not set.",
					DisplayOptions: gitHubShown(nil, "get"),
				},
			},
			DisplayOptions: gitHubShown(file, "create", "delete", "edit", "get"),
		},

		// Issues.
		{
			Key: "title", Label: "Title", Kind: node.PropertyString, Required: true,
			DisplayOptions: gitHubShown(issue, "create"),
		},
		{
			Key: "body", Label: "Body", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 5},
			Description: "Markdown. For a review, the review's comment, which Request Changes and Comment need and Update replaces.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{GitHubResourceIssue, GitHubResourceReview}},
				{Key: "operation", Values: []any{"create", "createComment", "update"}},
			}},
		},
	}
	parameters = append(parameters, issueLists(gitHubShown(issue, "create"))...)
	parameters = append(parameters,
		node.PropertyDefinition{
			Key: "issueNumber", Label: "Issue Number", Kind: node.PropertyNumber, Required: true,
			Description:    "The issue's number in the repository, as shown after the # on GitHub.",
			DisplayOptions: gitHubShown(issue, "createComment", "edit", "get", "lock"),
		},
		node.PropertyDefinition{
			Key: "editFields", Label: "Edit Fields", Kind: node.PropertyCollection,
			Fields: editFields, DisplayOptions: gitHubShown(issue, "edit"),
		},
		node.PropertyDefinition{
			Key: "lockReason", Label: "Lock Reason", Kind: node.PropertyOptions, Default: "resolved",
			Options: []node.PropertyOption{
				{Label: "Off-Topic", Value: "off-topic"}, {Label: "Too Heated", Value: "too heated"},
				{Label: "Resolved", Value: "resolved"}, {Label: "Spam", Value: "spam"},
			},
			DisplayOptions: gitHubShown(issue, "lock"),
		},

		// Releases.
		node.PropertyDefinition{
			Key: "releaseTag", Label: "Tag", Kind: node.PropertyString, Required: true,
			Description:    "The tag to release, such as v1.2.0. GitHub creates it at Target Commitish when it does not exist.",
			DisplayOptions: gitHubShown(release, "create"),
		},
		node.PropertyDefinition{
			Key: "release_id", Label: "Release ID", Kind: node.PropertyString, Required: true,
			Description:    "The release's numeric ID, as GitHub's answer for a release gives it in id.",
			DisplayOptions: gitHubShown(release, "delete", "get", "update"),
		},

		// Reviews.
		node.PropertyDefinition{
			Key: "pullRequestNumber", Label: "Pull Request Number", Kind: node.PropertyNumber, Required: true,
			DisplayOptions: gitHubShown(review),
		},
		node.PropertyDefinition{
			Key: "event", Label: "Event", Kind: node.PropertyOptions, Default: "approve",
			Options: []node.PropertyOption{
				{Label: "Approve", Value: "approve"}, {Label: "Request Changes", Value: "requestChanges"},
				{Label: "Comment", Value: "comment"}, {Label: "Pending", Value: "pending"},
			},
			Description:    "What the review does. Pending leaves it unsubmitted, for its author to submit on GitHub.",
			DisplayOptions: gitHubShown(review, "create"),
		},
		node.PropertyDefinition{
			Key: "reviewId", Label: "Review ID", Kind: node.PropertyString, Required: true,
			DisplayOptions: gitHubShown(review, "get", "update"),
		},
		node.PropertyDefinition{
			Key: "additionalFields", Label: "Additional Fields", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "name", Label: "Name", Kind: node.PropertyString, Default: "", DisplayOptions: gitHubShown(release)},
				{Key: "body", Label: "Body", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 5}, DisplayOptions: gitHubShown(release)},
				{Key: "draft", Label: "Draft", Kind: node.PropertyBoolean, Default: false, DisplayOptions: gitHubShown(release)},
				{Key: "prerelease", Label: "Prerelease", Kind: node.PropertyBoolean, Default: false, DisplayOptions: gitHubShown(release)},
				{
					Key: "tag_name", Label: "Tag", Kind: node.PropertyString, Default: "",
					Description: "A new tag for the release.", DisplayOptions: gitHubShown(release, "update"),
				},
				{
					Key: "target_commitish", Label: "Target Commitish", Kind: node.PropertyString, Default: "",
					Description:    "The branch or commit SHA a new tag is made at. The default branch when it is not set.",
					DisplayOptions: gitHubShown(release),
				},
				{
					Key: "commit_id", Label: "Commit ID", Kind: node.PropertyString, Default: "",
					Description:    "The SHA of the commit the review is on. The pull request's latest commit when it is not set.",
					DisplayOptions: gitHubShown(review),
				},
			},
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{GitHubResourceRelease, GitHubResourceReview}},
				{Key: "operation", Values: []any{"create", "update"}},
			}},
		},

		// Users.
		node.PropertyDefinition{
			Key: "organization", Label: "Organization", Kind: node.PropertyString, Required: true,
			Description:    "The organization to invite the person to, by its login.",
			DisplayOptions: gitHubShown(gitHubOne(GitHubResourceUser), "invite"),
		},
		node.PropertyDefinition{
			Key: "email", Label: "Email", Kind: node.PropertyString, Required: true,
			Description:    "The address the invitation is sent to.",
			DisplayOptions: gitHubShown(gitHubOne(GitHubResourceUser), "invite"),
		},

		// Repository listings' filters.
		node.PropertyDefinition{
			Key: "getRepositoryIssuesFilters", Label: "Filters", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "assignee", Label: "Assignee", Kind: node.PropertyString, Default: "", Description: "A login, none for unassigned issues, or * for any."},
				{Key: "creator", Label: "Creator", Kind: node.PropertyString, Default: "", Description: "The login of the person who opened them."},
				{Key: "mentioned", Label: "Mentioned", Kind: node.PropertyString, Default: "", Description: "A login mentioned in them."},
				{Key: "labels", Label: "Labels", Kind: node.PropertyString, Default: "", Description: "Label names separated by commas; an issue must have all of them."},
				{Key: "since", Label: "Updated Since", Kind: node.PropertyDateTime, Default: "", Description: "Only issues updated at or after this time."},
				{
					Key: "state", Label: "State", Kind: node.PropertyOptions, Default: "open",
					Options: []node.PropertyOption{{Label: "All", Value: "all"}, {Label: "Closed", Value: "closed"}, {Label: "Open", Value: "open"}},
				},
				{
					Key: "sort", Label: "Sort", Kind: node.PropertyOptions, Default: "created",
					Options: []node.PropertyOption{{Label: "Created", Value: "created"}, {Label: "Updated", Value: "updated"}, {Label: "Comments", Value: "comments"}},
				},
				{
					Key: "direction", Label: "Direction", Kind: node.PropertyOptions, Default: "desc",
					Options: []node.PropertyOption{{Label: "Ascending", Value: "asc"}, {Label: "Descending", Value: "desc"}},
				},
			},
			Description:    "The repository's issues include its pull requests, as GitHub lists them.",
			DisplayOptions: gitHubShown(repository, "getIssues"),
		},
		node.PropertyDefinition{
			Key: "getRepositoryPullRequestsFilters", Label: "Filters", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{
					Key: "state", Label: "State", Kind: node.PropertyOptions, Default: "open",
					Options: []node.PropertyOption{{Label: "All", Value: "all"}, {Label: "Closed", Value: "closed"}, {Label: "Open", Value: "open"}},
				},
				{Key: "head", Label: "Head", Kind: node.PropertyString, Default: "", Description: "Only pull requests from this branch, written user:branch."},
				{Key: "base", Label: "Base", Kind: node.PropertyString, Default: "", Description: "Only pull requests into this branch."},
				{
					Key: "sort", Label: "Sort", Kind: node.PropertyOptions, Default: "created",
					Options: []node.PropertyOption{
						{Label: "Created", Value: "created"}, {Label: "Updated", Value: "updated"},
						{Label: "Popularity", Value: "popularity"}, {Label: "Long-Running", Value: "long-running"},
					},
				},
				{
					Key: "direction", Label: "Direction", Kind: node.PropertyOptions, Default: "desc",
					Options: []node.PropertyOption{{Label: "Ascending", Value: "asc"}, {Label: "Descending", Value: "desc"}},
				},
			},
			DisplayOptions: gitHubShown(repository, "getPullRequests"),
		},
	)
	parameters = append(parameters, gitHubListingFields()...)

	return node.Definition{
		Type:        GitHubNodeType,
		Version:     workflow.V(1),
		DisplayName: "GitHub",
		Description: "Works with GitHub through its REST API, signing in with a personal access token: issues and their comments, " +
			"files in a repository, releases, pull request reviews, a repository's details and listings, and repositories " +
			"of users and organizations. GitHub Enterprise Server works through the credential's server address.",
		Category:       "Development",
		Group:          []node.NodeGroup{node.GroupOutput},
		Icon:           &node.NodeIcon{Light: "builtin:git-pull-request"},
		IconColor:      "#24292f",
		Subtitle:       "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Credentials:    []node.CredentialRequirement{{Type: GitHubCredentialType, Required: true}},
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     GitHubExecutorID,
		Validate:       validateGitHub,
	}
}

// gitHubRequired names, per resource:operation, the parameters it cannot run
// without. The importer reads the same list, so a node that would fail here
// arrives with a blocking issue naming the field instead.
var gitHubRequired = map[string][]string{
	"issue:create": {"title"}, "issue:createComment": {"issueNumber"}, "issue:edit": {"issueNumber"},
	"issue:get": {"issueNumber"}, "issue:lock": {"issueNumber"},
	"file:create": {"filePath", "commitMessage"}, "file:delete": {"filePath", "commitMessage"},
	"file:edit": {"filePath", "commitMessage"}, "file:get": {"filePath"},
	"release:create": {"releaseTag"}, "release:delete": {"release_id"}, "release:get": {"release_id"}, "release:update": {"release_id"},
	"review:create": {"pullRequestNumber"}, "review:get": {"pullRequestNumber", "reviewId"},
	"review:getAll": {"pullRequestNumber"}, "review:update": {"pullRequestNumber", "reviewId", "body"},
	"user:invite": {"organization", "email"},
}

// GitHubRequiredParameters lists what resource:operation cannot run without,
// beside the owner and repository.
func GitHubRequiredParameters(resource, operation string) []string {
	return append([]string(nil), gitHubRequired[resource+":"+operation]...)
}

// GitHubNeedsOwner and GitHubNeedsRepository say which operations read the
// owner and repository locators.
func GitHubNeedsOwner(resource, operation string) bool {
	return !(resource == GitHubResourceUser && operation == "invite")
}

func GitHubNeedsRepository(resource, operation string) bool {
	return resource != GitHubResourceUser && resource != GitHubResourceOrganization
}

// gitHubLiteral reads a selector as fixed text, with fallback for an absent
// or empty one; literal is false for an expression, which only an item can
// settle.
func gitHubLiteral(parameters map[string]any, key, fallback string) (value string, literal bool) {
	return wordPressLiteral(parameters, key, fallback)
}

func validateGitHub(n workflow.Node) error {
	if authentication, literal := gitHubLiteral(n.Parameters, "authentication", GitHubAccessToken); literal && authentication != GitHubAccessToken {
		return fmt.Errorf("authentication %q is not supported: this node signs in with a personal access token (accessToken) in a githubApi credential", authentication)
	}
	resource, resourceLiteral := gitHubLiteral(n.Parameters, "resource", GitHubResourceIssue)
	if resourceLiteral && gitHubOperations[resource] == nil {
		return fmt.Errorf("resource %q is not supported: use file, issue, organization, release, repository, review or user", resource)
	}
	if !resourceLiteral {
		return nil
	}
	operation, operationLiteral := gitHubLiteral(n.Parameters, "operation", GitHubDefaultOperation(resource))
	if !operationLiteral {
		return nil
	}
	if !GitHubSupports(GitHubAccessToken, resource, operation) {
		return fmt.Errorf("operation %q is not one of the %s resource's: use %s", operation, resource, strings.Join(gitHubOperations[resource], ", "))
	}
	if GitHubNeedsOwner(resource, operation) && !gitHubLocatorSet(n.Parameters["owner"]) {
		return fmt.Errorf("owner is required to %s on the %s resource", operation, resource)
	}
	if GitHubNeedsRepository(resource, operation) && !gitHubLocatorSet(n.Parameters["repository"]) {
		return fmt.Errorf("repository is required to %s on the %s resource", operation, resource)
	}
	for _, key := range GitHubRequiredParameters(resource, operation) {
		if gitHubBlank(n.Parameters[key]) {
			return fmt.Errorf("%s is required to %s on the %s resource", key, operation, resource)
		}
	}
	return nil
}

// gitHubLocatorSet is a locator, or the bare text an older document holds,
// that names something or is an expression.
func gitHubLocatorSet(value any) bool {
	if property.ExpressionMarker(value) {
		return true
	}
	if locator, ok := property.ReadLocator(value); ok && property.ExpressionMarker(locator.Value) {
		return true
	}
	return property.LocatorIsSet(value)
}

// gitHubBlank is an absent value or blank fixed text. An expression is not
// blank: what it gives is only known per item.
func gitHubBlank(value any) bool {
	return wordPressBlank(value)
}
