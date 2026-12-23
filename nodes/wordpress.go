package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The WordPress node. It reads and writes the posts and pages of a WordPress
// site through the site's own REST API (/wp-json/wp/v2), signing in with an
// application password over HTTP basic auth. Parameter names, option values
// and collection shapes are those of n8n's WordPress node at version 1, so an
// imported workflow runs with its parameters as they were written.
const (
	WordPressExecutorID = "core.wordpress"
	WordPressNodeType   = "kilasflow.wordpress"
	// WordPressCredentialType is n8n's credential name, so an import asks for
	// a credential of the name it was authored against.
	WordPressCredentialType = "wordpressApi"
	// WordPressBasicAuth is the one authentication the node signs in with.
	// n8n's other choice, OAuth2 through WordPress.com, is not implemented.
	WordPressBasicAuth = "basicAuth"
)

// The resources and operations, by n8n's value strings.
const (
	WordPressResourcePost = "post"
	WordPressResourcePage = "page"

	WordPressOperationCreate = "create"
	WordPressOperationGet    = "get"
	WordPressOperationGetAll = "getAll"
	WordPressOperationUpdate = "update"
	WordPressOperationDelete = "delete"
)

// wordPressOperations are the operations both resources run.
var wordPressOperations = map[string]bool{
	WordPressOperationCreate: true, WordPressOperationGet: true, WordPressOperationGetAll: true,
	WordPressOperationUpdate: true, WordPressOperationDelete: true,
}

// wordPressResources are the resources the node works on. n8n's third, the
// site's users, is not implemented.
var wordPressResources = map[string]bool{WordPressResourcePost: true, WordPressResourcePage: true}

// wordPressShown is a rule that shows a property for some resources and
// operations; an empty list leaves that key unconstrained.
func wordPressShown(resources []string, operations ...string) node.Visibility {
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

var (
	wordPressPostOnly = []string{WordPressResourcePost}
	wordPressPageOnly = []string{WordPressResourcePage}
)

// wordPressStatusOptions are WordPress's publishing states, which a post and a
// page share.
func wordPressStatusOptions() []node.PropertyOption {
	return []node.PropertyOption{
		{Label: "Draft", Value: "draft"},
		{Label: "Future", Value: "future"},
		{Label: "Pending", Value: "pending"},
		{Label: "Private", Value: "private"},
		{Label: "Publish", Value: "publish"},
	}
}

func wordPressOpenClosed() []node.PropertyOption {
	return []node.PropertyOption{{Label: "Open", Value: "open"}, {Label: "Closed", Value: "closed"}}
}

func wordPressContextOptions() []node.PropertyOption {
	return []node.PropertyOption{{Label: "View", Value: "view"}, {Label: "Embed", Value: "embed"}, {Label: "Edit", Value: "edit"}}
}

// wordPressTemplateField is the theme template a post or page is shown with.
// n8n keeps it in a one-entry fixed collection whose switch only chose between
// a free-text box and a list of Elementor's template names; the value sent is
// the template text either way.
func wordPressTemplateField(key string, resources []string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: "Template", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: false},
		Groups: []node.PropertyGroup{{
			Key: "values", Label: "Values",
			Fields: []node.PropertyDefinition{
				{
					Key: "elementor", Label: "Elementor template", Kind: node.PropertyBoolean, Default: true,
					Description: "Whether the site uses the Elementor page builder. It only changes the hint below; the template text is sent either way.",
				},
				{
					Key: "template", Label: "Template", Kind: node.PropertyString, Default: "",
					Description: "The theme file to show it with. Once this collection is added the template is always sent, and empty puts back the theme's standard template; Elementor's are " +
						"elementor_canvas, elementor_header_footer and elementor_theme.",
				},
			},
		}},
		DisplayOptions: wordPressShown(resources),
	}
}

// wordPressWriteFields are the fields create sends beside the title, and update
// sends beside the ID. Update adds the title itself.
func wordPressWriteFields(update bool) []node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{
			Key: "authorId", Label: "Author ID", Kind: node.PropertyString,
			Description: "The ID of the WordPress user to credit, a whole number of at least 1.",
		},
	}
	if update {
		fields = append(fields, node.PropertyDefinition{Key: "title", Label: "Title", Kind: node.PropertyString, Default: ""})
	}
	fields = append(fields,
		node.PropertyDefinition{
			Key: "parent", Label: "Parent ID", Kind: node.PropertyNumber,
			Description: "The ID of the page this one sits under, a whole number of at least 1.", DisplayOptions: wordPressShown(wordPressPageOnly),
		},
		node.PropertyDefinition{Key: "content", Label: "Content", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 5}},
		node.PropertyDefinition{
			Key: "slug", Label: "Slug", Kind: node.PropertyString, Default: "",
			Description: "The name in its address, unique among its kind.",
		},
		node.PropertyDefinition{
			Key: "password", Label: "Password", Kind: node.PropertyString, Default: "",
			TypeOptions: &node.TypeOptions{Password: true},
			Description: "A password readers must give to see the content. Not the credential's password.",
		},
		node.PropertyDefinition{Key: "status", Label: "Status", Kind: node.PropertyOptions, Default: "draft", Options: wordPressStatusOptions()},
		node.PropertyDefinition{
			Key: "date", Label: "Date", Kind: node.PropertyDateTime, Default: "",
			Description: "When it is published, in the site's time zone.", DisplayOptions: wordPressShown(wordPressPostOnly),
		},
		node.PropertyDefinition{Key: "commentStatus", Label: "Comment status", Kind: node.PropertyOptions, Default: "open", Options: wordPressOpenClosed()},
		node.PropertyDefinition{Key: "pingStatus", Label: "Ping status", Kind: node.PropertyOptions, Default: "open", Options: wordPressOpenClosed()},
		node.PropertyDefinition{
			Key: "format", Label: "Format", Kind: node.PropertyOptions, Default: "standard",
			Options: []node.PropertyOption{
				{Label: "Aside", Value: "aside"}, {Label: "Audio", Value: "audio"}, {Label: "Chat", Value: "chat"},
				{Label: "Gallery", Value: "gallery"}, {Label: "Image", Value: "image"}, {Label: "Link", Value: "link"},
				{Label: "Quote", Value: "quote"}, {Label: "Standard", Value: "standard"}, {Label: "Status", Value: "status"},
				{Label: "Video", Value: "video"},
			},
			DisplayOptions: wordPressShown(wordPressPostOnly),
		},
		node.PropertyDefinition{
			Key: "sticky", Label: "Sticky", Kind: node.PropertyBoolean, Default: false,
			Description:    "Keep the post at the top of the front page. Only true is sent, so this cannot unstick a post.",
			DisplayOptions: wordPressShown(wordPressPostOnly),
		},
		node.PropertyDefinition{
			Key: "categories", Label: "Category IDs", Kind: node.PropertyString, Default: "",
			Description:    "The IDs of the categories to file it under, separated by commas, or an expression that gives them as a list or as comma-separated text.",
			DisplayOptions: wordPressShown(wordPressPostOnly),
		},
		node.PropertyDefinition{
			Key: "tags", Label: "Tag IDs", Kind: node.PropertyString, Default: "",
			Description:    "The IDs of the tags to give it, separated by commas, or an expression that gives them as a list or as comma-separated text.",
			DisplayOptions: wordPressShown(wordPressPostOnly),
		},
		wordPressTemplateField("postTemplate", wordPressPostOnly),
		wordPressTemplateField("pageTemplate", wordPressPageOnly),
		node.PropertyDefinition{
			Key: "menuOrder", Label: "Menu order", Kind: node.PropertyNumber, Default: 0,
			Description: "Where the page sits among its siblings.", DisplayOptions: wordPressShown(wordPressPageOnly),
		},
		node.PropertyDefinition{
			Key: "featuredMediaId", Label: "Featured media ID", Kind: node.PropertyNumber,
			Description: "The ID of the media item to feature, a whole number of at least 1.", DisplayOptions: wordPressShown(wordPressPageOnly),
		},
	)
	return fields
}

// wordPressOptionFields are the read and delete options. Each is shown for the
// operations, and where it differs the resource, that take it.
func wordPressOptionFields() []node.PropertyDefinition {
	listing := WordPressOperationGetAll
	return []node.PropertyDefinition{
		{
			Key: "password", Label: "Password", Kind: node.PropertyString, Default: "",
			TypeOptions:    &node.TypeOptions{Password: true},
			Description:    "The password of a password-protected post or page.",
			DisplayOptions: wordPressShown(nil, WordPressOperationGet),
		},
		{
			Key: "context", Label: "Context", Kind: node.PropertyOptions, Default: "view", Options: wordPressContextOptions(),
			Description:    "Which of its fields WordPress returns. Edit needs a user allowed to edit it.",
			DisplayOptions: wordPressShown(nil, WordPressOperationGet, listing),
		},
		{
			Key: "after", Label: "After", Kind: node.PropertyDateTime, Default: "",
			Description: "Only those published after this date.", DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "before", Label: "Before", Kind: node.PropertyDateTime, Default: "",
			Description: "Only those published before this date.", DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "author", Label: "Author IDs", Kind: node.PropertyString, Default: "",
			Description: "Only those by these users: their IDs, separated by commas, or an expression that gives them.", DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "categories", Label: "Category IDs", Kind: node.PropertyString, Default: "",
			Description: "Only posts in these categories: their IDs, separated by commas, or an expression that gives them.", DisplayOptions: wordPressShown(wordPressPostOnly, listing),
		},
		{
			Key: "excludedCategories", Label: "Exclude category IDs", Kind: node.PropertyString, Default: "",
			Description: "Leave out posts in these categories: their IDs, separated by commas, or an expression that gives them.", DisplayOptions: wordPressShown(wordPressPostOnly, listing),
		},
		{
			Key: "tags", Label: "Tag IDs", Kind: node.PropertyString, Default: "",
			Description: "Only posts with these tags: their IDs, separated by commas, or an expression that gives them.", DisplayOptions: wordPressShown(wordPressPostOnly, listing),
		},
		{
			Key: "excludedTags", Label: "Exclude tag IDs", Kind: node.PropertyString, Default: "",
			Description: "Leave out posts with these tags: their IDs, separated by commas, or an expression that gives them.", DisplayOptions: wordPressShown(wordPressPostOnly, listing),
		},
		{
			Key: "sticky", Label: "Sticky", Kind: node.PropertyBoolean, Default: false,
			Description: "Only sticky posts.", DisplayOptions: wordPressShown(wordPressPostOnly, listing),
		},
		{
			Key: "menuOrder", Label: "Menu order", Kind: node.PropertyNumber, Default: 0,
			Description: "Only pages with this menu order.", DisplayOptions: wordPressShown(wordPressPageOnly, listing),
		},
		{
			Key: "parent", Label: "Parent ID", Kind: node.PropertyNumber,
			Description: "Only pages under this page: its ID, a whole number of at least 1.", DisplayOptions: wordPressShown(wordPressPageOnly, listing),
		},
		{
			Key: "page", Label: "Page", Kind: node.PropertyNumber, Default: 1,
			Description: "Which page of results to start from when not returning all.", DisplayOptions: wordPressShown(wordPressPageOnly, listing),
		},
		{
			Key: "order", Label: "Order", Kind: node.PropertyOptions, Default: "desc",
			Options:        []node.PropertyOption{{Label: "Ascending", Value: "asc"}, {Label: "Descending", Value: "desc"}},
			DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "orderBy", Label: "Order by", Kind: node.PropertyOptions, Default: "id",
			Options: []node.PropertyOption{
				{Label: "Author", Value: "author"}, {Label: "Date", Value: "date"}, {Label: "ID", Value: "id"},
				{Label: "Include", Value: "include"}, {Label: "Include slugs", Value: "include_slugs"},
				{Label: "Modified", Value: "modified"}, {Label: "Parent", Value: "parent"},
				{Label: "Relevance", Value: "relevance"}, {Label: "Slug", Value: "slug"}, {Label: "Title", Value: "title"},
			},
			DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "search", Label: "Search", Kind: node.PropertyString, Default: "",
			Description: "Only those matching this text.", DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "status", Label: "Status", Kind: node.PropertyOptions, Default: "publish", Options: wordPressStatusOptions(),
			Description: "Only those in this state.", DisplayOptions: wordPressShown(nil, listing),
		},
		{
			Key: "force", Label: "Force", Kind: node.PropertyBoolean, Default: false,
			Description:    "Delete it for good instead of moving it to the trash.",
			DisplayOptions: wordPressShown(nil, WordPressOperationDelete),
		},
	}
}

func wordPressNode() node.Definition {
	byID := []string{WordPressOperationGet, WordPressOperationUpdate, WordPressOperationDelete}
	return node.Definition{
		Type:        WordPressNodeType,
		Version:     workflow.V(1),
		DisplayName: "WordPress",
		Description: "Creates, updates, gets, lists and deletes the posts and pages of a WordPress site through its REST API, " +
			"signing in with an application password. Users, media and comments are not in this node.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:newspaper"},
		IconColor:   "#21759b",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: WordPressCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "authType", Label: "Authentication", Kind: node.PropertyOptions, Default: WordPressBasicAuth,
				Options:     []node.PropertyOption{{Label: "Application password", Value: WordPressBasicAuth}},
				Description: "Basic auth with an application password; WordPress.com's OAuth2 is not supported.",
			},
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: WordPressResourcePost,
				Options: []node.PropertyOption{{Label: "Post", Value: WordPressResourcePost}, {Label: "Page", Value: WordPressResourcePage}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: WordPressOperationCreate,
				Options: []node.PropertyOption{
					{Label: "Create", Value: WordPressOperationCreate},
					{Label: "Delete", Value: WordPressOperationDelete},
					{Label: "Get", Value: WordPressOperationGet},
					{Label: "Get many", Value: WordPressOperationGetAll},
					{Label: "Update", Value: WordPressOperationUpdate},
				},
			},
			{
				Key: "title", Label: "Title", Kind: node.PropertyString, Required: true,
				DisplayOptions: wordPressShown(nil, WordPressOperationCreate),
			},
			{
				Key: "postId", Label: "Post ID", Kind: node.PropertyString, Required: true,
				DisplayOptions: wordPressShown(wordPressPostOnly, byID...),
			},
			{
				Key: "pageId", Label: "Page ID", Kind: node.PropertyString, Required: true,
				DisplayOptions: wordPressShown(wordPressPageOnly, byID...),
			},
			{
				Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
				Fields: wordPressWriteFields(false), DisplayOptions: wordPressShown(nil, WordPressOperationCreate),
			},
			{
				Key: "updateFields", Label: "Update fields", Kind: node.PropertyCollection,
				Fields: wordPressWriteFields(true), DisplayOptions: wordPressShown(nil, WordPressOperationUpdate),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				Description:    "Read every match, a hundred to a request, instead of stopping at the limit.",
				DisplayOptions: wordPressShown(nil, WordPressOperationGetAll),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 5,
				Description: "The most to return.",
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{WordPressOperationGetAll}},
					{Key: "returnAll", Values: []any{false}},
				}},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields:         wordPressOptionFields(),
				DisplayOptions: wordPressShown(nil, WordPressOperationGet, WordPressOperationGetAll, WordPressOperationDelete),
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     WordPressExecutorID,
		Validate:       validateWordPress,
	}
}

// wordPressLiteral reads a selector as fixed text, with fallback for an absent
// or empty one; literal is false for an expression, which only an item can
// settle.
func wordPressLiteral(parameters map[string]any, key, fallback string) (value string, literal bool) {
	raw, present := parameters[key]
	if !present || raw == nil {
		return fallback, true
	}
	text, isText := raw.(string)
	if !isText {
		return "", false
	}
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "=") || strings.Contains(text, "{{") {
		return "", false
	}
	if text == "" {
		return fallback, true
	}
	return text, true
}

// WordPressSupports reports whether the node runs an authentication, resource
// and operation. The importer asks before it maps a node here.
func WordPressSupports(authentication, resource, operation string) bool {
	return authentication == WordPressBasicAuth && wordPressResources[resource] && wordPressOperations[operation]
}

func validateWordPress(n workflow.Node) error {
	if authentication, literal := wordPressLiteral(n.Parameters, "authType", WordPressBasicAuth); literal && authentication != WordPressBasicAuth {
		return fmt.Errorf("authType %q is not supported: this node signs in with an application password (basicAuth) and a wordpressApi credential", authentication)
	}
	resource, resourceLiteral := wordPressLiteral(n.Parameters, "resource", WordPressResourcePost)
	if resourceLiteral && !wordPressResources[resource] {
		return fmt.Errorf("resource %q is not supported: this node works on posts and pages", resource)
	}
	operation, operationLiteral := wordPressLiteral(n.Parameters, "operation", WordPressOperationCreate)
	if operationLiteral && !wordPressOperations[operation] {
		return fmt.Errorf("operation %q is not supported: use create, get, getAll, update or delete", operation)
	}
	if !resourceLiteral || !operationLiteral {
		return nil
	}
	switch operation {
	case WordPressOperationCreate:
		if wordPressBlank(n.Parameters["title"]) {
			return fmt.Errorf("title is required to create a %s", resource)
		}
	case WordPressOperationGet, WordPressOperationUpdate, WordPressOperationDelete:
		key := wordPressIDKey(resource)
		if wordPressBlank(n.Parameters[key]) {
			return fmt.Errorf("%s is required to %s a %s", key, operation, resource)
		}
	}
	return nil
}

// wordPressBlank is an absent value or blank fixed text. An expression is not
// blank: what it gives is only known per item.
func wordPressBlank(value any) bool {
	if property.ExpressionMarker(value) {
		return false
	}
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	}
	return false
}

// wordPressIDKey is the parameter that holds the ID of the object a resource's
// get, update and delete act on.
func wordPressIDKey(resource string) string {
	if resource == WordPressResourcePage {
		return "pageId"
	}
	return "postId"
}
