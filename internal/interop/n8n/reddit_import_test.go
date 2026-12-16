package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const redditN8NType = "n8n-nodes-base.reddit"

// The importer mirrors the node's type and passes only what the node runs,
// with n8n's defaults for what an export leaves out.
func TestRedditImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.RedditNodeType != nodes.RedditNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.RedditNodeType, nodes.RedditNodeType)
	}
	for resource, operations := range map[string][]string{
		"post": {"create", "delete", "get", "getAll", "search"}, "postComment": {"create", "getAll", "delete", "reply"},
		"profile": {"get"}, "subreddit": {"get", "getAll"}, "user": {"get"},
	} {
		for _, operation := range operations {
			if !nodes.RedditSupports(resource, operation) {
				t.Errorf("the importer passes %s.%s, which the node does not run", resource, operation)
			}
		}
	}
	for resource, operation := range map[string]string{"post": "create", "postComment": "create", "profile": "get", "subreddit": "get", "user": "get"} {
		if got := nodes.RedditDefaultOperation(resource); got != operation {
			t.Errorf("the node starts %s on %q, and n8n on %q", resource, got, operation)
		}
	}
	for _, choice := range []struct {
		resource, parameter string
		values              []string
	}{
		{"post", "kind", []string{"self", "link"}},
		{"post", "category", []string{"hot", "new", "rising", "top"}},
		{"post", "sort", []string{"comments", "hot", "new", "relevance", "top"}},
		{"post", "location", []string{"subreddit", "allReddit"}},
		{"profile", "details", []string{"identity", "karma", "prefs", "trophies"}},
		{"user", "details", []string{"about", "overview", "submitted", "comments", "gilded"}},
		{"subreddit", "content", []string{"about", "rules"}},
	} {
		for _, value := range choice.values {
			if !nodes.RedditSupportsChoice(choice.resource, choice.parameter, value) {
				t.Errorf("the importer passes %s %s %q, which the node does not run", choice.resource, choice.parameter, value)
			}
		}
	}
	for _, refused := range []struct{ resource, parameter, value string }{
		{"post", "kind", "image"}, {"profile", "details", "saved"}, {"profile", "details", "friends"}, {"profile", "details", "blockedUsers"},
	} {
		if nodes.RedditSupportsChoice(refused.resource, refused.parameter, refused.value) {
			t.Errorf("the node now runs %s %s %q: let the importer pass it", refused.resource, refused.parameter, refused.value)
		}
	}
}

func redditValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.RedditNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Reddit node is not registered")
	}
	return definition.Validate(imported)
}

// Every operation's version 1 shape imports as the native node with nothing
// blocking, writes down the defaults an export left out, and goes back out as
// it came.
func TestRedditShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		want             map[string]any
	}{
		{
			name:       "a text post by default",
			parameters: `{"subreddit":"selfhosted","title":"={{ $json.title }}","text":"={{ $json.body }}"}`,
			want:       map[string]any{"resource": "post", "operation": "create", "kind": "self", "subreddit": "selfhosted"},
		},
		{
			name:       "a link post",
			parameters: `{"subreddit":"golang","kind":"link","title":"A release","url":"={{ $json.link }}","resubmit":true}`,
			want:       map[string]any{"operation": "create", "kind": "link", "resubmit": true},
		},
		{
			name:       "delete a post",
			parameters: `{"operation":"delete","postId":"={{ $json.id }}"}`,
			want:       map[string]any{"resource": "post", "operation": "delete"},
		},
		{
			name:       "get a post",
			parameters: `{"operation":"get","subreddit":"golang","postId":"abc123"}`,
			want:       map[string]any{"operation": "get", "postId": "abc123"},
		},
		{
			name:       "the newest posts of a subreddit",
			parameters: `{"operation":"getAll","subreddit":"n8n","limit":10,"filters":{"category":"new"}}`,
			want:       map[string]any{"operation": "getAll", "limit": 10.0, "filters": map[string]any{"category": "new"}},
		},
		{
			name:       "every post of a subreddit",
			parameters: `{"operation":"getAll","subreddit":"n8n","returnAll":true}`,
			want:       map[string]any{"operation": "getAll", "returnAll": true},
		},
		{
			name:       "search a subreddit",
			parameters: `{"operation":"search","subreddit":"automation","keyword":"workflow","limit":25,"additionalFields":{"sort":"new"}}`,
			want:       map[string]any{"operation": "search", "location": "subreddit", "keyword": "workflow"},
		},
		{
			name:       "search all of Reddit",
			parameters: `{"operation":"search","location":"allReddit","keyword":"={{ $json.topic }}","returnAll":true}`,
			want:       map[string]any{"operation": "search", "location": "allReddit"},
		},
		{
			name:       "comment on a post",
			parameters: `{"resource":"postComment","postId":"abc123","commentText":"Thanks"}`,
			want:       map[string]any{"resource": "postComment", "operation": "create"},
		},
		{
			name:       "a post's comments",
			parameters: `{"resource":"postComment","operation":"getAll","subreddit":"golang","postId":"abc123","limit":5}`,
			want:       map[string]any{"operation": "getAll", "limit": 5.0},
		},
		{
			name:       "reply to a comment",
			parameters: `{"resource":"postComment","operation":"reply","commentId":"c1","replyText":"={{ $json.reply }}"}`,
			want:       map[string]any{"operation": "reply", "commentId": "c1"},
		},
		{
			name:       "delete a comment",
			parameters: `{"resource":"postComment","operation":"delete","commentId":"c1"}`,
			want:       map[string]any{"operation": "delete"},
		},
		{
			name:       "the profile's identity by default",
			parameters: `{"resource":"profile"}`,
			want:       map[string]any{"resource": "profile", "operation": "get", "details": "identity"},
		},
		{
			name:       "the profile's karma",
			parameters: `{"resource":"profile","details":"karma"}`,
			want:       map[string]any{"details": "karma"},
		},
		{
			name:       "a subreddit's rules",
			parameters: `{"resource":"subreddit","content":"rules","subreddit":"golang"}`,
			want:       map[string]any{"resource": "subreddit", "operation": "get", "content": "rules"},
		},
		{
			name:       "a subreddit's about by default",
			parameters: `{"resource":"subreddit","subreddit":"golang"}`,
			want:       map[string]any{"content": "about"},
		},
		{
			name:       "trending subreddits",
			parameters: `{"resource":"subreddit","operation":"getAll","trending":true}`,
			want:       map[string]any{"operation": "getAll", "trending": true},
		},
		{
			name:       "subreddits by keyword",
			parameters: `{"resource":"subreddit","operation":"getAll","limit":3,"filters":{"keyword":"homelab"}}`,
			want:       map[string]any{"filters": map[string]any{"keyword": "homelab"}},
		},
		{
			name:       "a user's about by default",
			parameters: `{"resource":"user","username":"spez"}`,
			want:       map[string]any{"resource": "user", "operation": "get", "details": "about"},
		},
		{
			name:       "a user's submissions",
			parameters: `{"resource":"user","username":"spez","details":"submitted","returnAll":true}`,
			want:       map[string]any{"details": "submitted", "returnAll": true},
		},
		{
			name:       "an operation picked by an expression",
			parameters: `{"resource":"postComment","operation":"={{ $json.op }}","commentId":"c1","replyText":"Thanks"}`,
			want:       map[string]any{"resource": "postComment", "operation": outlookExpression("{{ $json.op }}")},
		},
		{
			name:       "a choice picked by an expression",
			parameters: `{"resource":"user","username":"spez","details":"={{ $json.part }}"}`,
			want:       map[string]any{"operation": "get"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, redditN8NType, 1, test.parameters)
			if imported.Type != nodes.RedditNodeType || imported.TypeVersion.Float() != 1 {
				t.Fatalf("imported as %s@%v, want %s@1: %+v", imported.Type, imported.TypeVersion, nodes.RedditNodeType, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if err := redditValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != redditN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s@%v, want @1", exported.Type, exported.TypeVersion)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// What the node does not do arrives as the placeholder, with a blocking issue
// that names it, never as a node that would run something else.
func TestRedditRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		version          float64
		reason           string
	}{
		{"an image post", `{"subreddit":"pics","kind":"image","title":"A photo","url":"https://example.com/a.png"}`, 1, "image posts"},
		{"saved items", `{"resource":"profile","details":"saved"}`, 1, "saved items"},
		{"friends", `{"resource":"profile","details":"friends"}`, 1, "friends"},
		{"blocked users", `{"resource":"profile","details":"blockedUsers"}`, 1, "blocked users"},
		{"an operation the node lacks", `{"resource":"post","operation":"update","postId":"abc"}`, 1, "post: update"},
		{"a resource the node lacks", `{"resource":"message","operation":"send"}`, 1, "message: send"},
		{"a parameter it does not read", `{"operation":"getAll","subreddit":"n8n","nsfw":true}`, 1, "sets nsfw"},
		{"an option it does not read", `{"operation":"search","keyword":"x","subreddit":"n8n","additionalFields":{"sort":"new","time":"week"}}`, 1, "additionalFields.time"},
		{"a category it does not read", `{"operation":"getAll","subreddit":"n8n","filters":{"category":"controversial"}}`, 1, "filters.category"},
		{"a sort it does not read", `{"operation":"search","keyword":"x","subreddit":"n8n","additionalFields":{"sort":"random"}}`, 1, "additionalFields.sort"},
		{"another sign-in", `{"authentication":"redditApi","resource":"profile"}`, 1, "sets authentication"},
		{"another version", `{"resource":"profile"}`, 2, "version 2"},
		{"an expression's unknown parameter", `{"resource":"={{ $json.r }}","flair":"x"}`, 1, "sets flair"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, redditN8NType, test.version, test.parameters)
			if imported.Type == nodes.RedditNodeType {
				t.Fatalf("imported as the native node: %#v", imported.Parameters)
			}
			blocking := blockingFor(result, "Legacy")
			if len(blocking) == 0 {
				t.Fatalf("no blocking issue: %+v", result.Unsupported)
			}
			found := false
			for _, issue := range blocking {
				if strings.Contains(issue.Reason, test.reason) {
					found = true
				}
			}
			if !found {
				t.Errorf("blocking issues = %+v, want one naming %q", blocking, test.reason)
			}
		})
	}
}

// The shape the template library uses: a schedule reads a subreddit's top
// posts, a filter keeps the popular ones, and a second Reddit node posts a
// link to each. It imports with nothing to do but attach the Reddit
// credential each Reddit node names, and compiles once one is attached.
func TestRedditTemplateShapedWorkflowImportsReadyToAttachACredential(t *testing.T) {
	t.Parallel()
	catalog := registry(t)
	result, err := n8n.Import([]byte(`{
	  "name": "Reddit digest",
	  "nodes": [
	    {"id":"a","name":"Every morning","type":"n8n-nodes-base.scheduleTrigger","typeVersion":1.2,"position":[0,0],
	     "parameters":{"rule":{"interval":[{"field":"cronExpression","expression":"0 8 * * *"}]}}},
	    {"id":"b","name":"Top posts","type":"n8n-nodes-base.reddit","typeVersion":1,"position":[220,0],
	     "parameters":{"operation":"getAll","subreddit":"selfhosted","limit":25,"filters":{"category":"top"}},
	     "credentials":{"redditOAuth2Api":{"id":"4","name":"Reddit account"}}},
	    {"id":"c","name":"Popular","type":"n8n-nodes-base.filter","typeVersion":2.2,"position":[440,0],
	     "parameters":{"conditions":{"combinator":"and","options":{"caseSensitive":true},"conditions":[
	       {"leftValue":"={{ $json.ups }}","rightValue":100,"operator":{"type":"number","operation":"gt"}}]}}},
	    {"id":"d","name":"Share","type":"n8n-nodes-base.reddit","typeVersion":1,"position":[660,0],
	     "parameters":{"subreddit":"kilastest","kind":"link","title":"={{ $json.title }}","url":"={{ 'https://www.reddit.com' + $json.permalink }}"},
	     "credentials":{"redditOAuth2Api":{"id":"4","name":"Reddit account"}}}
	  ],
	  "connections": {
	    "Every morning": {"main": [[{"node":"Top posts","type":"main","index":0}]]},
	    "Top posts": {"main": [[{"node":"Popular","type":"main","index":0}]]},
	    "Popular": {"main": [[{"node":"Share","type":"main","index":0}]]}
	  }
	}`), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	reddit := 0
	for _, node := range result.Document.Nodes {
		if node.Type != nodes.RedditNodeType {
			continue
		}
		reddit++
		definition, found := catalog.Lookup(node.Type, node.TypeVersion)
		if !found || !containsAll(definition.RequiredCredentials, credentials.RedditOAuthType) {
			t.Errorf("%s does not take a %s credential: %#v", node.Name, credentials.RedditOAuthType, definition.RequiredCredentials)
		}
	}
	if reddit != 2 {
		t.Fatalf("imported %d Reddit nodes, want 2", reddit)
	}
	if _, known := credentials.Default().Get(credentials.RedditOAuthType); !known {
		t.Fatalf("%s is not a registered credential type", credentials.RedditOAuthType)
	}
	credentialIssues := 0
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking && issue.Field == "credentials" && strings.Contains(issue.Reason, credentials.RedditOAuthType) {
			credentialIssues++
			continue
		}
		t.Errorf("issue on %s: %s %s: %s", issue.NodeName, issue.Severity, issue.Field, issue.Reason)
	}
	if credentialIssues != 2 {
		t.Errorf("credential issues = %d, want one for each Reddit node", credentialIssues)
	}
	document := result.Document
	document.ID = "wf_reddit"
	for index := range document.Nodes {
		if document.Nodes[index].Type == nodes.RedditNodeType {
			document.Nodes[index].Credentials = map[string]string{credentials.RedditOAuthType: "cred"}
		}
	}
	if _, err := workflow.Compile(document, catalog); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
}
