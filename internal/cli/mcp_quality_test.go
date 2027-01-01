package cli

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/execution"
)

// The tests in this file are FEAT-0hdfzd's: what the MCP tool list says
// beyond the flags — annotations, enums, inline documents, descriptions — and
// where --skills-used is accepted.

// TestVerbOperationMethodsMatchTheServedDocument holds the method table the
// annotations are derived from to the OpenAPI document a real server
// publishes: every operation a verb names has an entry, every entry is the
// method the route is served under, and no entry outlives its verb.
func TestVerbOperationMethodsMatchTheServedDocument(t *testing.T) {
	srv := bootContractServer(t)

	response, err := http.Get(srv.URL + operationsPath)
	if err != nil {
		t.Fatalf("read the served document: %v", err)
	}
	defer response.Body.Close()
	document, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the served document: %v", err)
	}
	served, _, err := indexOperations(document)
	if err != nil {
		t.Fatalf("index the served document: %v", err)
	}

	named := map[string]bool{}
	for _, verb := range registry() {
		if verb.Operation == "" {
			if _, local := localVerbEffects[verb.Path]; !local && verb.Path != apiVerbPath && !mcpServerModes[verb.Path] {
				t.Errorf("verb %q drives no operation and has no entry in localVerbEffects", verb.Path)
			}

			continue
		}
		named[verb.Operation] = true

		method, known := verbOperationMethods[verb.Operation]
		if !known {
			t.Errorf("verb %q names %q, which verbOperationMethods has no method for", verb.Path, verb.Operation)

			continue
		}
		if operation, ok := served[verb.Operation]; !ok {
			t.Errorf("verb %q names %q, which the server does not serve", verb.Path, verb.Operation)
		} else if operation.Method != method {
			t.Errorf("%q is served as %s, but verbOperationMethods says %s", verb.Operation, operation.Method, method)
		}
	}
	for operation := range verbOperationMethods {
		if !named[operation] {
			t.Errorf("verbOperationMethods describes %q, which no verb drives", operation)
		}
	}
	for operation := range readingPosts {
		if verbOperationMethods[operation] != http.MethodPost {
			t.Errorf("readingPosts names %q, which is not a POST", operation)
		}
	}
}

// TestMCPAnnotationsFollowWhatAVerbDoes pins the derivation on the verbs whose
// answer is not the method's alone.
func TestMCPAnnotationsFollowWhatAVerbDoes(t *testing.T) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}

	type hints struct{ readOnly, destructive, idempotent bool }
	want := map[string]hints{
		// GET reads.
		"workflow_get": {readOnly: true},
		// POSTs that answer from their body and save nothing.
		"workflow_validate": {readOnly: true},
		"debug_eval":        {readOnly: true},
		"node_options":      {readOnly: true},
		// An additive write: not destructive, not idempotent.
		"workflow_create": {},
		"run":             {},
		// Guarded, so destructive whatever the method.
		"credential_create": {destructive: true},
		// DELETE is destructive and idempotent.
		"workflow_delete": {destructive: true, idempotent: true},
		// PUT is idempotent.
		"credential_update": {destructive: true, idempotent: true},
		// A POST whose repetition changes nothing.
		"workflow_activate": {destructive: true, idempotent: true},
		// A merge patch is a PATCH whose repetition changes nothing.
		"tenant_update": {destructive: true, idempotent: true},
		// Minting twice makes two keys; resetting a password twice ends the
		// sessions twice.
		"api_key_create":            {destructive: true},
		"tenant_users_set_password": {destructive: true},
		"tenant_users_disable":      {destructive: true, idempotent: true},
		"endpoint_list":             {readOnly: true},
		// A GET that can write a local file over another.
		"workflow_export": {destructive: true, idempotent: true},
		// An edit appends a revision, and the old one stays.
		"workflow_update": {idempotent: true},
		// Writes that replace a value nothing keeps, though they need no consent.
		"datastore_rows_update": {destructive: true, idempotent: true},
		"datastore_rows_upsert": {destructive: true},
		"datastore_rows_insert": {},
		"schedule_update":       {destructive: true, idempotent: true},
		// Local mutators.
		"auth_logout":    {destructive: true, idempotent: true},
		"skills_install": {destructive: true, idempotent: true},
		// The escape hatch is described by the worst operation it reaches.
		"api": {destructive: true},
	}

	for name, expected := range want {
		tool, known := catalogue.byName[name]
		if !known {
			t.Errorf("no tool %q", name)

			continue
		}
		annotations := tool.descriptor().Annotations
		got := hints{readOnly: *annotations.ReadOnlyHint}
		if annotations.DestructiveHint != nil {
			got.destructive = *annotations.DestructiveHint
		}
		if annotations.IdempotentHint != nil {
			got.idempotent = *annotations.IdempotentHint
		}
		if got != expected {
			t.Errorf("%s annotations = %+v, want %+v", name, got, expected)
		}
	}
}

// A tool name uses one separator, so a model spelling it from memory has one
// rule to follow.
func TestMCPToolNamesUseOneSeparator(t *testing.T) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range catalogue.descriptors {
		if strings.ContainsAny(descriptor.Name, "- ") {
			t.Errorf("tool %q mixes separators", descriptor.Name)
		}
	}
	if _, known := catalogue.byName["workflow_get_version"]; !known {
		t.Error("workflow get-version is not published as workflow_get_version")
	}
}

// A client still configured with a name from before the rename is told the
// name the tool has now, and the call is not run under the old one; a name
// that never existed is still an unknown tool.
func TestMCPAnOldToolNameIsAnsweredWithItsNewOne(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	for old, renamed := range map[string]string{
		"workflow_get-version":    "workflow_get_version",
		"workflow_publish-events": "workflow_publish_events",
	} {
		answer := session.request("tools/call", map[string]any{"name": old, "arguments": map[string]any{"workflow_id": "wf_1"}})
		failure, _ := answer["error"].(map[string]any)
		if failure == nil {
			t.Fatalf("%s was answered as a tool: %v", old, answer)
		}
		if message, _ := failure["message"].(string); !strings.Contains(message, renamed) {
			t.Errorf("%s refusal = %q, want it to name %s", old, message, renamed)
		}
	}
	if len(api.calls) != 0 {
		t.Errorf("an old tool name reached the API: %+v", api.calls)
	}

	answer := session.request("tools/call", map[string]any{"name": "workflow_get-nothing", "arguments": map[string]any{}})
	failure, _ := answer["error"].(map[string]any)
	if message, _ := failure["message"].(string); failure == nil || strings.Contains(message, "now called") {
		t.Errorf("an unknown name = %v, want the plain unknown-tool answer", answer)
	}
}

// Every positional argument has a description of what it is and where to find
// one, not of the command line it would have been typed on.
func TestMCPArgumentsHaveRealDescriptions(t *testing.T) {
	for _, verb := range registry() {
		for _, declared := range verb.Args {
			if _, described := mcpArgDescriptions[declared.Name]; !described {
				t.Errorf("verb %q's argument %q has no entry in mcpArgDescriptions", verb.Path, declared.Name)
			}
		}
	}

	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range catalogue.descriptors {
		if strings.Contains(descriptor.Description, "`") || strings.Contains(descriptor.Description, "--") ||
			strings.Contains(descriptor.Description, "<") {
			t.Errorf("tool %q describes itself in command-line syntax: %q", descriptor.Name, descriptor.Description)
		}
		properties, _ := descriptor.InputSchema["properties"].(map[string]any)
		for name, raw := range properties {
			property, _ := raw.(map[string]any)
			if text, _ := property["description"].(string); strings.Contains(text, "as `kilasflow") {
				t.Errorf("tool %q property %q has a circular description: %q", descriptor.Name, name, text)
			}
		}
	}
}

func TestMCPSummaryDropsCommandLineSyntax(t *testing.T) {
	flags := []mcpFlag{{name: "force", kind: mcpFlagBool}, {name: "name", kind: mcpFlagString}, {name: "out-dir", kind: mcpFlagString}, {name: "all", kind: mcpFlagBool}}
	for summary, want := range map[string]string{
		"list workflows, newest first (`--limit`, `--cursor`)":                         "list workflows, newest first",
		"append one column (`<datastoreId> <name> --type <type>`, guarded)":            "append one column",
		"import JSON as a draft (`--file <path>|-`, or `--dir <directory>`) (guarded)": "import JSON as a draft",
		"copy a workflow (`--name <name>` to rename the copy)":                         "copy a workflow (name to rename the copy)",
		"remove it; refused unless `--force` (guarded)":                                "remove it; refused unless force: true",
		"export (`--all --out-dir <dir>` writes every workflow)":                       "export (all: true with out_dir writes every workflow)",
		"list tenants (operator credential)":                                           "list tenants (operator credential)",
	} {
		if got := mcpSummary(summary, flags); got != want {
			t.Errorf("mcpSummary(%q) = %q, want %q", summary, got, want)
		}
	}
}

// A flag with a closed set publishes it, and the sets that mirror the server's
// own are held to the server's constants.
func TestMCPClosedSetsAreEnums(t *testing.T) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}
	property := func(tool, name string) map[string]any {
		t.Helper()
		properties, _ := catalogue.byName[tool].schema["properties"].(map[string]any)
		found, _ := properties[name].(map[string]any)
		if found == nil {
			t.Fatalf("tool %q has no property %q", tool, name)
		}

		return found
	}

	if got := property("datastore_columns_add", "type")["enum"]; !slices.Equal(got.([]string), datastoreColumnTypes) {
		t.Errorf("datastore_columns_add type enum = %v", got)
	}
	items, _ := property("exec_list", "status")["items"].(map[string]any)
	if items["enum"] == nil {
		t.Errorf("exec_list status items carry no enum: %v", items)
	}
	if got := property("workflow_export", "format")["enum"]; !slices.Equal(got.([]string), []string{"n8n"}) {
		t.Errorf("workflow_export format enum = %v", got)
	}
	if got := property("skills_install", "scope")["enum"]; got == nil {
		t.Error("skills_install scope carries no enum")
	}
	target := property("skills_install", "target")
	alternatives, _ := target["anyOf"].([]any)
	if len(alternatives) != 2 {
		t.Fatalf("skills_install target = %v, want the named targets or a dir: pattern", target)
	}

	engine := []string{
		string(execution.StatusQueued), string(execution.StatusRunning), string(execution.StatusCancelling),
		string(execution.StatusWaiting), string(execution.StatusSucceeded), string(execution.StatusFailed),
		string(execution.StatusCancelled),
	}
	if !sameSet(executionStatuses, engine) {
		t.Errorf("executionStatuses = %v, want the engine's %v", executionStatuses, engine)
	}

	columns := []string{
		string(datastore.ColumnString), string(datastore.ColumnNumber),
		string(datastore.ColumnBoolean), string(datastore.ColumnDate),
		string(datastore.ColumnInteger), string(datastore.ColumnDecimal), string(datastore.ColumnDateOnly),
		string(datastore.ColumnOptions), string(datastore.ColumnJSON), string(datastore.ColumnReference), string(datastore.ColumnFile),
	}
	declared := registryVerb(t, "datastore columns add").Choices["type"].Values
	if !sameSet(declared, columns) {
		t.Errorf("datastore columns add --type choices = %v, want the engine's %v", declared, columns)
	}
}

// TestExecutionStatusesMatchTheEngine is the name the exec verbs' comment
// gives the check above; it runs the same assertion on its own so a failure
// names the list that drifted.
func TestExecutionStatusesMatchTheEngine(t *testing.T) {
	for _, status := range executionStatuses {
		switch execution.Status(status) {
		case execution.StatusQueued, execution.StatusRunning, execution.StatusCancelling, execution.StatusWaiting,
			execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
		default:
			t.Errorf("executionStatuses lists %q, which is not an execution status", status)
		}
	}
}

// `auth login` is not a tool, and a call naming it is told where a token is
// stored instead of being told the tool does not exist.
func TestMCPWithholdsAuthLogin(t *testing.T) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}
	if _, published := catalogue.byName["auth_login"]; published {
		t.Fatal("auth_login is published as a tool")
	}

	srv, _ := mcpStub(t, map[string]http.HandlerFunc{})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	answer := session.request("tools/call", map[string]any{"name": "auth_login", "arguments": map[string]any{}})
	failure, _ := answer["error"].(map[string]any)
	if failure == nil {
		t.Fatalf("auth_login was answered: %v", answer)
	}
	if message, _ := failure["message"].(string); !strings.Contains(message, "kilasflow auth login") || !strings.Contains(message, "KILASFLOW_TOKEN") {
		t.Errorf("the refusal is %q, want it to name the terminal command and the environment", message)
	}
}

// Every local mutator the effects table names asks for confirm, and none other
// does.
func TestMCPLocalMutatorsAreTheEffectsTables(t *testing.T) {
	for path, effect := range localVerbEffects {
		_, refused := mcpLocalRefusals[path]
		switch {
		case mcpWithheldVerbs[path] != "":
			if refused {
				t.Errorf("%q is withheld and needs no refusal sentence", path)
			}
		case effect.localMutator != refused:
			t.Errorf("%q localMutator = %v, but a refusal sentence is present = %v", path, effect.localMutator, refused)
		}
	}
	for path := range mcpLocalRefusals {
		if _, known := localVerbEffects[path]; !known {
			t.Errorf("mcpLocalRefusals names %q, which is not a local verb", path)
		}
	}
}

// A tool that changes this machine's files writes nothing without confirm, and
// does what the CLI does with it.
func TestMCPLocalMutatorNeedsConfirm(t *testing.T) {
	srv, _ := mcpStub(t, map[string]http.HandlerFunc{})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	dir := t.TempDir()
	refused := session.call("skills_install", map[string]any{"target": "dir:" + dir})
	if !refused.isError {
		t.Fatalf("skills_install without confirm was not refused: %q", refused.text)
	}
	if failure := envelopeFailure(envelope(t, refused.text)); failure != confirmationCode {
		t.Fatalf("error.code = %q, want %q (text=%q)", failure, confirmationCode, refused.text)
	}
	if strings.Contains(refused.text, "--yes") {
		t.Errorf("the refusal names a command-line flag a tool caller cannot pass: %q", refused.text)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the refused call wrote %d entries", len(entries))
	}

	installed := session.call("skills_install", map[string]any{"target": "dir:" + dir, "confirm": true})
	if installed.isError {
		t.Fatalf("skills_install with confirm failed: %q", installed.text)
	}
	if entries, _ := os.ReadDir(dir); len(entries) == 0 {
		t.Fatal("the confirmed call wrote nothing")
	}
}

// A document verb takes the document inline: the server receives exactly the
// object the caller sent, and nothing is read from disk.
func TestMCPDocumentToolsTakeTheDocumentInline(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/validate": jsonBody(http.StatusOK, `{"valid":true,"issues":[]}`),
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	document := map[string]any{"schemaVersion": "1", "name": "Inline", "nodes": []any{}, "connections": []any{}}
	answer := session.call("workflow_validate", map[string]any{"document": document})
	if answer.isError {
		t.Fatalf("workflow_validate with an inline document failed: %q", answer.text)
	}

	if len(api.calls) != 1 {
		t.Fatalf("the call made %d requests, want one: %+v", len(api.calls), api.calls)
	}
	received := api.calls[0].Body
	var sent map[string]any
	if err := json.Unmarshal([]byte(received), &sent); err != nil {
		t.Fatalf("the server received %q, which is not the document: %v", received, err)
	}
	if sent["name"] != "Inline" {
		t.Errorf("the server received %v, want the inline document", sent)
	}

	path := filepath.Join(t.TempDir(), "wf.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	both := session.request("tools/call", map[string]any{"name": "workflow_validate", "arguments": map[string]any{"document": document, "file": path}})
	if both["error"] == nil {
		t.Errorf("a call with both file and document was accepted: %v", both)
	}
	notObject := session.request("tools/call", map[string]any{"name": "workflow_validate", "arguments": map[string]any{"document": "{}"}})
	if notObject["error"] == nil {
		t.Errorf("a document that is not an object was accepted: %v", notObject)
	}
}

// --skills-used is a flag of the verbs that write to the server and of no
// other: a read refuses it as an unknown flag, because nothing would record it.
func TestSkillsUsedIsRegisteredOnlyOnServerWrites(t *testing.T) {
	for _, verb := range registry() {
		set := newVerbFlagSet(verb)
		registered := set.Lookup(skillsUsedFlag) != nil
		if want := effectOf(verb).serverWrite; registered != want {
			t.Errorf("verb %q registers --skills-used = %v, want %v", verb.Path, registered, want)
		}
	}

	code, _, stdout, _ := runCLI(t, Env{
		Args:   []string{"workflow", "get", "wf_1", "--skills-used", "kilasflow-debugging", "--url", "http://127.0.0.1:1", "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitUsage {
		t.Fatalf("a read with --skills-used exited %d, want %d (stdout=%q)", code, ExitUsage, stdout)
	}
}

// An unknown skill name is warned about on stderr and in meta.warnings, and the
// write still goes ahead with the names as given.
func TestSkillsUsedWarnsAboutNamesTheBundleDoesNotShip(t *testing.T) {
	var header string
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows": func(w http.ResponseWriter, r *http.Request) {
			header = r.Header.Get(skillsUsedHeader)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"wf_1","name":"Orders"}`)
		},
	})

	path := filepath.Join(t.TempDir(), "wf.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":"1","name":"Orders","nodes":[],"connections":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, stdout, stderr := runCLI(t, Env{
		Args: []string{"workflow", "create", "--file", path, "--skills-used", "kilasflow-workflow-lifecycle,made-up-skill",
			"--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if header != "kilasflow-workflow-lifecycle,made-up-skill" {
		t.Errorf("X-KilasFlow-Skills-Used = %q, want the names as given", header)
	}
	if !strings.Contains(stderr, "made-up-skill") || strings.Contains(stderr, "kilasflow-workflow-lifecycle") {
		t.Errorf("stderr = %q, want a warning naming only the unknown skill", stderr)
	}

	meta, _ := envelope(t, stdout)["meta"].(map[string]any)
	warnings, _ := meta["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "made-up-skill") {
		t.Errorf("meta.warnings = %v, want one naming made-up-skill", meta["warnings"])
	}

	// Known names alone warn about nothing.
	code, _, stdout, stderr = runCLI(t, Env{
		Args:   []string{"workflow", "create", "--file", path, "--skills-used", "kilasflow-workflow-lifecycle", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK || stderr != "" {
		t.Errorf("a known skill: exit %d, stderr %q, want a quiet success", code, stderr)
	}
	if meta, _ := envelope(t, stdout)["meta"].(map[string]any); meta["warnings"] != nil {
		t.Errorf("meta.warnings = %v, want none", meta["warnings"])
	}
}

// newVerbFlagSet is the FlagSet run() builds for a verb.
func newVerbFlagSet(verb Verb) *flag.FlagSet {
	set := flag.NewFlagSet(verb.Path, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	registerVerbFlags(set, verb)

	return set
}

func registryVerb(t *testing.T, path string) Verb {
	t.Helper()
	for _, verb := range registry() {
		if verb.Path == path {
			return verb
		}
	}
	t.Fatalf("no verb %q", path)

	return Verb{}
}

func sameSet(left, right []string) bool {
	a, b := slices.Clone(left), slices.Clone(right)
	sort.Strings(a)
	sort.Strings(b)

	return slices.Equal(a, b)
}

// Every verb that reads --file takes the document inline, and the credential
// tools say what inline costs: the secret is in the client's transcript.
func TestMCPInlineDocumentsAreOfferedWhereverFileIs(t *testing.T) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatalf("buildMCPCatalogue() error = %v", err)
	}
	documents := map[string]string{}
	for _, tool := range catalogue.byName {
		if tool.document {
			property, _ := tool.descriptor().InputSchema["properties"].(map[string]any)[mcpDocumentProperty].(map[string]any)
			documents[tool.name], _ = property["description"].(string)
		}
	}
	want := []string{
		"embed_create_session", "tenant_users_create", "tenant_users_set_password",
		"credential_create", "credential_test_payload", "credential_update", "datastore_rows_import", "workflow_convert",
		"workflow_create", "workflow_import", "workflow_import_all", "workflow_run_draft", "workflow_update", "workflow_validate",
	}
	// The documents that carry a secret: these descriptions say so.
	secret := map[string]bool{
		"credential_create": true, "credential_update": true, "credential_test_payload": true,
		"tenant_users_create": true, "tenant_users_set_password": true,
	}
	got := make([]string, 0, len(documents))
	for name := range documents {
		got = append(got, name)
	}
	if !sameSet(got, want) {
		t.Errorf("tools taking an inline document = %v, want %v", got, want)
	}
	for name, description := range documents {
		warns := strings.Contains(description, "transcript")
		if secret[name] != warns {
			t.Errorf("%s document description = %q; warns about the transcript = %v, want %v", name, description, warns, secret[name])
		}
	}
}
