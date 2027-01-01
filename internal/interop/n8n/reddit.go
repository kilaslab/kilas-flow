package n8n

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// RedditNodeType is the Reddit node's canonical type, mirrored from the nodes
// package. TestRedditImportAgreesWithTheNode keeps the two in step.
const RedditNodeType = "kilasflow.reddit"

const redditDefaultResource = "post"

const redditRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not post, delete or read on Reddit differently from how it was written"

const redditRuns = "it creates, reads, lists, searches and deletes posts; creates, lists, replies to and deletes comments; reads the profile's identity, karma, preferences and trophies; reads and lists subreddits; and reads users"

var (
	// redditDefaultOperation is the operation each resource starts on in
	// n8n's editor, and so the one an export that names none means.
	redditDefaultOperation = map[string]string{
		"post": "create", "postComment": "create", "profile": "get", "subreddit": "get", "user": "get",
	}

	// redditParameters are what each operation reads at its top level,
	// beside resource and operation, and redditCollections the keys of its
	// collections. Every operation n8n's version 1 offers is here; one the
	// node does not run is refused before its parameters are read.
	redditParameters = map[string]map[string]bool{
		"post.create":        {"subreddit": true, "kind": true, "title": true, "text": true, "url": true, "resubmit": true},
		"post.delete":        {"postId": true},
		"post.get":           {"subreddit": true, "postId": true},
		"post.getAll":        {"subreddit": true, "returnAll": true, "limit": true, "filters": true},
		"post.search":        {"location": true, "subreddit": true, "keyword": true, "returnAll": true, "limit": true, "additionalFields": true},
		"postComment.create": {"postId": true, "commentText": true},
		"postComment.getAll": {"subreddit": true, "postId": true, "returnAll": true, "limit": true},
		"postComment.delete": {"commentId": true},
		"postComment.reply":  {"commentId": true, "replyText": true},
		"profile.get":        {"details": true},
		"subreddit.get":      {"content": true, "subreddit": true},
		"subreddit.getAll":   {"trending": true, "returnAll": true, "limit": true, "filters": true},
		"user.get":           {"username": true, "details": true, "returnAll": true, "limit": true},
	}
	redditCollections = map[string]map[string]map[string]bool{
		"post.getAll":      {"filters": {"category": true}},
		"post.search":      {"additionalFields": {"sort": true}},
		"subreddit.getAll": {"filters": {"keyword": true}},
	}

	// redditChoices are the values of each choice the node runs, keyed by
	// operation and then by parameter ("filters.category" for one inside a
	// collection), with n8n's default for an export that leaves it out.
	redditChoices = map[string]map[string]redditChoice{
		"post.create": {"kind": {fallback: "self", values: map[string]bool{"self": true, "link": true},
			missing: "image posts, which upload a picture"}},
		"post.getAll": {"filters.category": {values: map[string]bool{"hot": true, "new": true, "rising": true, "top": true}}},
		"post.search": {
			"location":              {fallback: "subreddit", values: map[string]bool{"subreddit": true, "allReddit": true}},
			"additionalFields.sort": {values: map[string]bool{"comments": true, "hot": true, "new": true, "relevance": true, "top": true}},
		},
		"profile.get": {"details": {fallback: "identity", values: map[string]bool{"identity": true, "karma": true, "prefs": true, "trophies": true},
			missing: "the blocked users, friends and saved items of the profile"}},
		"subreddit.get": {"content": {fallback: "about", values: map[string]bool{"about": true, "rules": true}}},
		"user.get": {"details": {fallback: "about", values: map[string]bool{
			"about": true, "overview": true, "submitted": true, "comments": true, "gilded": true,
		}}},
	}
)

// redditChoice is one choice parameter: n8n's default and the values the
// node runs, and, for a value n8n offers that the node does not, what it is.
type redditChoice struct {
	fallback string
	values   map[string]bool
	missing  string
}

// redditSelection reads the resource and operation, with the defaults an
// export leaves out written in.
func redditSelection(node Node) (resource, operation string, expression bool) {
	resource, resourceIsExpression := chatSelector(node, "resource", redditDefaultResource)
	if resourceIsExpression {
		return resource, "", true
	}
	operation, operationIsExpression := chatSelector(node, "operation", redditDefaultOperation[resource])
	return resource, operation, operationIsExpression
}

// refuseUnsupportedReddit names what the native node does not do. A version
// other than 1, a resource or operation it lacks, a choice value it does not
// run or a parameter it would not honour arrives as the placeholder: a post
// made somewhere else, or a listing read differently, is worse than none.
func refuseUnsupportedReddit(node Node) string {
	if node.TypeVersion != 0 && node.TypeVersion != 1 {
		return fmt.Sprintf("this Reddit node is version %v, and KilasFlow's Reddit node reads version 1's parameters", node.TypeVersion) + redditRefusalTail
	}
	resource, operation, expression := redditSelection(node)
	if expression {
		// The names an expression picks among are the node's own, so it
		// picks as it does in n8n, and one the node lacks fails at run time
		// with an error that names it. Its parameters are those of every
		// operation, read as the operation picked needs them.
		return refuseRedditKeys(node, "any operation", redditAllParameters(), redditAllCollections())
	}
	selected := resource + "." + operation
	if _, runs := redditParameters[selected]; !runs {
		return fmt.Sprintf("this Reddit node runs %s: %s, which KilasFlow's Reddit node does not: %s", resource, operation, redditRuns) + redditRefusalTail
	}
	if refusal := refuseRedditKeys(node, resource+" "+operation, redditParameters[selected], redditCollections[selected]); refusal != "" {
		return refusal
	}
	names := make([]string, 0, len(redditChoices[selected]))
	for name := range redditChoices[selected] {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		choice := redditChoices[selected][name]
		value, present := redditChoiceValue(node.Parameters, name)
		if !present {
			continue
		}
		text, isText := value.(string)
		if isText && strings.HasPrefix(text, "=") {
			// Checked at run time, where a value the node lacks is an error.
			continue
		}
		if !isText || !choice.values[text] {
			what := choice.missing
			if what == "" {
				what = fmt.Sprintf("%s %v", name, value)
			}
			return fmt.Sprintf("this Reddit node sets %s to %v for %s %s, and KilasFlow's Reddit node does not run %s: %s",
				name, value, resource, operation, what, redditRuns) + redditRefusalTail
		}
	}
	return ""
}

func refuseRedditKeys(node Node, described string, parameters map[string]bool, collections map[string]map[string]bool) string {
	var unknown []string
	for key := range node.Parameters {
		if key != "resource" && key != "operation" && !parameters[key] {
			unknown = append(unknown, key)
		}
	}
	for collection, allowed := range collections {
		for _, key := range unknownKeys(node.Parameters[collection], allowed) {
			unknown = append(unknown, collection+"."+key)
		}
	}
	if len(unknown) == 0 {
		return ""
	}
	sort.Strings(unknown)
	return fmt.Sprintf("this Reddit node sets %s, which KilasFlow's Reddit node does not read for %s: %s",
		strings.Join(unknown, ", "), described, redditRuns) + redditRefusalTail
}

func redditAllParameters() map[string]bool {
	all := map[string]bool{}
	for _, parameters := range redditParameters {
		for key := range parameters {
			all[key] = true
		}
	}
	return all
}

func redditAllCollections() map[string]map[string]bool {
	all := map[string]map[string]bool{}
	for _, collections := range redditCollections {
		for collection, keys := range collections {
			if all[collection] == nil {
				all[collection] = map[string]bool{}
			}
			for key := range keys {
				all[collection][key] = true
			}
		}
	}
	return all
}

// redditChoiceValue reads a choice, top level or "collection.key".
func redditChoiceValue(parameters map[string]any, name string) (any, bool) {
	if collection, key, nested := strings.Cut(name, "."); nested {
		options, _ := parameters[collection].(map[string]any)
		value, present := options[key]
		return value, present
	}
	value, present := parameters[name]
	return value, present
}

// redditToKilas carries version 1's parameters across under their own names,
// writing down the resource, the operation and the choices an export leaves
// out, so the imported node reads as what n8n ran.
func redditToKilas(node Node) (map[string]any, []Unsupported) {
	resource, operation, expression := redditSelection(node)
	parameters := make(map[string]any, len(node.Parameters)+3)
	for _, key := range sortedKeys(node.Parameters) {
		parameters[key] = fromN8NTree(node.Parameters[key])
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = resource
	}
	if !expression {
		parameters["operation"] = operation
		for name, choice := range redditChoices[resource+"."+operation] {
			if _, present := parameters[name]; !present && choice.fallback != "" {
				parameters[name] = choice.fallback
			}
		}
	}
	return parameters, make([]Unsupported, 0)
}

// redditToN8N writes the parameters back as n8n's version 1 saves them:
// expressions with their `=`, and the resource, operation and choices left
// out where they are n8n's defaults.
func redditToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	resource, _ := parameters["resource"].(string)
	if resource == redditDefaultResource {
		delete(parameters, "resource")
	}
	if resource == "" {
		resource = redditDefaultResource
	}
	operation, isText := parameters["operation"].(string)
	if !isText {
		return parameters, nil
	}
	if strings.HasPrefix(resource, "=") || strings.HasPrefix(operation, "=") {
		return parameters, nil
	}
	if selected := resource + "." + operation; redditParameters[selected] != nil {
		keepRead(parameters, redditParameters[selected], redditCollections[selected])
	}
	if operation == redditDefaultOperation[resource] {
		delete(parameters, "operation")
	}
	for name, choice := range redditChoices[resource+"."+operation] {
		if value, _ := parameters[name].(string); choice.fallback != "" && value == choice.fallback {
			delete(parameters, name)
		}
	}
	if details, present := parameters["details"]; present && details == "" {
		delete(parameters, "details")
	}
	return parameters, nil
}
