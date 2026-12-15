package nodes_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The template-shaped GitHub fixture, imported, bound to a token, compiled
// and run by the real runner against the in-process GitHub: three open
// issues each get a comment and a label (the label step reading the listing
// through a node reference), the README is read into a binary field and
// committed as a backup on another branch, and a draft release is made.
func TestAnImportedGitHubWorkflowRunsAgainstTheFake(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "internal", "interop", "n8n", "testdata", "n8n_github_template.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	imported, err := n8n.Import(raw, catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	document := imported.Document
	document.ID = "wf_github_run"
	for index := range document.Nodes {
		if document.Nodes[index].Type == nodes.GitHubNodeType {
			document.Nodes[index].Credentials = map[string]string{nodes.GitHubCredentialType: "gh"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	fake := newFakeGitHub(t, "")
	fake.lists["repos/octo/hello/issues"] = 3
	readme := "# Hello\n\nA repository for tests.\n"
	fake.put("main", "README.md", readme)
	fake.put("backup", "KEEP", "")

	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, fake.policy(t), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}}, Credentials: ghCredentials(fake.server()), Binaries: binaryStore(t),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, run := range result.NodeRuns {
		if run.Error != nil {
			t.Errorf("node %s failed: %v", run.NodeID, run.Error)
		}
	}

	var comments, edits, releases []ghCall
	for _, call := range fake.received() {
		if call.Auth != "token "+ghToken {
			t.Errorf("%s %s went without the token", call.Method, call.Path)
		}
		switch {
		case call.Method == "GET" && call.Path == "/repos/octo/hello/issues":
			if call.Query.Get("labels") != "needs-triage" || call.Query.Get("state") != "open" || call.Query.Get("per_page") != "3" {
				t.Errorf("the listing asked %v", call.Query)
			}
		case call.Method == "POST" && strings.HasSuffix(call.Path, "/comments"):
			comments = append(comments, call)
		case call.Method == "PATCH":
			edits = append(edits, call)
		case call.Method == "POST" && call.Path == "/repos/octo/hello/releases":
			releases = append(releases, call)
		}
	}
	if len(comments) != 3 || comments[1].Path != "/repos/octo/hello/issues/2/comments" ||
		comments[1].Body["body"] != "Thanks for the report! We will look at issue 2 this week." {
		t.Errorf("comments = %+v", comments)
	}
	if len(edits) != 3 || edits[2].Path != "/repos/octo/hello/issues/3" ||
		!reflect.DeepEqual(edits[2].Body, map[string]any{"labels": []any{"triaged"}, "assignees": []any{"octo"}}) {
		t.Errorf("edits = %+v", edits)
	}
	if backup := fake.file("backup", "backup/README.md"); backup == nil || string(backup.content) != readme {
		t.Errorf("the backup holds %v, want the README byte for byte", backup)
	}
	if fake.file("main", "backup/README.md") != nil {
		t.Error("the backup was committed to main")
	}
	if len(releases) != 1 || !reflect.DeepEqual(releases[0].Body, map[string]any{
		"tag_name": "v1.0.0", "name": "Version 1.0.0", "body": "First stable release.", "draft": true,
	}) {
		t.Errorf("releases = %+v", releases)
	}
}
