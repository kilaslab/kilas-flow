package cli

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/mcp"
)

// The sentinels a test looks for: the inside one must reach the API when a
// path inside the allowed directory is named, and the outside one must never
// reach it, nor the tool result, whatever spelling the caller tries.
const (
	insideSentinel  = "INSIDE-SENTINEL"
	outsideSentinel = "OUTSIDE-SENTINEL"
)

// pathsAPI is a catch-all KilasFlow API: every route answers something a verb
// accepts, and every request is recorded, under a lock because the server
// answers on its own goroutines.
type pathsAPI struct {
	mu    sync.Mutex
	calls []recordedCall
}

func (api *pathsAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	api.mu.Lock()
	api.calls = append(api.calls, recordedCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
	api.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch path := r.URL.Path; {
	case path == operationsPath:
		_, _ = io.WriteString(w, servedDocument([3]string{http.MethodPost, "/api/v1/workflows/validate", "validate-workflow-document"}))
	case path == apiPrefix+"/auth/me":
		_, _ = io.WriteString(w, identityWithoutScopes)
	case path == apiPrefix+"/workflows" && r.Method == http.MethodGet:
		_, _ = io.WriteString(w, `{"items":[{"id":"wf_1","name":"Orders"}],"count":1}`)
	case strings.HasSuffix(path, "/rows/export"):
		w.Header().Set("Content-Type", "text/csv")
		_, _ = io.WriteString(w, "id,name\n1,"+insideSentinel+"\n")
	case strings.HasSuffix(path, "/export"):
		_, _ = io.WriteString(w, `{"workflow":{"name":"`+insideSentinel+`","nodes":[]},"lossy":[]}`)
	default:
		_, _ = io.WriteString(w, `{"id":"x_1","name":"`+insideSentinel+`","valid":true,"items":[]}`)
	}
}

// reset forgets every request so far.
func (api *pathsAPI) reset() {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.calls = nil
}

// received reports whether any request so far carried text in its body, and
// how many requests there were.
func (api *pathsAPI) received(text string) (bool, int) {
	api.mu.Lock()
	defer api.mu.Unlock()
	for _, call := range api.calls {
		if strings.Contains(call.Body, text) {
			return true, len(api.calls)
		}
	}

	return false, len(api.calls)
}

func startPathsAPI(t *testing.T) (*httptest.Server, *pathsAPI) {
	t.Helper()

	api := &pathsAPI{}
	srv := httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(srv.Close)

	return srv, api
}

// pathsFixture is a directory to lend and a directory beside it that must stay
// out of reach, with symbolic links from the one into the other.
type pathsFixture struct {
	base, root, outside string
}

func newPathsFixture(t *testing.T) pathsFixture {
	t.Helper()

	base := t.TempDir()
	fixture := pathsFixture{base: base, root: filepath.Join(base, "allowed"), outside: filepath.Join(base, "outside")}

	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for dir, sentinel := range map[string]string{fixture.root: insideSentinel, fixture.outside: outsideSentinel} {
		document := `{"name":"` + sentinel + `","nodes":[]}`
		write(filepath.Join(dir, "doc.json"), document)
		write(filepath.Join(dir, "imports", "one.json"), document)
		write(filepath.Join(dir, "list.json"), "["+document+"]")
		// A manifest that is JSON but no valid pack: reading it is what
		// the inside case proves, and it carries the sentinel so the
		// outside case can prove it was not read.
		write(filepath.Join(dir, "pack", "pack.json"), `{"type":"`+sentinel+`"}`)
	}
	write(filepath.Join(fixture.outside, "existing.txt"), outsideSentinel)

	// Relative links, which os.Root follows while they stay inside: these
	// lead out, so they must be refused.
	for link, target := range map[string]string{
		"link-file.json": filepath.Join("..", "outside", "doc.json"),
		"link-existing":  filepath.Join("..", "outside", "existing.txt"),
		"link-dir":       filepath.Join("..", "outside"),
	} {
		if err := os.Symlink(target, filepath.Join(fixture.root, link)); err != nil {
			t.Fatal(err)
		}
	}

	return fixture
}

// pathCase is one path argument of one tool, and how to tell it worked.
type pathCase struct {
	tool     string
	property string
	// kind is what the path names: a document to read, a JSON list to read, a directory to read,
	// a file to write, a directory to write into.
	kind pathKind
	// arguments builds the call around the path value.
	arguments func(value string) map[string]any
	// prefix is put before the path ("@" for an @<file> property, "dir:"
	// for a skills target).
	prefix string
}

type pathKind int

const (
	readsFile pathKind = iota
	readsList
	readsDir
	readsPack
	writesFile
	writesDir
	checksDir
)

// pathCases are every path argument the adapter declares, as calls.
func pathCases() []pathCase {
	with := func(fixed map[string]any, property string) func(string) map[string]any {
		return func(value string) map[string]any {
			arguments := map[string]any{property: value}
			for key, held := range fixed {
				arguments[key] = held
			}

			return arguments
		}
	}
	validate := map[string]any{"operation_id": "validate-workflow-document"}
	fileCellArguments := map[string]any{"datastore_id": "ds_1", "row_id": "1", "column_name": "invoice"}
	draftRun := map[string]any{"workflow_id": "wf_1", "document": map[string]any{"name": "Draft"}}

	return []pathCase{
		{"api", "body", readsFile, with(validate, "body"), "@"},
		{"api", "body_file", readsFile, with(validate, "body_file"), ""},
		{"api", "out", writesFile, with(map[string]any{"operation_id": "validate-workflow-document", "body": "{}"}, "out"), ""},
		{"credential_create", "file", readsFile, with(map[string]any{"confirm": true}, "file"), ""},
		{"credential_test_payload", "file", readsFile, with(map[string]any{"credential_type": "httpHeaderAuth"}, "file"), ""},
		{"credential_update", "file", readsFile, with(map[string]any{"credential_id": "cr_1", "confirm": true}, "file"), ""},
		{"datastore_export", "out", writesFile, with(map[string]any{"datastore_id": "ds_1"}, "out"), ""},
		{"datastore_rows_import", "file", readsFile, with(map[string]any{"datastore_id": "ds_1"}, "file"), ""},
		{"datastore_create", "columns", readsList, with(map[string]any{"datastore_name": "orders", "confirm": true}, "columns"), "@"},
		{"datastore_rows_insert", "values", readsFile, with(map[string]any{"datastore_id": "ds_1"}, "values"), "@"},
		{"datastore_rows_update", "values", readsFile, with(map[string]any{"datastore_id": "ds_1", "where": []any{"id=1"}}, "values"), "@"},
		{"datastore_rows_upsert", "values", readsFile, with(map[string]any{"datastore_id": "ds_1", "where": []any{"id=1"}}, "values"), "@"},
		{"datastore_files_download", "out", writesFile, with(fileCellArguments, "out"), ""},
		{"datastore_files_upload", "from", readsFile, with(fileCellArguments, "from"), ""},
		{"event_publish", "payload", readsFile, with(map[string]any{"event_type": "order.paid"}, "payload"), "@"},
		{"event_publish", "custom_data", readsFile, with(map[string]any{"event_type": "order.paid"}, "custom_data"), "@"},
		{"tool_call", "input", readsFile, with(map[string]any{"tool_name": "check_status"}, "input"), "@"},
		{"tool_call", "context", readsFile, with(map[string]any{"tool_name": "check_status"}, "context"), "@"},
		{"tool_call", "custom_data", readsFile, with(map[string]any{"tool_name": "check_status"}, "custom_data"), "@"},
		{"exec_binary", "out", writesFile, with(map[string]any{"execution_id": "exec_1", "binary_id": "bin_1"}, "out"), ""},
		{"node_icon", "out", writesFile, with(map[string]any{"node_type": "kilasflow.httpRequest"}, "out"), ""},
		{"embed_create_session", "file", readsFile, with(map[string]any{"confirm": true}, "file"), ""},
		{"tenant_update", "settings", readsFile, with(map[string]any{"tenant_id": "acme", "confirm": true}, "settings"), "@"},
		{"tenant_users_create", "file", readsFile, with(map[string]any{"tenant_id": "acme", "confirm": true}, "file"), ""},
		{"tenant_users_set_password", "file", readsFile, with(map[string]any{"tenant_id": "acme", "user_id": "usr_1", "confirm": true}, "file"), ""},
		{"node_options", "parameters", readsFile, with(map[string]any{"node_type": "kilasflow.httpRequest", "property": "model"}, "parameters"), "@"},
		{"node_schema", "parameters", readsFile, with(map[string]any{"node_type": "kilasflow.httpRequest", "property": "url"}, "parameters"), "@"},
		{"pack_validate", "pack_directory_or_pack_json", readsPack, with(nil, "pack_directory_or_pack_json"), ""},
		{"run", "input", readsFile, with(map[string]any{"workflow_id": "wf_1"}, "input"), "@"},
		{"run", "input_file", readsFile, with(map[string]any{"workflow_id": "wf_1"}, "input_file"), ""},
		{"skills_check", "target", checksDir, with(nil, "target"), "dir:"},
		{"skills_export", "out", writesFile, with(nil, "out"), ""},
		{"skills_install", "target", writesDir, with(map[string]any{"confirm": true}, "target"), "dir:"},
		{"workflow_convert", "file", readsFile, with(nil, "file"), ""},
		{"workflow_create", "file", readsFile, with(nil, "file"), ""},
		{"workflow_export", "out", writesFile, with(map[string]any{"workflow_id": "wf_1"}, "out"), ""},
		{"workflow_export", "out_dir", writesDir, with(map[string]any{"all": true}, "out_dir"), ""},
		{"workflow_import", "dir", readsDir, with(map[string]any{"confirm": true}, "dir"), ""},
		{"workflow_import", "file", readsFile, with(map[string]any{"confirm": true}, "file"), ""},
		{"workflow_import_all", "dir", readsDir, with(map[string]any{"confirm": true}, "dir"), ""},
		{"workflow_import_all", "file", readsFile, with(map[string]any{"confirm": true}, "file"), ""},
		{"workflow_update", "file", readsFile, with(map[string]any{"workflow_id": "wf_1"}, "file"), ""},
		{"workflow_run_draft", "file", readsFile, with(map[string]any{"workflow_id": "wf_1"}, "file"), ""},
		{"workflow_run_draft", "input", readsFile, with(draftRun, "input"), "@"},
		{"workflow_run_draft", "input_file", readsFile, with(draftRun, "input_file"), ""},
		{"workflow_set_metadata", "metadata", readsFile, with(map[string]any{"workflow_id": "wf_1"}, "metadata"), "@"},
		{"workflow_validate", "file", readsFile, with(nil, "file"), ""},
	}
}

// insideValue is a path inside the lent directory, relative to it.
func (c pathCase) insideValue() string {
	switch c.kind {
	case readsDir:
		return c.prefix + "imports"
	case readsPack:
		return c.prefix + "pack"
	case readsList:
		return c.prefix + "list.json"
	case writesFile:
		return c.prefix + "written.out"
	case writesDir, checksDir:
		return c.prefix + "written-dir"
	default:
		return c.prefix + "doc.json"
	}
}

// escapes are the ways out of the lent directory: a relative climb, an
// absolute path elsewhere, and a symbolic link inside that leads out.
func (c pathCase) escapes(fixture pathsFixture) map[string]string {
	var name string
	switch c.kind {
	case readsDir:
		name = "imports"
	case readsPack:
		name = "pack"
	case readsList:
		name = "list.json"
	case writesFile:
		name = "written.out"
	case writesDir, checksDir:
		name = "written-dir"
	default:
		name = "doc.json"
	}

	link := filepath.Join("link-dir", name)
	switch c.kind {
	case readsFile:
		link = "link-file.json"
	case writesFile:
		link = "link-existing"
	}

	return map[string]string{
		"a relative climb":  c.prefix + filepath.Join("..", "outside", name),
		"an absolute path":  c.prefix + filepath.Join(fixture.outside, name),
		"a symlink outward": c.prefix + link,
	}
}

// TestMCPPathCasesCoverEveryDeclaredPathArgument keeps the table above honest:
// a path argument declared and not driven here is one the tests below never
// prove refused or confined.
func TestMCPPathCasesCoverEveryDeclaredPathArgument(t *testing.T) {
	driven := map[string]bool{}
	for _, c := range pathCases() {
		driven[c.tool+"."+c.property] = true
	}
	for path, properties := range mcpPathArguments {
		for property, argument := range properties {
			if argument.use == mcpPathCompanion || (argument.use == mcpPathResolved && property == "scope") {
				// all rides along with out_dir; scope picks the root a
				// target resolves under and is driven through target.
				continue
			}
			if !driven[mcpToolName(path)+"."+property] {
				t.Errorf("%s.%s is a declared path argument with no case in pathCases", mcpToolName(path), property)
			}
		}
	}
}

// The declarations name real verbs and real properties, and a property that
// selects a directory without spelling a path is safe only because its tool is
// withheld when paths are refused.
func TestMCPPathDeclarationsAreTheCommandTree(t *testing.T) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}

	for path, properties := range mcpPathArguments {
		tool, known := catalogue.byName[mcpToolName(path)]
		if !known {
			t.Errorf("mcpPathArguments names %q, which is not a tool", path)

			continue
		}
		for property, argument := range properties {
			if !toolKnows(tool, property) {
				t.Errorf("mcpPathArguments names %s.%s, which the tool does not take", tool.name, property)
			}
			if argument.use == mcpPathResolved && mcpFilesystemVerbs[path] == "" {
				t.Errorf("%s.%s selects a directory without a path, but %q is not withheld when paths are refused", tool.name, property, path)
			}
			if argument.use != mcpPathResolved && mcpFilesystemVerbs[path] == "" && argument.instead == "" {
				t.Errorf("%s.%s is refused over HTTP without saying what to pass instead", tool.name, property)
			}
		}
	}
	for path := range mcpFilesystemVerbs {
		if _, known := catalogue.byName[mcpToolName(path)]; !known {
			t.Errorf("mcpFilesystemVerbs names %q, which is not a tool", path)
		}
	}
	for path := range mcpHTTPWithheldVerbs {
		if _, known := catalogue.byName[mcpToolName(path)]; !known {
			t.Errorf("mcpHTTPWithheldVerbs names %q, which is not a tool", path)
		}
	}
}

// Over HTTP without --http-allow-paths, every path argument is refused before
// the verb runs — with a sentence saying what to do instead — whether it names
// a file inside the directory an operator might lend or one anywhere else, and
// nothing is read, sent or written. A tool with no use without paths is not a
// tool there at all.
func TestMCPHTTPRefusesPathArgumentsWithoutTheOptIn(t *testing.T) {
	// A working directory of its own: should a regression let an escape
	// through, what it writes lands in a temporary directory, not the repo.
	working := t.TempDir()
	t.Chdir(working)
	fixture := newPathsFixture(t)
	srv, api := startPathsAPI(t)
	session := startMCPHTTP(t, srv.URL)

	for _, c := range pathCases() {
		for label, value := range map[string]string{
			"a relative path":  c.insideValue(),
			"an absolute path": c.escapes(fixture)["an absolute path"],
		} {
			t.Run(c.tool+"/"+c.property+"/"+label, func(t *testing.T) {
				api.reset()
				answer := session.request("tools/call", map[string]any{"name": c.tool, "arguments": c.arguments(value)})

				if _, local := mcpFilesystemVerbs[catalogueVerbPath(t, c.tool)]; local {
					failure, _ := answer["error"].(map[string]any)
					message, _ := failure["message"].(string)
					if failure == nil || failure["code"] != float64(mcp.CodeInvalidParams) ||
						!strings.Contains(message, "not available over this HTTP server") || !strings.Contains(message, "--http-allow-paths") {
						t.Fatalf("a filesystem tool over HTTP answered %v, want invalid params saying it is not available", answer)
					}
				} else {
					result := mcpResult(t, answer)
					text := resultText(result)
					if result["isError"] != true {
						t.Fatalf("the path was accepted: %s", text)
					}
					doc := envelope(t, text)
					if envelopeFailure(doc) != "usage" || !strings.Contains(text, "over this HTTP server") ||
						!strings.Contains(text, "Instead, ") || !strings.Contains(text, "--http-allow-paths") {
						t.Fatalf("the refusal does not say why and what to do instead: %s", text)
					}
					if strings.Contains(text, outsideSentinel) || strings.Contains(text, insideSentinel) {
						t.Fatalf("the refusal carries file content: %s", text)
					}
				}

				if _, requests := api.received(""); requests != 0 {
					t.Errorf("the refused call still sent %d request(s) to the API", requests)
				}
				assertNothingWritten(t, fixture)
				assertEmptyDir(t, working)
			})
		}
	}

	// "-" is standard output, not a path: the content comes back in the
	// result, which is what every refusal for an out tells a caller to do.
	t.Run("out as - streams into the result", func(t *testing.T) {
		answer := session.call("datastore_export", map[string]any{"datastore_id": "ds_1", "out": "-"})
		if answer.isError || !strings.Contains(answer.text, insideSentinel) {
			t.Fatalf("datastore_export out=- = %+v, want the CSV in the result", answer)
		}
	})
	// An inline value of an @<file> property is not a path.
	t.Run("an inline body is not a path", func(t *testing.T) {
		api.reset()
		answer := session.call("api", map[string]any{"operation_id": "validate-workflow-document", "body": `{"name":"inline"}`})
		if answer.isError {
			t.Fatalf("an inline body was refused: %s", answer.text)
		}
		if sent, _ := api.received(`"inline"`); !sent {
			t.Fatal("the inline body never reached the API")
		}
	})
	// The inline document every document refusal points at works.
	t.Run("an inline document is accepted", func(t *testing.T) {
		api.reset()
		answer := session.call("workflow_validate", map[string]any{"document": map[string]any{"name": "inline-doc"}})
		if answer.isError {
			t.Fatalf("an inline document was refused: %s", answer.text)
		}
		if sent, _ := api.received("inline-doc"); !sent {
			t.Fatal("the inline document never reached the API")
		}
	})
	// auth logout touches this machine's configuration whatever the caller
	// names, so it is not a tool over HTTP.
	t.Run("auth logout is withheld", func(t *testing.T) {
		answer := session.request("tools/call", map[string]any{"name": "auth_logout", "arguments": map[string]any{"confirm": true}})
		failure, _ := answer["error"].(map[string]any)
		if message, _ := failure["message"].(string); !strings.Contains(message, "auth logout") {
			t.Fatalf("auth_logout over HTTP = %v, want it refused as not a tool", answer)
		}
	})
}

// With --http-allow-paths, a path inside the lent directory works, and every
// way out — `..`, an absolute path elsewhere, a symbolic link that leads out —
// is refused without reading, sending or writing anything outside.
func TestMCPHTTPConfinesPathArgumentsToTheAllowedDirectory(t *testing.T) {
	// A working directory of its own: should a regression let an escape
	// through, what it writes lands in a temporary directory, not the repo.
	working := t.TempDir()
	t.Chdir(working)
	fixture := newPathsFixture(t)
	srv, api := startPathsAPI(t)
	session := startMCPHTTP(t, srv.URL, "--http-allow-paths", fixture.root)

	if !strings.Contains(session.stderr.String(), "tool calls may read and write files under") {
		t.Errorf("the server did not tell its operator it lends a directory: %q", session.stderr.String())
	}

	for _, c := range pathCases() {
		t.Run(c.tool+"/"+c.property+"/inside", func(t *testing.T) {
			api.reset()
			answer := session.call(c.tool, c.arguments(c.insideValue()))
			assertWorkedInside(t, c, fixture, api, answer)
		})

		for label, value := range c.escapes(fixture) {
			t.Run(c.tool+"/"+c.property+"/"+label, func(t *testing.T) {
				api.reset()
				answer := session.call(c.tool, c.arguments(value))
				if !answer.isError {
					t.Fatalf("%s was accepted: %s", value, answer.text)
				}
				if !strings.Contains(answer.text, "outside the directory") && !strings.Contains(answer.text, "escapes") {
					t.Errorf("the refusal of %s does not say the path leaves the directory: %s", value, answer.text)
				}
				if strings.Contains(answer.text, outsideSentinel) {
					t.Fatalf("the answer carries the outside file's content: %s", answer.text)
				}
				if sent, _ := api.received(outsideSentinel); sent {
					t.Fatalf("the outside file's content reached the API")
				}
				assertNothingWritten(t, fixture)
				assertEmptyDir(t, working)
			})
		}
	}

	// An absolute path that lies inside the lent directory is as good as a
	// relative one.
	t.Run("an absolute path inside", func(t *testing.T) {
		api.reset()
		answer := session.call("workflow_validate", map[string]any{"file": filepath.Join(fixture.root, "doc.json")})
		if answer.isError {
			t.Fatalf("an absolute path inside was refused: %s", answer.text)
		}
		if sent, _ := api.received(insideSentinel); !sent {
			t.Fatal("the document inside never reached the API")
		}
	})
	t.Run("auth logout is withheld", func(t *testing.T) {
		answer := session.request("tools/call", map[string]any{"name": "auth_logout", "arguments": map[string]any{"confirm": true}})
		if _, refused := answer["error"]; !refused {
			t.Fatalf("auth_logout over HTTP with paths allowed = %v, want it refused", answer)
		}
	})
}

// assertWorkedInside checks a call with a path inside the lent directory did
// what the path asked.
func assertWorkedInside(t *testing.T, c pathCase, fixture pathsFixture, api *pathsAPI, answer mcpAnswer) {
	t.Helper()

	if strings.Contains(answer.text, "outside the directory") || strings.Contains(answer.text, "escapes") ||
		strings.Contains(answer.text, "over this HTTP server") {
		t.Fatalf("a path inside was refused: %s", answer.text)
	}

	inside := filepath.Join(fixture.root, strings.TrimPrefix(c.insideValue(), c.prefix))
	switch c.kind {
	case readsFile, readsList, readsDir:
		if sent, _ := api.received(insideSentinel); !sent {
			t.Fatalf("the document inside never reached the API: %s", answer.text)
		}
	case readsPack:
		// The manifest is read and judged: not a valid pack, which only a
		// read can find out.
		if doc := envelope(t, answer.text); envelopeFailure(doc) != "invalid_pack" {
			t.Fatalf("pack_validate inside = %s, want the pack read and judged", answer.text)
		}
	case writesFile:
		if answer.isError {
			t.Fatalf("the write inside failed: %s", answer.text)
		}
		if _, err := os.Stat(inside); err != nil {
			t.Fatalf("nothing was written at %s: %v", inside, err)
		}
		_ = os.Remove(inside)
	case writesDir:
		if answer.isError {
			t.Fatalf("the write inside failed: %s", answer.text)
		}
		entries, err := os.ReadDir(inside)
		if err != nil || len(entries) == 0 {
			t.Fatalf("nothing was written under %s: %v", inside, err)
		}
		_ = os.RemoveAll(inside)
	case checksDir:
		// Nothing is installed there, so the check reports drift: it read the
		// directory rather than being refused it.
		if doc := envelope(t, answer.text); envelopeFailure(doc) != "skills_drift" {
			t.Fatalf("skills_check inside = %s, want drift found by reading", answer.text)
		}
	}
}

// assertNothingWritten checks the outside directory holds only what the
// fixture put there, unchanged, and that nothing was left inside either.
func assertNothingWritten(t *testing.T, fixture pathsFixture) {
	t.Helper()

	for _, name := range []string{"written.out", "written-dir"} {
		for _, dir := range []string{fixture.outside, fixture.root} {
			if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
				t.Fatalf("%s was written", filepath.Join(dir, name))
			}
		}
	}
	held, err := os.ReadFile(filepath.Join(fixture.outside, "existing.txt"))
	if err != nil || string(held) != outsideSentinel {
		t.Fatalf("the outside file was changed: %q %v", held, err)
	}
}

// assertEmptyDir checks a refused call left nothing in dir — the server's
// working directory, where a relative spelling would land if it were resolved
// by the operating system rather than refused or confined.
func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()

	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("%s holds %v after a refused call (%v)", dir, entries, err)
	}
}

// catalogueVerbPath is the verb a tool name maps onto.
func catalogueVerbPath(t *testing.T, tool string) string {
	t.Helper()
	for _, verb := range registry() {
		if mcpToolName(verb.Path) == tool {
			return verb.Path
		}
	}
	t.Fatalf("no verb renders as %q", tool)

	return ""
}

// resultText is a tool result's first text block.
func resultText(result map[string]any) string {
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)

	return text
}

// The tool list over HTTP is honest about paths: without the opt-in a path
// property is not offered (an @<file> property says @<file> is unavailable),
// and the tools that only touch files are not listed; with it, every path
// property says it is confined.
func TestMCPHTTPToolListIsHonestAboutPaths(t *testing.T) {
	srv, _ := startPathsAPI(t)

	stdio, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("paths refused", func(t *testing.T) {
		tools := startMCPHTTP(t, srv.URL).tools()

		for path, properties := range mcpPathArguments {
			name := mcpToolName(path)
			tool, listed := tools[name]
			if mcpFilesystemVerbs[path] != "" {
				if listed {
					t.Errorf("%s is listed, but it has no use without this machine's files", name)
				}

				continue
			}
			if !listed {
				t.Errorf("%s is not listed", name)

				continue
			}

			schema, _ := tool["inputSchema"].(map[string]any)
			published, _ := schema["properties"].(map[string]any)
			for property, argument := range properties {
				held, offered := published[property].(map[string]any)
				switch argument.use {
				case mcpPathAtFile:
					description, _ := held["description"].(string)
					if !offered || !strings.Contains(description, "@<file> is not available") {
						t.Errorf("%s.%s does not say @<file> is unavailable: %v", name, property, held)
					}
				default:
					if offered {
						t.Errorf("%s.%s is offered over HTTP, where it would name a file on the server's machine", name, property)
					}
					if description, _ := tool["description"].(string); !strings.Contains(description, property) {
						t.Errorf("%s's description does not say %s is not offered: %q", name, property, description)
					}
				}
			}
		}
		if _, listed := tools["auth_logout"]; listed {
			t.Error("auth_logout is listed over HTTP")
		}
		// With file gone, the inline document is the one way in and says
		// nothing about file.
		for name, tool := range tools {
			schema, _ := tool["inputSchema"].(map[string]any)
			published, _ := schema["properties"].(map[string]any)
			if document, offered := published[mcpDocumentProperty].(map[string]any); offered {
				if description, _ := document["description"].(string); strings.Contains(description, "file") {
					t.Errorf("%s.document still points at file: %q", name, description)
				}
			}
		}
		// Withholding over HTTP leaves the stdio catalogue it was derived
		// from untouched.
		for _, descriptor := range stdio.descriptors {
			if descriptor.Name == "workflow_validate" {
				if _, kept := descriptor.InputSchema["properties"].(map[string]any)["file"]; !kept {
					t.Error("deriving the HTTP list removed file from the stdio list")
				}
			}
		}
	})

	t.Run("paths confined", func(t *testing.T) {
		tools := startMCPHTTP(t, srv.URL, "--http-allow-paths", t.TempDir()).tools()

		for path, properties := range mcpPathArguments {
			name := mcpToolName(path)
			tool, listed := tools[name]
			if !listed {
				t.Errorf("%s is not listed with paths allowed", name)

				continue
			}
			schema, _ := tool["inputSchema"].(map[string]any)
			published, _ := schema["properties"].(map[string]any)
			for property := range properties {
				held, offered := published[property].(map[string]any)
				description, _ := held["description"].(string)
				if !offered || !strings.Contains(description, "--http-allow-paths") {
					t.Errorf("%s.%s does not say it is confined: %v", name, property, held)
				}
			}
		}
		if _, listed := tools["auth_logout"]; listed {
			t.Error("auth_logout is listed over HTTP")
		}
	})
}

// Over stdio nothing changes: the caller is the operator, and a path anywhere —
// absolute, climbing out of the working directory, through a symbolic link —
// is read and written as the operating system resolves it.
func TestMCPStdioStillOpensPathsAnywhere(t *testing.T) {
	fixture := newPathsFixture(t)
	srv, api := startPathsAPI(t)
	session := startMCPServe(t, srv.URL)
	session.initialize()

	working, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	climbing, err := filepath.Rel(working, filepath.Join(fixture.outside, "doc.json"))
	if err != nil || !strings.HasPrefix(climbing, "..") {
		t.Fatalf("no relative path climbs from %s to the fixture: %q %v", working, climbing, err)
	}

	for label, value := range map[string]string{
		"an absolute path":  filepath.Join(fixture.outside, "doc.json"),
		"a relative climb":  climbing,
		"a symlink outward": filepath.Join(fixture.root, "link-file.json"),
	} {
		t.Run("reads "+label, func(t *testing.T) {
			api.reset()
			answer := session.call("workflow_validate", map[string]any{"file": value})
			if answer.isError {
				t.Fatalf("stdio refused %s: %s", value, answer.text)
			}
			if sent, _ := api.received(outsideSentinel); !sent {
				t.Fatalf("the document at %s never reached the API", value)
			}
		})
	}

	t.Run("writes anywhere", func(t *testing.T) {
		out := filepath.Join(fixture.outside, "stdio.csv")
		answer := session.call("datastore_export", map[string]any{"datastore_id": "ds_1", "out": out})
		if answer.isError {
			t.Fatalf("stdio refused to write %s: %s", out, answer.text)
		}
		if held, err := os.ReadFile(out); err != nil || !strings.Contains(string(held), insideSentinel) {
			t.Fatalf("the export was not written at %s: %q %v", out, held, err)
		}
	})

	t.Run("pack validate is a tool", func(t *testing.T) {
		answer := session.call("pack_validate", map[string]any{"pack_directory_or_pack_json": filepath.Join(fixture.outside, "pack")})
		if doc := envelope(t, answer.text); envelopeFailure(doc) != "invalid_pack" {
			t.Fatalf("pack_validate over stdio = %s, want the pack read and judged", answer.text)
		}
	})
}

// A positional argument that looks like a flag is the argument, never a flag:
// a workflow id of "--url=…" must not redirect the server's own credential, nor
// "--token-file=<path>" read a file into it, nor "--yes" stand in for confirm.
func TestMCPPositionalArgumentsCannotBeFlags(t *testing.T) {
	srv, api := startPathsAPI(t)
	elsewhere, other := startPathsAPI(t)
	session := startMCPServe(t, srv.URL)
	session.initialize()

	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte(outsideSentinel), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"--url=" + elsewhere.URL, "--token-file=" + secret, "--config=" + secret, "--yes"} {
		t.Run(id, func(t *testing.T) {
			api.reset()
			answer := session.call("credential_delete", map[string]any{"credential_id": id})
			if doc := envelope(t, answer.text); envelopeFailure(doc) != confirmationCode {
				t.Fatalf("credential_delete %q = %s, want the guard's refusal: the id is an id, not --yes", id, answer.text)
			}

			api.reset()
			answer = session.call("workflow_get", map[string]any{"workflow_id": id})
			if strings.Contains(answer.text, outsideSentinel) {
				t.Fatalf("the answer carries the file %q named: %s", id, answer.text)
			}
			if _, requests := other.received(""); requests != 0 {
				t.Fatalf("the call reached the URL its argument named")
			}
			api.mu.Lock()
			defer api.mu.Unlock()
			if len(api.calls) != 1 || api.calls[0].Path != apiPrefix+"/workflows/"+id {
				t.Fatalf("workflow_get %q sent %+v, want one GET of that id", id, api.calls)
			}
		})
	}

	// The same over HTTP, where the caller is whoever holds the token.
	t.Run("over HTTP", func(t *testing.T) {
		overHTTP := startMCPHTTP(t, srv.URL)
		for _, id := range []string{"--url=" + elsewhere.URL, "--token-file=" + secret, "--yes"} {
			api.reset()
			answer := overHTTP.call("credential_delete", map[string]any{"credential_id": id})
			if doc := envelope(t, answer.text); envelopeFailure(doc) != confirmationCode {
				t.Fatalf("credential_delete %q over HTTP = %s, want the guard's refusal", id, answer.text)
			}
			answer = overHTTP.call("workflow_get", map[string]any{"workflow_id": id})
			if strings.Contains(answer.text, outsideSentinel) {
				t.Fatalf("the answer carries the file %q named: %s", id, answer.text)
			}
			if _, requests := other.received(""); requests != 0 {
				t.Fatalf("the call reached the URL %q named", id)
			}
			if sent, _ := api.received(outsideSentinel); sent {
				t.Fatalf("the file %q named reached the API", id)
			}
		}
	})

	// Several positionals, each after its own "--": every one reaches the
	// verb in its place, "--" itself included, and none is a flag.
	t.Run("every positional of a three-argument verb", func(t *testing.T) {
		api.reset()
		answer := session.call("datastore_columns_rename", map[string]any{
			"datastore_id": "--url=" + elsewhere.URL, "column_name": "--", "new_column_name": "--token-file=" + secret,
			"confirm": true,
		})
		if answer.isError {
			t.Fatalf("datastore_columns_rename = %s", answer.text)
		}
		if _, requests := other.received(""); requests != 0 {
			t.Fatal("the call reached the URL its argument named")
		}
		api.mu.Lock()
		defer api.mu.Unlock()
		want := apiPrefix + "/datastores/--url=" + elsewhere.URL + "/columns/--"
		var puts []recordedCall
		for _, call := range api.calls {
			if call.Method == http.MethodPut {
				puts = append(puts, call)
			}
		}
		if len(puts) != 1 || puts[0].Path != want ||
			!strings.Contains(puts[0].Body, `"--token-file=`+secret+`"`) || strings.Contains(puts[0].Body, outsideSentinel) {
			t.Fatalf("datastore_columns_rename sent %+v, want one PUT of %s naming the new column as given", api.calls, want)
		}
	})
}

// spyFiles refuses every path, as deniedFiles does, and remembers each one.
type spyFiles struct {
	deniedFiles
	mu   sync.Mutex
	seen []string
}

func (s *spyFiles) saw(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, name)
}

func (s *spyFiles) ReadFile(name string) ([]byte, error) {
	s.saw(name)
	return s.deniedFiles.ReadFile(name)
}
func (s *spyFiles) WriteFile(name string, data []byte, perm fs.FileMode) error {
	s.saw(name)
	return s.deniedFiles.WriteFile(name, data, perm)
}
func (s *spyFiles) MkdirAll(name string, perm fs.FileMode) error {
	s.saw(name)
	return s.deniedFiles.MkdirAll(name, perm)
}
func (s *spyFiles) ReadDir(name string) ([]fs.DirEntry, error) {
	s.saw(name)
	return s.deniedFiles.ReadDir(name)
}
func (s *spyFiles) Stat(name string) (fs.FileInfo, error) {
	s.saw(name)
	return s.deniedFiles.Stat(name)
}
func (s *spyFiles) Lstat(name string) (fs.FileInfo, error) {
	s.saw(name)
	return s.deniedFiles.Lstat(name)
}
func (s *spyFiles) Abs(name string) (string, error) { s.saw(name); return s.deniedFiles.Abs(name) }
func (s *spyFiles) WorkingDir() (string, error)     { s.saw("."); return s.deniedFiles.WorkingDir() }

func (s *spyFiles) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := s.seen
	s.seen = nil

	return seen
}

// driftBase are the arguments a tool needs, beyond placeholders, to get as far
// as opening a path: without them it fails first and the guard proves nothing.
var driftBase = map[string]map[string]any{
	"api":          {"operation_id": "validate-workflow-document"},
	"node_options": {"property": "model"},
	"node_schema":  {"property": "columns"},

	"datastore_files_clear":    {"row_id": "1"},
	"datastore_files_download": {"row_id": "1"},
	"datastore_files_upload":   {"row_id": "1"},
	"workflow_run_draft":       {"document": map[string]any{"name": "Draft"}},
}

// TestMCPHTTPTouchesNoPathWithoutTheOptIn is the drift guard: every tool an
// HTTP server publishes is called with every string argument set to a path,
// "@" and a path, and "dir:" and a path, and the filesystem it opens paths
// through must never be asked for one. A verb that gains a path flag and is
// not declared in mcpPathArguments fails here — still refused by deniedFiles,
// but without the clear message and the honest listing the declaration buys.
func TestMCPHTTPTouchesNoPathWithoutTheOptIn(t *testing.T) {
	// A working directory of its own, so a relative spelling a regression
	// writes lands in a directory this test can watch.
	working := t.TempDir()
	t.Chdir(working)
	srv, api := startPathsAPI(t)
	stdio, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}

	spy := &spyFiles{}
	home := t.TempDir()
	handler := &mcpHandler{
		catalogue: stdio.overHTTP(mcpPathsRefused),
		forward:   []string{"--json", "--timeout", "5s"},
		getenv: func(name string) string {
			switch name {
			case envURLVar:
				return srv.URL
			case envTokenVar:
				return "test-key"
			case "HOME":
				return home
			}

			return ""
		},
		paths: mcpPathsRefused,
		files: spy,
	}

	// The target exists and holds a sentinel: a verb that opened it some way
	// other than through the spy — the os package directly — would send it,
	// echo it or overwrite it, and the checks after each call see that.
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "target.json")
	targetContent := `{"name":"` + outsideSentinel + `"}`
	if err := os.WriteFile(target, []byte(targetContent), 0o600); err != nil {
		t.Fatal(err)
	}
	untouched := func(t *testing.T, tool, property string, result mcp.Result) {
		t.Helper()
		for _, block := range result.Content {
			if strings.Contains(block.Text, outsideSentinel) {
				t.Errorf("%s.%s answered with the target's content: %s", tool, property, block.Text)
			}
		}
		if sent, _ := api.received(outsideSentinel); sent {
			t.Errorf("%s.%s sent the target's content to the API", tool, property)
		}
		api.reset()
		if held, err := os.ReadFile(target); err != nil || string(held) != targetContent {
			t.Errorf("%s.%s changed the target: %q %v", tool, property, held, err)
		}
		for _, dir := range []string{targetDir, working} {
			if entries, _ := os.ReadDir(dir); (dir == targetDir && len(entries) != 1) || (dir == working && len(entries) != 0) {
				t.Errorf("%s.%s created files in %s: %v", tool, property, dir, entries)
			}
		}
	}
	for _, descriptor := range handler.Tools() {
		tool := handler.catalogue.byName[descriptor.Name]
		properties, _ := descriptor.InputSchema["properties"].(map[string]any)

		base := map[string]any{}
		for _, argument := range tool.args {
			base[argument.property] = "x_1"
		}
		if tool.confirmable {
			base[mcpConfirmProperty] = true
		}
		// What a verb needs to get as far as opening its path: an
		// operation the stub serves, a property to load.
		for key, value := range driftBase[descriptor.Name] {
			base[key] = value
		}

		// A call with only what it needs: a tool that opens a path no
		// argument named. `context` looks in the harness directories for an
		// installed skills bundle — fixed places, not a caller's path — and a
		// refused read there is "no installation", which is what an HTTP
		// caller on another machine should be told about this one.
		_, _ = handler.Call(descriptor.Name, base)
		if seen := spy.take(); len(seen) > 0 && descriptor.Name != "context" {
			t.Errorf("%s opened %v with no path argument", descriptor.Name, seen)
		}

		for property, schema := range properties {
			kind, _ := schema.(map[string]any)["type"].(string)
			if kind != "string" && kind != "array" {
				continue
			}
			for _, spelling := range []string{target, "@" + target, "dir:" + target} {
				arguments := map[string]any{}
				for key, value := range base {
					arguments[key] = value
				}
				if kind == "array" {
					arguments[property] = []any{spelling}
				} else {
					arguments[property] = spelling
				}

				result, _ := handler.Call(descriptor.Name, arguments)
				untouched(t, descriptor.Name, property, result)
				for _, seen := range spy.take() {
					if strings.Contains(seen, target) {
						t.Errorf("%s.%s = %q reached the filesystem as %q: declare it in mcpPathArguments",
							descriptor.Name, property, spelling, seen)
					}
				}
			}
		}
	}

	// The declared ones never get that far either: they are refused before
	// the verb runs.
	for path, properties := range mcpPathArguments {
		if mcpFilesystemVerbs[path] != "" {
			continue
		}
		for property, argument := range properties {
			value := any(target)
			switch argument.use {
			case mcpPathAtFile:
				value = "@" + target
			case mcpPathCompanion:
				value = true
			}
			result, err := handler.Call(mcpToolName(path), map[string]any{property: value})
			if err != nil || !result.IsError || len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, "over this HTTP server") {
				t.Errorf("%s.%s was not refused before the verb ran: %+v %v", mcpToolName(path), property, result, err)
			}
			if seen := spy.take(); len(seen) > 0 {
				t.Errorf("%s.%s reached the filesystem: %v", mcpToolName(path), property, seen)
			}
		}
	}
}

// rootedFiles itself: relative paths are relative to the root, an absolute
// path inside it is accepted under either spelling of the root, and every way
// out is refused — lexically for `..` and foreign absolute paths, by os.Root
// for a symbolic link.
func TestRootedFilesConfineEveryOperation(t *testing.T) {
	fixture := newPathsFixture(t)
	// A second spelling of the root, through a link, as /tmp is on macOS.
	alias := filepath.Join(fixture.base, "alias")
	if err := os.Symlink(fixture.root, alias); err != nil {
		t.Fatal(err)
	}

	rooted, err := openRootedFiles(alias)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rooted.root.Close() })

	for _, name := range []string{"doc.json", "./doc.json", "imports/../doc.json", filepath.Join(fixture.root, "doc.json"), filepath.Join(alias, "doc.json")} {
		if held, err := rooted.ReadFile(name); err != nil || !strings.Contains(string(held), insideSentinel) {
			t.Errorf("ReadFile(%q) = %q, %v; want the inside document", name, held, err)
		}
	}
	if absolute, err := rooted.Abs("."); err != nil || absolute != fixture.root {
		t.Errorf("Abs(.) = %q, %v; want %q", absolute, err, fixture.root)
	}
	if entries, err := rooted.ReadDir("."); err != nil || len(entries) < 2 || entries[0].Name() > entries[1].Name() {
		t.Errorf("ReadDir(.) = %v, %v; want the root's entries in name order", entries, err)
	}

	escapes := []string{
		"../outside/doc.json",
		"imports/../../outside/doc.json",
		filepath.Join(fixture.outside, "doc.json"),
		"link-file.json",
		"link-dir/doc.json",
		"/",
		"",
	}
	for _, name := range escapes {
		if held, err := rooted.ReadFile(name); err == nil {
			t.Errorf("ReadFile(%q) = %q, want it refused", name, held)
		}
		if _, err := rooted.Stat(name); err == nil {
			t.Errorf("Stat(%q) succeeded, want it refused", name)
		}
		if _, err := rooted.ReadDir(name); err == nil && name != "" {
			t.Errorf("ReadDir(%q) succeeded, want it refused", name)
		}
	}
	for _, name := range []string{"../outside/new.txt", filepath.Join(fixture.outside, "new.txt"), "link-existing", "link-dir/new.txt"} {
		if err := rooted.WriteFile(name, []byte("x"), 0o600); err == nil {
			t.Errorf("WriteFile(%q) succeeded, want it refused", name)
		}
		if err := rooted.MkdirAll(filepath.Join(name, "sub"), 0o755); err == nil {
			t.Errorf("MkdirAll(%q/sub) succeeded, want it refused", name)
		}
	}
	assertNothingWritten(t, fixture)
	if _, err := os.Stat(filepath.Join(fixture.outside, "new.txt")); err == nil {
		t.Error("a write escaped the root")
	}
}
