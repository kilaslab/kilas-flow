package n8n_test

// The GitHub mapping. Each shape below was written here to match a shape n8n
// saves for its GitHub node at versions 1 and 1.1; none is copied from a
// template, and the expressions are this file's own.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const gitHubN8NType = "n8n-nodes-base.github"

// The adapter's own tables are the node's: the type, each resource's
// operations with n8n's default first, and what each operation needs.
func TestGitHubImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.GitHubNodeType != nodes.GitHubNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.GitHubNodeType, nodes.GitHubNodeType)
	}
	resources := map[string][]string{
		"issue": {"create", "createComment", "edit", "get", "lock"}, "file": {"create", "delete", "edit", "get", "list"},
		"repository": {"getIssues", "get", "getLicense", "getProfile", "getPullRequests", "listPopularPaths", "listReferrers"},
		"release":    {"create", "delete", "get", "getAll", "update"}, "review": {"create", "get", "getAll", "update"},
		"user": {"getRepositories", "invite"}, "organization": {"getRepositories"},
	}
	for resource, operations := range resources {
		if got := nodes.GitHubDefaultOperation(resource); got != operations[0] {
			t.Errorf("%s: the node's default is %q, the adapter's %q", resource, got, operations[0])
		}
		for _, operation := range operations {
			if !nodes.GitHubSupports("accessToken", resource, operation) {
				t.Errorf("the node does not run %s: %s", resource, operation)
			}
			// What the import blocks on is what the node refuses: an
			// operation with every field but one set imports with one
			// blocking issue naming it.
			for _, missing := range nodes.GitHubRequiredParameters(resource, operation) {
				parameters := map[string]any{"resource": resource, "operation": operation,
					"owner":      map[string]any{"__rl": true, "mode": "name", "value": "octo"},
					"repository": map[string]any{"__rl": true, "mode": "name", "value": "hello"}}
				for _, other := range nodes.GitHubRequiredParameters(resource, operation) {
					if other != missing {
						parameters[other] = "1"
					}
				}
				_, result := importNode(t, gitHubN8NType, 1.1, gitHubJSON(t, parameters))
				blocking := blockingFor(result, "Legacy")
				if len(blocking) != 1 || blocking[0].Field != missing {
					t.Errorf("%s: %s without %s: blocking = %+v", resource, operation, missing, blocking)
				}
			}
		}
	}
	if nodes.GitHubSupports("accessToken", "issue", "getAll") || nodes.GitHubSupports("oAuth2", "issue", "create") {
		t.Error("the node claims an operation the adapter refuses")
	}
}

func gitHubValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.GitHubNodeType, workflow.V(1))
	if !found {
		t.Fatal("the GitHub node is not registered")
	}
	return definition.Validate(imported)
}

func gitHubJSON(t *testing.T, parameters map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(parameters)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func ghLocator(mode, value any) map[string]any {
	return map[string]any{"__rl": true, "mode": mode, "value": value}
}

func ghExpression(text string) map[string]any {
	return map[string]any{"mode": "expression", "value": text}
}

// Every shape n8n 1.1 saves imports as the native node with nothing
// blocking, carries its expressions as expressions however deep they sit,
// writes down the defaults the export left out, and goes back out as it came.
func TestGitHubShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	const repo = `"owner":{"__rl":true,"mode":"name","value":"octo"},"repository":{"__rl":true,"mode":"name","value":"hello"}`
	for _, test := range []struct {
		name       string
		parameters string
		want       map[string]any
	}{
		{
			name:       "an issue at every default",
			parameters: `{` + repo + `,"title":"={{ $json.subject }}","body":"Reported by {{ $json.from }}"}`,
			want: map[string]any{
				"authentication": "accessToken", "resource": "issue", "operation": "create",
				"title": ghExpression("{{ $json.subject }}"), "body": "Reported by {{ $json.from }}",
				"owner": ghLocator("name", "octo"), "repository": ghLocator("name", "hello"),
			},
		},
		{
			name:       "an issue with labels and assignees",
			parameters: `{` + repo + `,"title":"Bug","labels":[{"label":"bug"},{"label":"={{ $json.area }}"}],"assignees":[{"assignee":"octo"}]}`,
			want:       map[string]any{"labels": []any{"bug", ghExpression("{{ $json.area }}")}, "assignees": []any{"octo"}},
		},
		{
			name: "an issue edited",
			parameters: `{` + repo + `,"operation":"edit","issueNumber":"={{ $json.number }}",` +
				`"editFields":{"state":"closed","state_reason":"completed","labels":[{"label":"done"}],"body":"="}}`,
			want: map[string]any{"editFields": map[string]any{
				"state": "closed", "state_reason": "completed", "labels": []any{"done"}, "body": ghExpression(""),
			}},
		},
		{
			name:       "a comment by URL",
			parameters: `{"owner":{"__rl":true,"mode":"url","value":"https://github.com/octo"},"repository":{"__rl":true,"mode":"url","value":"https://github.com/octo/hello"},"operation":"createComment","issueNumber":7,"body":"Thanks"}`,
			want:       map[string]any{"owner": ghLocator("url", "https://github.com/octo"), "issueNumber": 7.0},
		},
		{
			name:       "an issue locked",
			parameters: `{` + repo + `,"operation":"lock","issueNumber":"3","lockReason":"spam"}`,
			want:       map[string]any{"operation": "lock", "lockReason": "spam"},
		},
		{
			name:       "an issue read",
			parameters: `{` + repo + `,"operation":"get","issueNumber":"={{ $json.n }}"}`,
			want:       map[string]any{"issueNumber": ghExpression("{{ $json.n }}")},
		},
		{
			name: "a file created from a binary field on a branch",
			parameters: `{` + repo + `,"resource":"file","filePath":"={{ $json.path }}","binaryData":true,"binaryPropertyName":"doc","commitMessage":"Add",` +
				`"additionalParameters":{"branch":{"branch":"dev"},"author":{"name":"Ada","email":"ada@example.com"}}}`,
			want: map[string]any{"resource": "file", "operation": "create", "additionalParameters": map[string]any{
				"branch": map[string]any{"branch": "dev"}, "author": map[string]any{"name": "Ada", "email": "ada@example.com"},
			}},
		},
		{
			name:       "a file edited from text",
			parameters: `{` + repo + `,"resource":"file","operation":"edit","filePath":"a.md","fileContent":"={{ $json.text }}","commitMessage":"={{ $json.msg }}"}`,
			want:       map[string]any{"fileContent": ghExpression("{{ $json.text }}"), "commitMessage": ghExpression("{{ $json.msg }}")},
		},
		{
			name:       "a file deleted",
			parameters: `{` + repo + `,"resource":"file","operation":"delete","filePath":"a.md","commitMessage":"Remove","additionalParameters":{}}`,
			want:       map[string]any{"operation": "delete"},
		},
		{
			name:       "a file read into a binary field at a reference",
			parameters: `{` + repo + `,"resource":"file","operation":"get","filePath":"docs/a.md","additionalParameters":{"reference":"v2"}}`,
			want:       map[string]any{"additionalParameters": map[string]any{"reference": "v2"}},
		},
		{
			name:       "a file read as GitHub's answer",
			parameters: `{` + repo + `,"resource":"file","operation":"get","filePath":"a.md","asBinaryProperty":false}`,
			want:       map[string]any{"asBinaryProperty": false},
		},
		{
			name:       "a folder listed",
			parameters: `{` + repo + `,"resource":"file","operation":"list","filePath":"docs"}`,
			want:       map[string]any{"operation": "list", "filePath": "docs"},
		},
		{
			name:       "issues listed at n8n's defaults",
			parameters: `{` + repo + `,"resource":"repository","getRepositoryIssuesFilters":{}}`,
			want:       map[string]any{"operation": "getIssues", "returnAll": false, "limit": 50.0},
		},
		{
			name:       "issues listed with filters",
			parameters: `{` + repo + `,"resource":"repository","limit":5,"getRepositoryIssuesFilters":{"state":"all","labels":"bug","since":"2026-01-01T00:00:00Z"}}`,
			want:       map[string]any{"limit": 5.0, "getRepositoryIssuesFilters": map[string]any{"state": "all", "labels": "bug", "since": "2026-01-01T00:00:00Z"}},
		},
		{
			name:       "every pull request",
			parameters: `{` + repo + `,"resource":"repository","operation":"getPullRequests","returnAll":true,"getRepositoryPullRequestsFilters":{"state":"closed"}}`,
			want:       map[string]any{"returnAll": true},
		},
		{
			name:       "the repository, its license, profile and traffic",
			parameters: `{` + repo + `,"resource":"repository","operation":"listReferrers"}`,
			want:       map[string]any{"operation": "listReferrers"},
		},
		{
			name:       "a release drafted",
			parameters: `{` + repo + `,"resource":"release","releaseTag":"={{ $json.tag }}","additionalFields":{"draft":true,"name":"v1","target_commitish":"main"}}`,
			want:       map[string]any{"operation": "create", "additionalFields": map[string]any{"draft": true, "name": "v1", "target_commitish": "main"}},
		},
		{
			name:       "a release updated",
			parameters: `{` + repo + `,"resource":"release","operation":"update","release_id":"12","additionalFields":{"tag_name":"v2","prerelease":false}}`,
			want:       map[string]any{"release_id": "12"},
		},
		{
			name:       "releases listed",
			parameters: `{` + repo + `,"resource":"release","operation":"getAll","limit":10}`,
			want:       map[string]any{"returnAll": false, "limit": 10.0},
		},
		{
			name:       "a review requesting changes",
			parameters: `{` + repo + `,"resource":"review","pullRequestNumber":4,"event":"requestChanges","body":"Rename it","additionalFields":{"commit_id":"abc"}}`,
			want:       map[string]any{"operation": "create", "event": "requestChanges"},
		},
		{
			name:       "a review approving at n8n's default event",
			parameters: `{` + repo + `,"resource":"review","pullRequestNumber":4,"additionalFields":{}}`,
			want:       map[string]any{"operation": "create"},
		},
		{
			name:       "a review updated",
			parameters: `{` + repo + `,"resource":"review","operation":"update","pullRequestNumber":4,"reviewId":"9","body":"Better"}`,
			want:       map[string]any{"reviewId": "9"},
		},
		{
			name:       "a user's repositories",
			parameters: `{"resource":"user","owner":{"__rl":true,"mode":"name","value":"octo"},"returnAll":true}`,
			want:       map[string]any{"operation": "getRepositories", "returnAll": true},
		},
		{
			name:       "an invitation",
			parameters: `{"resource":"user","operation":"invite","organization":"acme","email":"={{ $json.email }}"}`,
			want:       map[string]any{"organization": "acme", "email": ghExpression("{{ $json.email }}")},
		},
		{
			name:       "an organization's repositories",
			parameters: `{"resource":"organization","owner":{"__rl":true,"mode":"url","value":"https://github.com/acme"}}`,
			want:       map[string]any{"operation": "getRepositories", "returnAll": false, "limit": 50.0},
		},
		{
			name:       "an owner from an expression",
			parameters: `{"owner":{"__rl":true,"mode":"name","value":"={{ $json.org }}"},"repository":{"__rl":true,"mode":"name","value":"hello"},"title":"x"}`,
			want:       map[string]any{"owner": ghLocator("name", ghExpression("{{ $json.org }}"))},
		},
		{
			name:       "an operation chosen per item",
			parameters: `{` + repo + `,"operation":"={{ $json.op }}","issueNumber":"1"}`,
			want:       map[string]any{"operation": ghExpression("{{ $json.op }}")},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, gitHubN8NType, 1.1, test.parameters)
			// The node keeps n8n's version, which resolves to the native 1.
			if imported.Type != nodes.GitHubNodeType || imported.TypeVersion.Float() != 1.1 {
				t.Fatalf("imported as %s@%v, want %s@1.1", imported.Type, imported.TypeVersion, nodes.GitHubNodeType)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if _, present := imported.Parameters["limit"]; present && imported.Parameters["returnAll"] == true {
				t.Error("a limit was written for a listing that returns all")
			}
			if err := gitHubValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != gitHubN8NType || exported.TypeVersion != 1.1 {
				t.Errorf("exported as %s@%v", exported.Type, exported.TypeVersion)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// Version 1 keeps the owner and the repository as text, and n8n's picker
// keeps the name it was picked by in list mode beside what it showed. Both
// import as the name, which the node reads, and export as version 1.1's
// locators in name mode: the picker's display fields are left behind.
func TestGitHubReadsVersionOneTextAndThePickersListMode(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version          float64
		parameters       string
		owner, repo      any
		exportedLocators map[string]any
	}{
		{
			1, `{"owner":"octo","repository":"={{ $json.repo }}","title":"x"}`,
			ghLocator("name", "octo"), ghLocator("name", ghExpression("{{ $json.repo }}")),
			map[string]any{"owner": map[string]any{"__rl": true, "mode": "name", "value": "octo"},
				"repository": map[string]any{"__rl": true, "mode": "name", "value": "={{ $json.repo }}"}},
		},
		{
			1.1, `{"owner":{"__rl":true,"mode":"list","value":"octo","cachedResultName":"octo","cachedResultUrl":"https://github.com/octo"},` +
				`"repository":{"__rl":true,"mode":"list","value":"hello","cachedResultName":"hello","cachedResultUrl":"https://github.com/octo/hello"},"title":"x"}`,
			ghLocator("name", "octo"), ghLocator("name", "hello"),
			map[string]any{"owner": map[string]any{"__rl": true, "mode": "name", "value": "octo"},
				"repository": map[string]any{"__rl": true, "mode": "name", "value": "hello"}},
		},
	} {
		imported, result := importNode(t, gitHubN8NType, test.version, test.parameters)
		if imported.Type != nodes.GitHubNodeType || len(blockingFor(result, "Legacy")) > 0 {
			t.Fatalf("%s: imported as %s with %+v", test.parameters, imported.Type, blockingFor(result, "Legacy"))
		}
		if !reflect.DeepEqual(imported.Parameters["owner"], test.owner) || !reflect.DeepEqual(imported.Parameters["repository"], test.repo) {
			t.Errorf("%s: owner %#v, repository %#v", test.parameters, imported.Parameters["owner"], imported.Parameters["repository"])
		}
		if err := gitHubValidate(t, imported); err != nil {
			t.Errorf("%s: %v", test.parameters, err)
		}
		exported := exportedLegacyNode(t, result)
		if exported.TypeVersion != 1.1 {
			t.Errorf("%s: exported at %v, want 1.1", test.parameters, exported.TypeVersion)
		}
		for key, want := range test.exportedLocators {
			if !reflect.DeepEqual(exported.Parameters[key], want) {
				t.Errorf("%s: exported %s = %#v, want %#v", test.parameters, key, exported.Parameters[key], want)
			}
		}
	}
}

// OAuth2 is not refused: GitHub's API is the same with a token, so the node
// imports set to Access Token with a blocking issue that says to attach one,
// beside the issue every credential gets. The export writes the token, which
// is what the node now runs with.
func TestGitHubImportsOAuth2SetToAToken(t *testing.T) {
	t.Parallel()
	fixture := `{
	  "name": "OAuth",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Legacy","type":"n8n-nodes-base.github","typeVersion":1.1,"position":[220,0],
	     "parameters":{"authentication":"oAuth2","owner":{"__rl":true,"mode":"name","value":"octo"},"repository":{"__rl":true,"mode":"name","value":"hello"},"title":"x"},
	     "credentials":{"githubOAuth2Api":{"id":"9","name":"GitHub OAuth"}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Legacy","type":"main","index":0}]]}}
	}`
	result := importFixture(t, fixture)
	imported := nodeByName(result.Document, "Legacy")
	if imported.Type != nodes.GitHubNodeType || imported.Parameters["authentication"] != "accessToken" {
		t.Fatalf("imported as %s with authentication %v", imported.Type, imported.Parameters["authentication"])
	}
	fields := map[string]string{}
	for _, issue := range blockingFor(result, "Legacy") {
		fields[issue.Field] = issue.Reason
	}
	if reason := fields["authentication"]; !strings.Contains(reason, "OAuth2") || !strings.Contains(reason, "access token") {
		t.Errorf("authentication issue = %q", reason)
	}
	if _, present := fields["credentials"]; !present || len(fields) != 2 {
		t.Errorf("blocking = %v, want the authentication and the credential", fields)
	}
	if err := gitHubValidate(t, imported); err != nil {
		t.Errorf("the node refuses what was imported: %v", err)
	}
	if exported := exportedLegacyNode(t, result); exported.Parameters["authentication"] != nil {
		t.Errorf("exported authentication = %v, want n8n's default left out", exported.Parameters["authentication"])
	}
}

// What the native node does not do arrives as the placeholder, with the
// reason naming it, and goes back out as n8n wrote it.
func TestGitHubRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	const repo = `"owner":"octo","repository":"hello"`
	for _, test := range []struct{ parameters, want string }{
		{`{` + repo + `,"resource":"gist"}`, "gist resource"},
		{`{` + repo + `,"resource":"issue","operation":"getAll"}`, "runs issue: getAll"},
		{`{` + repo + `,"resource":"repository","operation":"getCommits"}`, "runs repository: getCommits"},
		{`{` + repo + `,"authentication":"={{ $json.how }}","title":"x"}`, "signs in with an expression"},
		{`{` + repo + `,"authentication":"basicAuth","title":"x"}`, "signs in with basicAuth"},
		{`{` + repo + `,"operation":"edit","issueNumber":"1","editFields":{"milestone":3,"type":"bug"}}`, "sets type in editFields"},
		{`{` + repo + `,"resource":"file","filePath":"a","commitMessage":"m","additionalParameters":{"branch":{"branch":"x"},"sign":true}}`, "sets sign in additionalParameters"},
		{`{` + repo + `,"resource":"file","filePath":"a","commitMessage":"m","additionalParameters":{"author":{"name":"A","email":"a@b.c","date":"2026"}}}`, "sets author.date"},
		{`{` + repo + `,"resource":"release","releaseTag":"v1","additionalFields":{"tag_name":"v2"}}`, "sets tag_name in additionalFields"},
		{`{` + repo + `,"resource":"repository","getRepositoryIssuesFilters":{"milestone":"*"}}`, "sets milestone"},
		{`{` + repo + `,"resource":"repository","operation":"getPullRequests","getRepositoryPullRequestsFilters":{"draft":true}}`, "sets draft"},
	} {
		imported, result := importNode(t, gitHubN8NType, 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != gitHubN8NType ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s %#v", test.parameters, exported.Type, exported.Parameters)
		}
	}
	// A resource only an item settles passes; the node refuses one per item.
	if imported, _ := importNode(t, gitHubN8NType, 1.1, `{`+repo+`,"resource":"={{ $json.kind }}","title":"x"}`); imported.Type != nodes.GitHubNodeType {
		t.Errorf("an expression resource imported as %s", imported.Type)
	}
}

// What an operation cannot run without blocks until it is set; nothing is
// invented in its place. A parameter the node does not read is named and
// dropped.
func TestGitHubBlocksOnWhatIsMissingAndDropsWhatItDoesNotRead(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters string
		want       []string
	}{
		{`{}`, []string{"owner", "repository", "title"}},
		{`{"owner":"octo","repository":{"__rl":true,"mode":"list","value":""},"title":"= "}`, []string{"repository", "title"}},
		{`{"owner":"octo","repository":"hello","resource":"file","operation":"edit","filePath":"a"}`, []string{"commitMessage"}},
		{`{"resource":"user","operation":"invite"}`, []string{"email", "organization"}},
		{`{"resource":"organization"}`, []string{"owner"}},
	} {
		imported, result := importNode(t, gitHubN8NType, 1.1, test.parameters)
		if imported.Type != nodes.GitHubNodeType {
			t.Errorf("%s: imported as %s", test.parameters, imported.Type)
			continue
		}
		var fields []string
		for _, issue := range blockingFor(result, "Legacy") {
			fields = append(fields, issue.Field)
			if !strings.Contains(issue.Reason, "set it before activating") {
				t.Errorf("%s: %s", test.parameters, issue.Reason)
			}
		}
		sort.Strings(fields)
		if !reflect.DeepEqual(fields, test.want) {
			t.Errorf("%s: blocking on %v, want %v", test.parameters, fields, test.want)
		}
	}

	imported, result := importNode(t, gitHubN8NType, 1.1, `{"owner":"octo","repository":"hello","title":"x","requestOptions":{}}`)
	if _, kept := imported.Parameters["requestOptions"]; kept || imported.Type != nodes.GitHubNodeType {
		t.Errorf("imported as %s with %v", imported.Type, imported.Parameters)
	}
	var dropped []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			dropped = append(dropped, issue)
		}
	}
	if len(dropped) != 1 || dropped[0].Field != "requestOptions" {
		t.Errorf("dropped = %+v, want requestOptions alone", dropped)
	}
}

// Labels that are not n8n's rows of one key, such as a list a node built
// here holds, are kept as they are and still go out as rows.
func TestGitHubWritesLabelsBuiltHereAsRows(t *testing.T) {
	t.Parallel()
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Built here", Settings: map[string]any{},
		Nodes: []workflow.Node{{
			ID: "n", Name: "Legacy", Type: nodes.GitHubNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"authentication": "accessToken", "resource": "issue", "operation": "create", "title": "x",
				"owner": ghLocator("url", "https://github.com/octo"), "repository": ghLocator("name", "hello"),
				"labels": []any{"bug", "ui"}, "assignees": []any{},
			},
		}},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	node := exported.Document.Nodes[0]
	want := map[string]any{
		"title": "x", "owner": map[string]any{"__rl": true, "mode": "url", "value": "https://github.com/octo"},
		"repository": map[string]any{"__rl": true, "mode": "name", "value": "hello"},
		"labels":     []any{map[string]any{"label": "bug"}, map[string]any{"label": "ui"}}, "assignees": []any{},
	}
	if node.Type != gitHubN8NType || node.TypeVersion != 1.1 || !reflect.DeepEqual(node.Parameters, want) {
		t.Errorf("exported %s@%v %#v\nwant %#v", node.Type, node.TypeVersion, node.Parameters, want)
	}
}

// The template-shaped fixture imports with nothing to fix but the credential
// to attach, every GitHub node taking a githubApi credential, and compiles
// once one is bound.
func TestGitHubTemplateFixtureImportsReadyToAttachACredential(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "n8n_github_template.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog := registry(t)
	result, err := n8n.Import(raw, catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	gitHubNodes := 0
	for _, node := range result.Document.Nodes {
		if node.Type != n8n.GitHubNodeType {
			continue
		}
		gitHubNodes++
		definition, found := catalog.Lookup(node.Type, node.TypeVersion)
		if !found || !containsAll(definition.RequiredCredentials, "githubApi") {
			t.Errorf("%s does not take a githubApi credential: %#v", node.Name, definition.RequiredCredentials)
		}
		if err := gitHubValidate(t, node); err != nil {
			t.Errorf("%s: %v", node.Name, err)
		}
	}
	if gitHubNodes != 6 {
		t.Fatalf("imported %d GitHub nodes, want 6", gitHubNodes)
	}
	if _, known := credentials.Default().Get("githubApi"); !known {
		t.Fatal("githubApi is not a registered credential type")
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking && issue.Field == "credentials" && strings.Contains(issue.Reason, "githubApi") {
			continue
		}
		t.Errorf("issue on %s: %s %s: %s", issue.NodeName, issue.Severity, issue.Field, issue.Reason)
	}
	document := result.Document
	document.ID = "wf_github"
	for index := range document.Nodes {
		if document.Nodes[index].Type == n8n.GitHubNodeType {
			document.Nodes[index].Credentials = map[string]string{"githubApi": "cred"}
		}
	}
	if _, err := workflow.Compile(document, catalog); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
}
