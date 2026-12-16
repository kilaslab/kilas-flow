package expression_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// syntaxCase is one row of testdata/syntax.json.
type syntaxCase struct {
	Name      string    `json:"name"`
	Template  string    `json:"template"`
	Server    string    `json:"server"`
	Canvas    bool      `json:"canvas"`
	NodeNames *[]string `json:"nodeNames"`
	Note      string    `json:"note"`
	Message   string    `json:"message"`
}

// TestInspectMatchesTheSharedSyntaxFixture is the server half of the
// anti-drift mechanism for expression syntax: the editor's canvas check
// (web/src/lib/workflow-editor/expression-syntax.ts) reads the same file, so
// a template the canvas flags is one `workflow validate` refuses, and a node
// name the canvas reads is one validate reads.
func TestInspectMatchesTheSharedSyntaxFixture(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("testdata/syntax.json")
	if err != nil {
		t.Fatalf("reading the shared fixture: %v", err)
	}
	var fixture struct {
		Cases []syntaxCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parsing the shared fixture: %v", err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("the shared fixture has no cases")
	}
	names := map[string]bool{}
	for _, testCase := range fixture.Cases {
		if names[testCase.Name] {
			t.Errorf("two cases are named %q", testCase.Name)
		}
		names[testCase.Name] = true
		t.Run(testCase.Name, func(t *testing.T) {
			inspection, err := expression.Inspect(testCase.Template)
			switch testCase.Server {
			case "accepts":
				if err != nil {
					t.Fatalf("Inspect(%q) = %v, the fixture says the server accepts it", testCase.Template, err)
				}
				if testCase.Canvas {
					t.Errorf("the canvas flags %q, which the server accepts: a false alarm", testCase.Template)
				}
				if testCase.Message != "" {
					t.Errorf("an accepted template has no message to pin")
				}
				if testCase.NodeNames != nil {
					got := inspection.NodeNames
					if got == nil {
						got = []string{}
					}
					if !reflect.DeepEqual(got, *testCase.NodeNames) {
						t.Errorf("Inspect(%q).NodeNames = %q, want %q", testCase.Template, got, *testCase.NodeNames)
					}
				}
			case "refuses":
				if err == nil {
					t.Fatalf("Inspect(%q) accepted it, the fixture says the server refuses it", testCase.Template)
				}
				if !testCase.Canvas && testCase.Note == "" {
					t.Errorf("the server refuses %q (%v) and the canvas does not flag it; a note must say who reports it", testCase.Template, err)
				}
				if testCase.NodeNames != nil {
					t.Errorf("a refused template reports no node names")
				}
			default:
				t.Fatalf("server is %q, want accepts or refuses", testCase.Server)
			}
		})
	}
}
