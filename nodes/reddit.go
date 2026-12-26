package nodes

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Reddit node. It reads and writes posts and comments, reads subreddits,
// users and the signed-in account's profile, through Reddit's OAuth API
// (https://oauth.reddit.com), signed with the access token of a
// redditOAuth2Api credential connected with Connect.
//
// Parameter names, option values and collection shapes are those of n8n's
// Reddit node at version 1, so an imported workflow runs with its parameters
// as they were written.
const (
	RedditExecutorID = "core.reddit"
	RedditNodeType   = "kilasflow.reddit"
	// RedditCredentialType is n8n's credential name, so an import asks for a
	// credential of the name it was authored against.
	RedditCredentialType = "redditOAuth2Api"
)

// The resources, operations and choices the node runs, by n8n's value strings.
const (
	RedditResourcePost        = "post"
	RedditResourcePostComment = "postComment"
	RedditResourceProfile     = "profile"
	RedditResourceSubreddit   = "subreddit"
	RedditResourceUser        = "user"

	RedditOperationCreate = "create"
	RedditOperationDelete = "delete"
	RedditOperationGet    = "get"
	RedditOperationGetAll = "getAll"
	RedditOperationReply  = "reply"
	RedditOperationSearch = "search"

	// RedditDefaultResource is the resource a node that names none works on.
	RedditDefaultResource = RedditResourcePost
)

// redditOperations are the operations each resource runs here.
var redditOperations = map[string]map[string]bool{
	RedditResourcePost: {
		RedditOperationCreate: true, RedditOperationDelete: true, RedditOperationGet: true,
		RedditOperationGetAll: true, RedditOperationSearch: true,
	},
	RedditResourcePostComment: {
		RedditOperationCreate: true, RedditOperationGetAll: true, RedditOperationDelete: true, RedditOperationReply: true,
	},
	RedditResourceProfile:   {RedditOperationGet: true},
	RedditResourceSubreddit: {RedditOperationGet: true, RedditOperationGetAll: true},
	RedditResourceUser:      {RedditOperationGet: true},
}

// redditDefaultOperation is the operation each resource starts on in n8n's
// editor, and so the one an export that names none means.
var redditDefaultOperation = map[string]string{
	RedditResourcePost:        RedditOperationCreate,
	RedditResourcePostComment: RedditOperationCreate,
	RedditResourceProfile:     RedditOperationGet,
	RedditResourceSubreddit:   RedditOperationGet,
	RedditResourceUser:        RedditOperationGet,
}

// The choices inside an operation the node runs. n8n's image posts, and its
// blocked users, friends and saved profile details, are not among them.
var (
	redditPostKinds      = map[string]bool{"self": true, "link": true}
	redditPostCategories = map[string]bool{"hot": true, "new": true, "rising": true, "top": true}
	redditSearchSorts    = map[string]bool{"comments": true, "hot": true, "new": true, "relevance": true, "top": true}
	redditSearchPlaces   = map[string]bool{"subreddit": true, "allReddit": true}
	redditProfileDetails = map[string]bool{"identity": true, "karma": true, "prefs": true, "trophies": true}
	redditUserDetails    = map[string]bool{"about": true, "overview": true, "submitted": true, "comments": true, "gilded": true}
	redditSubredditParts = map[string]bool{"about": true, "rules": true}
)

// RedditSupports reports whether the node runs an operation of a resource.
// The importer asks it before mapping a node.
func RedditSupports(resource, operation string) bool {
	return redditOperations[resource][operation]
}

// RedditDefaultOperation is the operation a resource runs when the node names
// none.
func RedditDefaultOperation(resource string) string {
	return redditDefaultOperation[resource]
}

// RedditSupportsChoice reports whether the node runs one value of a choice
// parameter: kind (a post's), category (a listing's), sort (a search's),
// location (a search's), details (a profile's or, with user set, a user's)
// and content (a subreddit's).
func RedditSupportsChoice(resource, parameter, value string) bool {
	switch parameter {
	case "kind":
		return redditPostKinds[value]
	case "category":
		return redditPostCategories[value]
	case "sort":
		return redditSearchSorts[value]
	case "location":
		return redditSearchPlaces[value]
	case "details":
		if resource == RedditResourceUser {
			return redditUserDetails[value]
		}
		return redditProfileDetails[value]
	case "content":
		return redditSubredditParts[value]
	}
	return false
}

func redditNode() node.Definition {
	posts := []string{RedditResourcePost}
	comments := []string{RedditResourcePostComment}
	subreddits := []string{RedditResourceSubreddit}
	users := []string{RedditResourceUser}
	parameters := []node.PropertyDefinition{
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: RedditDefaultResource,
			Options: []node.PropertyOption{
				{Label: "Post", Value: RedditResourcePost},
				{Label: "Post comment", Value: RedditResourcePostComment},
				{Label: "Profile", Value: RedditResourceProfile},
				{Label: "Subreddit", Value: RedditResourceSubreddit},
				{Label: "User", Value: RedditResourceUser},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: RedditOperationCreate,
			Options: offeredBy(operationLists(redditOperations), []node.PropertyOption{
				{Label: "Create", Value: RedditOperationCreate},
				{Label: "Delete", Value: RedditOperationDelete},
				{Label: "Get", Value: RedditOperationGet},
				{Label: "Get many", Value: RedditOperationGetAll},
				{Label: "Reply", Value: RedditOperationReply},
				{Label: "Search", Value: RedditOperationSearch},
			}),
		},
		// --- Posts -----------------------------------------------------------
		{
			Key: "location", Label: "Location", Kind: node.PropertyOptions, Default: "subreddit",
			Options: []node.PropertyOption{
				{Label: "All Reddit", Value: "allReddit"},
				{Label: "Subreddit", Value: "subreddit"},
			},
			Description: "Search one subreddit, or the whole of Reddit.", DisplayOptions: outlookShown(posts, RedditOperationSearch),
		},
		{
			Key: "subreddit", Label: "Subreddit", Kind: node.PropertyString, Default: "",
			Description: "The subreddit's name, without r/. A search of All Reddit ignores it.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{RedditResourcePost, RedditResourcePostComment, RedditResourceSubreddit}},
				{Key: "operation", Values: []any{RedditOperationCreate, RedditOperationGet, RedditOperationGetAll, RedditOperationSearch}},
			}},
		},
		{
			Key: "kind", Label: "Kind", Kind: node.PropertyOptions, Default: "self",
			Options: []node.PropertyOption{
				{Label: "Text post", Value: "self"},
				{Label: "Link post", Value: "link"},
			},
			DisplayOptions: outlookShown(posts, RedditOperationCreate),
		},
		{
			Key: "title", Label: "Title", Kind: node.PropertyString, Default: "", Required: true,
			Description: "The post's title, up to 300 characters.", DisplayOptions: outlookShown(posts, RedditOperationCreate),
		},
		{
			Key: "url", Label: "URL", Kind: node.PropertyString, Default: "",
			Description: "The address a link post points to.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{RedditResourcePost}}, {Key: "operation", Values: []any{RedditOperationCreate}},
				{Key: "kind", Values: []any{"link"}},
			}},
		},
		{
			Key: "text", Label: "Text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 5}, Default: "",
			Description: "The body of a text post, in Markdown.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{RedditResourcePost}}, {Key: "operation", Values: []any{RedditOperationCreate}},
				{Key: "kind", Values: []any{"self"}},
			}},
		},
		{
			Key: "resubmit", Label: "Resubmit", Kind: node.PropertyBoolean, Default: false,
			Description: "Post the link even if it was posted to the subreddit before; otherwise Reddit refuses it.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{RedditResourcePost}}, {Key: "operation", Values: []any{RedditOperationCreate}},
				{Key: "kind", Values: []any{"link"}},
			}},
		},
		{
			Key: "postId", Label: "Post ID", Kind: node.PropertyString, Default: "",
			Description: "The post's ID, as in its address: /r/<subreddit>/comments/<post ID>/<title>. A t3_ prefix is read as well.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{RedditResourcePost, RedditResourcePostComment}},
				{Key: "operation", Values: []any{RedditOperationCreate, RedditOperationDelete, RedditOperationGet, RedditOperationGetAll}},
			}},
		},
		{
			Key: "keyword", Label: "Keyword", Kind: node.PropertyString, Default: "",
			Description: "What to search for.", DisplayOptions: outlookShown(posts, RedditOperationSearch),
		},
		// --- Comments --------------------------------------------------------
		{
			Key: "commentText", Label: "Comment text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4}, Default: "",
			Description: "The comment, in Markdown.", DisplayOptions: outlookShown(comments, RedditOperationCreate),
		},
		{
			Key: "commentId", Label: "Comment ID", Kind: node.PropertyString, Default: "",
			Description:    "The comment's ID. A t1_ prefix is read as well.",
			DisplayOptions: outlookShown(comments, RedditOperationDelete, RedditOperationReply),
		},
		{
			Key: "replyText", Label: "Reply text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4}, Default: "",
			Description: "The reply, in Markdown.", DisplayOptions: outlookShown(comments, RedditOperationReply),
		},
		// --- Profile, subreddits and users ------------------------------------
		{
			Key: "content", Label: "Content", Kind: node.PropertyOptions, Default: "about",
			Options: []node.PropertyOption{
				{Label: "About", Value: "about"},
				{Label: "Rules", Value: "rules"},
			},
			DisplayOptions: outlookShown(subreddits, RedditOperationGet),
		},
		{
			Key: "trending", Label: "Trending", Kind: node.PropertyBoolean, Default: false,
			Description:    "List the subreddits Reddit marks as trending instead of the popular ones or those matching a keyword.",
			DisplayOptions: outlookShown(subreddits, RedditOperationGetAll),
		},
		{
			Key: "username", Label: "Username", Kind: node.PropertyString, Default: "",
			Description: "The user's name, without u/.", DisplayOptions: outlookShown(users, RedditOperationGet),
		},
		{
			// n8n keeps a profile's and a user's details under one key, with
			// a default of its own for each; an empty value is that default.
			Key: "details", Label: "Details", Kind: node.PropertyOptions, Default: "",
			Options: []node.PropertyOption{
				{Label: "About (user)", Value: "about"},
				{Label: "Comments (user)", Value: "comments"},
				{Label: "Gilded (user)", Value: "gilded"},
				{Label: "Identity (profile)", Value: "identity"},
				{Label: "Karma (profile)", Value: "karma"},
				{Label: "Overview (user)", Value: "overview"},
				{Label: "Preferences (profile)", Value: "prefs"},
				{Label: "Submissions (user)", Value: "submitted"},
				{Label: "Trophies (profile)", Value: "trophies"},
			},
			Description: "What to read. Profile: identity (when empty), karma, prefs or trophies of the signed-in account. " +
				"User: about (when empty), comments, gilded, overview or submitted.",
			DisplayOptions: outlookShown([]string{RedditResourceProfile, RedditResourceUser}, RedditOperationGet),
		},
	}
	// One Return All and one Limit serve every listing. The editor's
	// conditions are an OR within a key, so they name the operations, and an
	// operation that lists nothing (Profile Get, a user's About) ignores them.
	listings := node.Visibility{Show: []node.Condition{
		{Key: "operation", Values: []any{RedditOperationGetAll, RedditOperationSearch, RedditOperationGet}},
		{Key: "resource", Values: []any{RedditResourcePost, RedditResourcePostComment, RedditResourceSubreddit, RedditResourceUser}},
	}}
	limited := node.Visibility{Show: append(append([]node.Condition{}, listings.Show...), node.Condition{Key: "returnAll", Values: []any{false}})}
	parameters = append(parameters,
		node.PropertyDefinition{
			Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
			Description: fmt.Sprintf("Read every result, %d to a request, instead of stopping at the limit. ", redditPageSize) +
				"Post Get many and Search, Post comment Get many, Subreddit Get many and User Get (but About) only.",
			DisplayOptions: listings,
		},
		node.PropertyDefinition{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: redditDefaultLimit,
			Description: "The most to return.", DisplayOptions: limited,
		},
	)
	parameters = append(parameters,
		node.PropertyDefinition{
			Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{
					Key: "category", Label: "Category", Kind: node.PropertyOptions, Default: "top",
					Options: []node.PropertyOption{
						{Label: "Hot posts", Value: "hot"},
						{Label: "New posts", Value: "new"},
						{Label: "Rising posts", Value: "rising"},
						{Label: "Top posts", Value: "top"},
					},
					Description: "The order a subreddit's posts are read in. Without it, Reddit's own order for the subreddit, hot.",
				},
				{
					Key: "keyword", Label: "Keyword", Kind: node.PropertyString, Default: "",
					Description: "Subreddits matching this; without it, the popular ones. Subreddit Get many only.",
				},
			},
			DisplayOptions: outlookShown(nil, RedditOperationGetAll),
		},
		node.PropertyDefinition{
			Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{
					Key: "sort", Label: "Sort", Kind: node.PropertyOptions, Default: "relevance",
					Options: []node.PropertyOption{
						{Label: "Comments", Value: "comments"},
						{Label: "Hot", Value: "hot"},
						{Label: "New", Value: "new"},
						{Label: "Relevance", Value: "relevance"},
						{Label: "Top", Value: "top"},
					},
				},
			},
			DisplayOptions: outlookShown(posts, RedditOperationSearch),
		},
	)
	return node.Definition{
		Type:        RedditNodeType,
		Version:     workflow.V(1),
		DisplayName: "Reddit",
		Description: "Creates, reads, searches and deletes posts, writes, reads and deletes comments, " +
			"and reads subreddits, users and the signed-in account, through Reddit's API with a Reddit OAuth2 credential.",
		Category:       "Communication",
		Group:          []node.NodeGroup{node.GroupOutput},
		Icon:           &node.NodeIcon{Light: "builtin:message-square-quote"},
		IconColor:      "#FF4500",
		Subtitle:       "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Credentials:    []node.CredentialRequirement{{Type: RedditCredentialType, Required: true}},
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     RedditExecutorID,
		Validate:       validateReddit,
	}
}

func validateReddit(n workflow.Node) error {
	resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", RedditDefaultResource)
	if resourceLiteral && redditOperations[resource] == nil {
		return fmt.Errorf("resource %q is not supported: this node works on posts, post comments, the profile, subreddits and users", resource)
	}
	operation, operationLiteral := outlookLiteral(n.Parameters, "operation", redditDefaultOperation[resource])
	if !resourceLiteral || !operationLiteral {
		return nil
	}
	if !RedditSupports(resource, operation) {
		return fmt.Errorf("operation %q of resource %q is not supported", operation, resource)
	}
	return nil
}
