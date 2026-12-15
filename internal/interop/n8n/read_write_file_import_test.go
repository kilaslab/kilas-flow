package n8n_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestReadWriteFileImporterMatchesTheNode(t *testing.T) {
	t.Parallel()

	if n8n.ReadWriteFileNodeType != nodes.ReadWriteFileNodeType {
		t.Fatalf("importer type %q, node type %q", n8n.ReadWriteFileNodeType, nodes.ReadWriteFileNodeType)
	}
	for _, key := range nodes.ReadWriteFileReadOptionKeys {
		if !n8n.ReadWriteFileOptionSupported("read", key) {
			t.Errorf("the node reads option %q but the importer would not carry it", key)
		}
	}
	for _, key := range nodes.ReadWriteFileWriteOptionKeys {
		if !n8n.ReadWriteFileOptionSupported("write", key) {
			t.Errorf("the node writes with option %q but the importer would not carry it", key)
		}
	}
}

// filesRootIssue is the import's note that the node needs files.root.
func filesRootIssue(t *testing.T, result n8n.ImportResult) n8n.ImportIssue {
	t.Helper()
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && strings.Contains(issue.Reason, "files.root") {
			return issue
		}
	}
	t.Fatalf("no issue names files.root: %#v", result.Unsupported)
	return n8n.ImportIssue{}
}

func TestReadWriteFileImportsAReadWithItsOptionsAndRoundTrips(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1,
		`{"operation":"read","fileSelector":"/data/*.csv","options":{"dataPropertyName":"sheet","fileName":"=renamed-{{ $json.id }}.csv","mimeType":"text/csv","fileExtension":"csv"}}`)
	if imported.Type != nodes.ReadWriteFileNodeType {
		t.Fatalf("imported as %q, want %q", imported.Type, nodes.ReadWriteFileNodeType)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v, want none: files.root is the server's to set, not the workflow's", blocking)
	}
	if issue := filesRootIssue(t, result); issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "KILASFLOW_FILES_ROOT") ||
		!strings.Contains(issue.Reason, "tenant's own folder") {
		t.Fatalf("files.root issue = %#v, want a non-blocking note naming the setting and the folder", issue)
	}
	if imported.Parameters["operation"] != "read" || imported.Parameters["fileSelector"] != "/data/*.csv" {
		t.Fatalf("parameters = %#v", imported.Parameters)
	}
	options, _ := imported.Parameters["options"].(map[string]any)
	if options["dataPropertyName"] != "sheet" || options["mimeType"] != "text/csv" || options["fileExtension"] != "csv" ||
		!expression.IsExpression(options["fileName"]) {
		t.Fatalf("options = %#v, want all four carried and the file name as an expression", options)
	}

	// Version 1 is the version this server registers, so it goes back at
	// the pin, 1.1, whose parameters are the same.
	returned := exportedLegacyNode(t, result)
	if returned.Type != "n8n-nodes-base.readWriteFile" || returned.TypeVersion != 1.1 {
		t.Fatalf("exported as %s v%v, want n8n-nodes-base.readWriteFile v1.1", returned.Type, returned.TypeVersion)
	}
	wantOptions := map[string]any{"dataPropertyName": "sheet", "fileName": "=renamed-{{ $json.id }}.csv", "mimeType": "text/csv", "fileExtension": "csv"}
	if returned.Parameters["fileSelector"] != "/data/*.csv" || !reflect.DeepEqual(returned.Parameters["options"], wantOptions) {
		t.Fatalf("exported parameters = %#v", returned.Parameters)
	}
}

func TestReadWriteFileImportsAWriteAtVersion1Point1(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1.1,
		`{"operation":"write","fileName":"=/home/node/.n8n/{{ $json.name }}.txt","dataPropertyName":"file","options":{"append":true}}`)
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v", blocking)
	}
	filesRootIssue(t, result)
	if imported.Parameters["operation"] != "write" || imported.Parameters["dataPropertyName"] != "file" ||
		!expression.IsExpression(imported.Parameters["fileName"]) ||
		!reflect.DeepEqual(imported.Parameters["options"], map[string]any{"append": true}) {
		t.Fatalf("parameters = %#v", imported.Parameters)
	}
	if _, kept := imported.Parameters["fileSelector"]; kept {
		t.Fatal("a write carried the read's selector")
	}
	returned := exportedLegacyNode(t, result)
	if returned.TypeVersion != 1.1 || returned.Parameters["fileName"] != "=/home/node/.n8n/{{ $json.name }}.txt" {
		t.Fatalf("exported = v%v %#v", returned.TypeVersion, returned.Parameters)
	}
}

// n8n leaves its default operation out; the import writes it down.
func TestReadWriteFileImportsADefaultsNodeAsARead(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1, `{"fileSelector":"/files/report.pdf","options":{}}`)
	if imported.Type != nodes.ReadWriteFileNodeType || imported.Parameters["operation"] != "read" ||
		imported.Parameters["fileSelector"] != "/files/report.pdf" {
		t.Fatalf("imported = %s %#v", imported.Type, imported.Parameters)
	}
	// An empty options collection is not carried; version 1's empty result
	// for a selector that matches nothing is.
	if !reflect.DeepEqual(imported.Parameters["options"], map[string]any{"allowNoMatch": true}) {
		t.Fatalf("options = %#v, want only allowNoMatch for version 1", imported.Parameters["options"])
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v", blocking)
	}
}

// One options collection serves both operations in n8n, so an option of the
// other operation can linger where n8n never read it. It is dropped and said.
func TestReadWriteFileDropsAnOptionOfTheOtherOperation(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1,
		`{"operation":"write","fileName":"/out.bin","options":{"append":false,"dataPropertyName":"stale","mimeType":""}}`)
	if !reflect.DeepEqual(imported.Parameters["options"], map[string]any{"append": false}) {
		t.Fatalf("options = %#v, want only append", imported.Parameters["options"])
	}
	var dropped []string
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			dropped = append(dropped, issue.Field)
		}
	}
	if !reflect.DeepEqual(dropped, []string{"options.dataPropertyName"}) {
		t.Fatalf("dropped fields = %v, want options.dataPropertyName only (an empty mimeType changes nothing)", dropped)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues %#v", blocking)
	}
}

func TestReadWriteFileRefusesWhatItCannotRunTheSame(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, parameters string
		needles          []string
	}{
		{"unknown option", `{"operation":"read","fileSelector":"/a","options":{"followSymlinks":true,"encoding":"latin1"}}`,
			[]string{"encoding, followSymlinks", "does not implement"}},
		{"unknown operation", `{"operation":"delete","fileSelector":"/a"}`, []string{"operation is delete"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1, test.parameters)
			if imported.Type != n8n.UnsupportedNodeType {
				t.Fatalf("imported as %q, want the placeholder", imported.Type)
			}
			blocking := blockingFor(result, "Legacy")
			if len(blocking) != 1 {
				t.Fatalf("blocking = %#v", blocking)
			}
			for _, needle := range test.needles {
				if !strings.Contains(blocking[0].Reason, needle) {
					t.Fatalf("reason %q lacks %q", blocking[0].Reason, needle)
				}
			}
		})
	}

	// A {a,b} selector imports, blocked on the selector, since the matcher
	// would not expand it.
	imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1, `{"operation":"read","fileSelector":"/data/*.{csv,tsv}"}`)
	if imported.Type != nodes.ReadWriteFileNodeType {
		t.Fatalf("imported as %q", imported.Type)
	}
	blocking := blockingFor(result, "Legacy")
	if len(blocking) != 1 || blocking[0].Field != "fileSelector" || !strings.Contains(blocking[0].Reason, "{a,b}") {
		t.Fatalf("blocking = %#v, want one on fileSelector naming {a,b}", blocking)
	}
	// The same characters in an expression are the expression's business.
	_, result = importNode(t, "n8n-nodes-base.readWriteFile", 1, `{"operation":"read","fileSelector":"={{ $json.dir }}/x.csv"}`)
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("an expression selector was blocked: %#v", blocking)
	}
}

// An imported write and read run against a server with files.root, and
// refuse on one without it.
func TestReadWriteFileImportedNodesRunInsideTheTenantFolder(t *testing.T) {
	t.Parallel()

	write, _ := importNode(t, "n8n-nodes-base.readWriteFile", 1.1, `{"operation":"write","fileName":"=/data/{{ $json.name }}.txt"}`)
	read, _ := importNode(t, "n8n-nodes-base.readWriteFile", 1, `{"operation":"read","fileSelector":"/data/*.txt"}`)

	store := binaryStoreForImport(t)
	reference, err := store.Put("hello.txt", "text/plain", strings.NewReader("hello from n8n"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	executor := nodes.NewReadWriteFileExecutor(root, 1<<20)
	request := engine.Request{Binaries: store, Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}}
	run := func(imported workflow.Node, item workflow.Item) (workflow.NodeOutput, error) {
		definition, _ := registry(t).Lookup(imported.Type, imported.TypeVersion)
		return executor.Execute(context.Background(), workflow.IRNode{
			ID: imported.ID, Name: imported.Name, Type: imported.Type, TypeVersion: imported.TypeVersion,
			Parameters: imported.Parameters, Definition: definition,
		}, workflow.NodeInput{"main": {item}}, request)
	}
	if _, err := run(write, workflow.Item{JSON: map[string]any{"name": "greeting"}, Binary: map[string]workflow.BinaryRef{"data": reference}}); err != nil {
		t.Fatalf("imported write: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(root, "tenant-a", "data", "greeting.txt")); err != nil || string(contents) != "hello from n8n" {
		t.Fatalf("written file = %q (%v)", contents, err)
	}
	output, err := run(read, workflow.Item{JSON: map[string]any{}})
	if err != nil || len(output[0]) != 1 {
		t.Fatalf("imported read: %#v (%v)", output, err)
	}
	body, _, err := store.Get(output[0][0].Binary["data"].ID)
	if err != nil {
		t.Fatal(err)
	}
	contents, _ := io.ReadAll(body)
	_ = body.Close()
	if string(contents) != "hello from n8n" || output[0][0].JSON["fileName"] != "greeting.txt" {
		t.Fatalf("read back %q, %#v", contents, output[0][0].JSON)
	}

	// The registered executor on a server without files.root.
	executors := engine.NewRegistry()
	if err := registerDefaultExecutors(executors); err != nil {
		t.Fatal(err)
	}
	disabled, _ := executors.Lookup(nodes.ReadWriteFileExecutorID)
	definition, _ := registry(t).Lookup(read.Type, read.TypeVersion)
	_, err = disabled.Execute(context.Background(), workflow.IRNode{
		ID: read.ID, Name: read.Name, Type: read.Type, TypeVersion: read.TypeVersion, Parameters: read.Parameters, Definition: definition,
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
	if err == nil || !strings.Contains(err.Error(), "this server does not allow file access") {
		t.Fatalf("Execute() without files.root = %v, want the refusal naming the setting", err)
	}
}

// registerDefaultExecutors builds the executors a server without any
// deployment options builds.
func registerDefaultExecutors(executors *engine.Registry) error {
	return nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, nil, nil, nil)
}

// n8n's 1 returns no items for a selector that matches nothing and 1.1 fails
// the item; the import keeps each version's behaviour.
func TestReadWriteFileImportKeepsEachVersionsAnswerToNoMatch(t *testing.T) {
	t.Parallel()

	version1, _ := importNode(t, "n8n-nodes-base.readWriteFile", 1, `{"operation":"read","fileSelector":"/data/*.txt"}`)
	version11, result11 := importNode(t, "n8n-nodes-base.readWriteFile", 1.1, `{"operation":"read","fileSelector":"/data/*.txt"}`)
	if _, set := version11.Parameters["options"]; set {
		t.Fatalf("a 1.1 import set options %#v, want the node's default (fail on no match)", version11.Parameters["options"])
	}
	store := binaryStoreForImport(t)
	executor := nodes.NewReadWriteFileExecutor(t.TempDir(), 1<<20)
	request := engine.Request{Binaries: store, Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}}
	run := func(imported workflow.Node) (workflow.NodeOutput, error) {
		definition, _ := registry(t).Lookup(imported.Type, imported.TypeVersion)
		return executor.Execute(context.Background(), workflow.IRNode{
			ID: imported.ID, Name: imported.Name, Type: imported.Type, TypeVersion: imported.TypeVersion,
			Parameters: imported.Parameters, Definition: definition,
		}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
	}
	if output, err := run(version1); err != nil || len(output[0]) != 0 {
		t.Fatalf("version 1 with nothing to read = %#v (%v), want no items", output, err)
	}
	if _, err := run(version11); err == nil || !strings.Contains(err.Error(), "no file(s) found") {
		t.Fatalf("version 1.1 with nothing to read = %v, want No file(s) found", err)
	}

	// Exported, the 1.1 node goes back as it came; a node set to return no
	// items says that n8n's 1.1 fails instead, and the option is not written.
	if returned := exportedLegacyNode(t, result11); returned.TypeVersion != 1.1 || returned.Parameters["options"] != nil {
		t.Fatalf("exported 1.1 = v%v %#v", returned.TypeVersion, returned.Parameters)
	}
	_, result1 := importNode(t, "n8n-nodes-base.readWriteFile", 1, `{"operation":"read","fileSelector":"/data/*.txt","options":{"mimeType":"text/plain"}}`)
	exported, err := n8n.Export(result1.Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	var lossy []n8n.ExportIssue
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Legacy" {
			lossy = append(lossy, issue)
		}
	}
	if len(lossy) != 1 || lossy[0].Field != "options.allowNoMatch" || !strings.Contains(lossy[0].Reason, "No file(s) found") {
		t.Fatalf("export issues = %#v, want one on options.allowNoMatch", lossy)
	}
	if returned := exportedLegacyNode(t, result1); !reflect.DeepEqual(returned.Parameters["options"], map[string]any{"mimeType": "text/plain"}) {
		t.Fatalf("exported options = %#v", returned.Parameters["options"])
	}
}

// n8n reads [ ] and ( ) literally unless literalBrackets is false; the option
// is carried, and a (a|b) group it would then expand is blocked.
func TestReadWriteFileImportCarriesLiteralBrackets(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.readWriteFile", 1.1,
		`{"operation":"read","fileSelector":"/data/report[0-9].csv","options":{"literalBrackets":false}}`)
	if !reflect.DeepEqual(imported.Parameters["options"], map[string]any{"literalBrackets": false}) {
		t.Fatalf("options = %#v", imported.Parameters["options"])
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking = %#v", blocking)
	}
	if returned := exportedLegacyNode(t, result); !reflect.DeepEqual(returned.Parameters["options"], map[string]any{"literalBrackets": false}) {
		t.Fatalf("exported options = %#v", returned.Parameters["options"])
	}

	_, result = importNode(t, "n8n-nodes-base.readWriteFile", 1.1,
		`{"operation":"read","fileSelector":"/data/(a|b).csv","options":{"literalBrackets":false}}`)
	blocking := blockingFor(result, "Legacy")
	if len(blocking) != 1 || blocking[0].Field != "fileSelector" || !strings.Contains(blocking[0].Reason, "(a|b)") {
		t.Fatalf("blocking = %#v, want one on fileSelector naming the group", blocking)
	}
	// Literal, as by default, the same selector names a file.
	_, result = importNode(t, "n8n-nodes-base.readWriteFile", 1.1, `{"operation":"read","fileSelector":"/data/(a|b).csv"}`)
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("a literal (a|b) was blocked: %#v", blocking)
	}
}
