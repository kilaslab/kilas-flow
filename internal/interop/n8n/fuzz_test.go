package n8n_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// FuzzImport drives the n8n importer with mutated workflow JSON, which is what
// a tenant uploads to the import and paste endpoints, and follows a successful
// import down the path the handler takes it:
//
//   - Import and ImportFragment never panic, whatever the bytes;
//   - an imported document and its issue report encode as JSON, because the
//     handler stores both;
//   - ValidateDraft (what saving a draft runs) and Compile (what activating
//     one runs) answer with an error or an IR, never a panic — the importer's
//     contract is that the compiler is the one validation authority, so the
//     compiler has to survive whatever the importer lets through;
//   - Export of an imported document does not panic, and what it exports
//     imports again with the same nodes: an import followed by an export is
//     the round trip a user makes moving a workflow back to n8n.
//
// The seed corpus is every n8n fixture the repository commits — the JSON files
// under testdata/ and corpus/fixtures/, and every inline workflow the
// package's own tests import.
func FuzzImport(f *testing.F) {
	for _, seed := range n8nSeeds(f) {
		f.Add(seed)
	}
	catalogue := registry(f)

	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 64<<10 {
			t.Skip("larger than any template the fuzzer is exploring")
		}
		if _, err := n8n.ImportFragment(payload, catalogue); err != nil {
			// The fragment path is Import plus a filter; it must refuse
			// exactly what Import refuses.
			if _, importErr := n8n.Import(payload, catalogue); importErr == nil {
				t.Fatalf("ImportFragment refused what Import accepted: %v", err)
			}
			return
		}
		imported, err := n8n.Import(payload, catalogue)
		if err != nil {
			t.Fatalf("Import refused what ImportFragment accepted: %v", err)
		}
		document := imported.Document
		if _, err := json.Marshal(imported); err != nil {
			t.Fatalf("imported document or report does not encode: %v", err)
		}
		_ = workflow.ValidateDraft(document)
		_, _ = workflow.Compile(document, catalogue)

		exported, err := n8n.Export(document, catalogue)
		if err != nil {
			return
		}
		encoded, err := json.Marshal(exported.Document)
		if err != nil {
			t.Fatalf("exported workflow does not encode: %v", err)
		}
		again, err := n8n.Import(encoded, catalogue)
		if err != nil {
			t.Fatalf("an exported import does not import again: %v\nexported: %s", err, encoded)
		}
		if got, want := len(again.Document.Nodes), len(document.Nodes); got != want {
			t.Fatalf("re-import has %d nodes, the import had %d\nexported: %s", got, want, encoded)
		}
	})
}

// n8nSeeds returns every n8n workflow the repository already commits: the
// fixture files, and each JSON object literal in this package's tests that
// carries a "nodes" list.
func n8nSeeds(f *testing.F) [][]byte {
	f.Helper()
	var seeds [][]byte
	for _, pattern := range []string{"testdata/*.json", "corpus/fixtures/*.json"} {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			f.Fatalf("glob %s: %v", pattern, err)
		}
		for _, path := range paths {
			content, err := os.ReadFile(path)
			if err != nil {
				f.Fatalf("read %s: %v", path, err)
			}
			if json.Valid(content) && strings.Contains(string(content), `"nodes"`) {
				seeds = append(seeds, content)
			}
		}
	}
	tests, err := filepath.Glob("*_test.go")
	if err != nil {
		f.Fatalf("glob tests: %v", err)
	}
	fileSet := token.NewFileSet()
	for _, path := range tests {
		file, err := parser.ParseFile(fileSet, path, nil, 0)
		if err != nil {
			f.Fatalf("read seeds from %s: %v", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			literal, ok := n.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(literal.Value)
			if err != nil {
				return true
			}
			text = strings.TrimSpace(text)
			if strings.HasPrefix(text, "{") && strings.Contains(text, `"nodes"`) && json.Valid([]byte(text)) {
				seeds = append(seeds, []byte(text))
			}
			return true
		})
	}
	if len(seeds) == 0 {
		f.Fatal("no n8n fixtures found to seed from")
	}
	return seeds
}
