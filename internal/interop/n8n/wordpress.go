package n8n

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// WordPressNodeType is the WordPress node's canonical type, mirrored from the
// nodes package as every other type here is.
// TestWordPressImportAgreesWithTheNode keeps the two in step.
const WordPressNodeType = "kilasflow.wordpress"

// n8n's defaults for the WordPress node, which an export leaves out.
const (
	wordPressDefaultAuth      = "basicAuth"
	wordPressDefaultResource  = "post"
	wordPressDefaultOperation = "create"
	wordPressDefaultLimit     = 5
)

const wordPressRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not write to the site differently from how it was written"

var (
	wordPressOperationsKnown = map[string]bool{"create": true, "get": true, "getAll": true, "update": true, "delete": true}

	// The parameters the node reads at its top level.
	wordPressTopLevel = map[string]bool{
		"authType": true, "resource": true, "operation": true, "title": true, "postId": true, "pageId": true,
		"additionalFields": true, "updateFields": true, "returnAll": true, "limit": true, "options": true,
	}

	// The fields a post or a page is written with, beside its title.
	wordPressWriteKnown = map[string]map[string]bool{
		"post": {
			"authorId": true, "content": true, "slug": true, "password": true, "status": true, "date": true,
			"commentStatus": true, "pingStatus": true, "format": true, "sticky": true, "categories": true,
			"tags": true, "postTemplate": true,
		},
		"page": {
			"authorId": true, "parent": true, "content": true, "slug": true, "password": true, "status": true,
			"commentStatus": true, "pingStatus": true, "pageTemplate": true, "menuOrder": true, "featuredMediaId": true,
		},
	}

	// The options each read and delete takes.
	wordPressOptionsKnown = map[string]map[string]map[string]bool{
		"post": {
			"get": {"password": true, "context": true},
			"getAll": {
				"after": true, "author": true, "before": true, "categories": true, "context": true,
				"excludedCategories": true, "excludedTags": true, "order": true, "orderBy": true,
				"search": true, "status": true, "sticky": true, "tags": true,
			},
			"delete": {"force": true},
		},
		"page": {
			"get": {"password": true, "context": true},
			"getAll": {
				"after": true, "author": true, "before": true, "context": true, "menuOrder": true,
				"order": true, "orderBy": true, "page": true, "parent": true, "search": true, "status": true,
			},
			"delete": {"force": true},
		},
	}
)

// wordPressInsecure reports a switch to skip certificate checks, where a hand
// written or older export put n8n's credential field on the node itself.
func wordPressInsecure(node Node) bool {
	options, _ := node.Parameters["options"].(map[string]any)
	return wordPressSkipsCertificates(node.Parameters["allowUnauthorizedCerts"]) ||
		wordPressSkipsCertificates(options["allowUnauthorizedCerts"])
}

// wordPressSkipsCertificates reads the switch as n8n could hold it. Only an
// absent switch, false, or the text "false" or nothing leaves the checks on;
// true, "true", an expression or anything else might switch them off when
// it runs, so it is read as switching them off.
func wordPressSkipsCertificates(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		text := strings.TrimSpace(typed)
		return text != "" && !strings.EqualFold(text, "false")
	}
	return true
}

// wordPressIDLists are the fields n8n keeps as a list of IDs picked from the
// site, and the native node as text with the IDs separated by commas.
var wordPressIDLists = map[string]bool{"categories": true, "tags": true, "author": true, "excludedCategories": true, "excludedTags": true}

// wordPressCollections are the collections those fields sit in.
var wordPressCollections = []string{"additionalFields", "updateFields", "options"}

// wordPressIDListsToText writes a list of IDs as the text the native node's
// field holds, "3, 9" for [3, 9]. Only a list of whole numbers, the shape
// n8n's picker saves, is rewritten, so the export can give it back exactly;
// anything else is left as it is, and the node reads a list as well.
func wordPressIDListsToText(parameters map[string]any) {
	for _, collection := range wordPressCollections {
		fields, _ := parameters[collection].(map[string]any)
		for key, value := range fields {
			list, isList := value.([]any)
			if !wordPressIDLists[key] || !isList {
				continue
			}
			parts := make([]string, 0, len(list))
			for _, entry := range list {
				number, isNumber := entry.(float64)
				if !isNumber || number != math.Trunc(number) || math.Abs(number) > 1<<53 {
					parts = nil
					break
				}
				parts = append(parts, strconv.FormatFloat(number, 'f', -1, 64))
			}
			if parts != nil || len(list) == 0 {
				fields[key] = strings.Join(parts, ", ")
			}
		}
	}
}

// wordPressIDListsToLists turns that text back into the list n8n saves, for
// text that is IDs separated by commas or nothing at all. An expression and
// any other text are left as they are.
func wordPressIDListsToLists(parameters map[string]any) {
	for _, collection := range wordPressCollections {
		fields, _ := parameters[collection].(map[string]any)
		for key, value := range fields {
			text, isText := value.(string)
			if !wordPressIDLists[key] || !isText || strings.HasPrefix(text, "=") {
				continue
			}
			list := make([]any, 0)
			if strings.TrimSpace(text) != "" {
				for _, part := range strings.Split(text, ",") {
					number, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
					if err != nil || number > 1<<53 || number < -(1<<53) {
						list = nil
						break
					}
					list = append(list, float64(number))
				}
			}
			if list != nil {
				fields[key] = list
			}
		}
	}
}

// refuseUnsupportedWordPress names what the native node does not do. The user
// resource, OAuth2 sign-in, a field the node does not send and certificate
// checks switched off all arrive as the placeholder: a post written without
// one of its fields, or sent to a site whose certificate was never checked, is
// worse than one that is not written.
func refuseUnsupportedWordPress(node Node) string {
	const runs = "it creates, reads, lists, updates and deletes posts and pages"
	if wordPressInsecure(node) {
		return "this WordPress node skips the site's certificate check (allowUnauthorizedCerts), which KilasFlow never does: give the site a valid certificate" + wordPressRefusalTail
	}
	authentication, authenticationIsExpression := chatSelector(node, "authType", wordPressDefaultAuth)
	if authenticationIsExpression || authentication != wordPressDefaultAuth {
		return "this WordPress node signs in with " + defaultString(authentication, "an expression") +
			", and KilasFlow's WordPress node signs in with an application password (a wordpressApi credential)" + wordPressRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", wordPressDefaultResource)
	if resourceIsExpression {
		return ""
	}
	if wordPressWriteKnown[resource] == nil {
		return fmt.Sprintf("this WordPress node works on the %s resource, which KilasFlow's WordPress node does not: %s", resource, runs) + wordPressRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", wordPressDefaultOperation)
	if operationIsExpression {
		return ""
	}
	if !wordPressOperationsKnown[operation] {
		return fmt.Sprintf("this WordPress node runs %s: %s, which KilasFlow's WordPress node does not: %s", resource, operation, runs) + wordPressRefusalTail
	}
	var unknown []string
	switch operation {
	case "create":
		unknown = unknownKeys(node.Parameters["additionalFields"], wordPressWriteKnown[resource])
	case "update":
		known := map[string]bool{"title": true}
		for key := range wordPressWriteKnown[resource] {
			known[key] = true
		}
		unknown = unknownKeys(node.Parameters["updateFields"], known)
	default:
		unknown = unknownKeys(node.Parameters["options"], wordPressOptionsKnown[resource][operation])
	}
	if len(unknown) > 0 {
		return fmt.Sprintf("this WordPress node sets %s, which KilasFlow's WordPress node does not send for a %s %s",
			strings.Join(unknown, ", "), resource, operation) + wordPressRefusalTail
	}
	return ""
}

// wordPressToKilas carries the parameters across under their own names, with
// every expression marked however deep it sits, and writes down the defaults
// an export leaves out so the native node never leans on sharing them.
func wordPressToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters)+3)
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		value := node.Parameters[key]
		switch {
		case key == "allowUnauthorizedCerts":
			// Only a switch that leaves the checks on reaches here (false,
			// "false" or nothing); anything else is refused. Certificates are
			// always checked, so the switch has nothing to say.
			continue
		case !wordPressTopLevel[key]:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("the WordPress node does not read a parameter named %s, so it was left behind", key),
			})
			continue
		}
		parameters[key] = fromN8NTree(value)
	}
	if options, isMap := parameters["options"].(map[string]any); isMap {
		delete(options, "allowUnauthorizedCerts")
	}
	wordPressIDListsToText(parameters)
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = wordPressDefaultResource
	}
	if _, present := parameters["operation"]; !present {
		parameters["operation"] = wordPressDefaultOperation
	}
	operation, _ := parameters["operation"].(string)
	switch operation {
	case "create":
		if wordPressBlankTitle(node.Parameters["title"]) {
			// n8n will not run a create with no title either. The import does
			// not invent one: the node is kept, and says what it needs.
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "title",
				Reason: "this WordPress create has no title, which WordPress needs; set one before activating",
			})
		}
	case "getAll":
		if _, present := parameters["returnAll"]; !present {
			parameters["returnAll"] = false
		}
		if returnAll, _ := parameters["returnAll"].(bool); !returnAll {
			if _, present := parameters["limit"]; !present {
				parameters["limit"] = float64(wordPressDefaultLimit)
			}
		}
	}
	return parameters, issues
}

// wordPressToN8N writes the parameters back as n8n saves them: expressions
// with their `=`, and n8n's defaults left out, so a workflow that came in from
// n8n goes back out as it was.
func wordPressToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	for key, fallback := range map[string]string{
		"authType": wordPressDefaultAuth, "resource": wordPressDefaultResource, "operation": wordPressDefaultOperation,
	} {
		if parameters[key] == fallback {
			delete(parameters, key)
		}
	}
	if returnAll, isBool := parameters["returnAll"].(bool); isBool && !returnAll {
		delete(parameters, "returnAll")
	}
	if wordPressIsDefaultLimit(parameters["limit"]) {
		delete(parameters, "limit")
	}
	wordPressIDListsToLists(parameters)
	var lossy []Lossy
	if operation, _ := node.Parameters["operation"].(string); operation == "delete" {
		if resource, present := node.Parameters["resource"]; !present || resource == wordPressDefaultResource {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "operation",
				Reason: "n8n's WordPress node lists Delete for pages only: its editor does not offer it for a post, " +
					"so the post delete is written as it is but n8n's editor will not show it among a post's operations",
			})
		}
	}
	return parameters, lossy
}

func wordPressIsDefaultLimit(value any) bool {
	switch typed := value.(type) {
	case float64:
		return typed == wordPressDefaultLimit
	case int:
		return typed == wordPressDefaultLimit
	case int64:
		return typed == wordPressDefaultLimit
	}
	return false
}

// wordPressBlankTitle reports a title that is absent, empty, or an expression
// with nothing in it.
func wordPressBlankTitle(value any) bool {
	if value == nil {
		return true
	}
	text, isText := value.(string)
	return isText && strings.TrimSpace(strings.TrimPrefix(text, "=")) == ""
}
