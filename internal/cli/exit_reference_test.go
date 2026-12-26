package cli

// BUG-b4cb1c: cli.md stated the exit codes by hand, and its error-code
// vocabulary had already fallen behind the binary (mcp_catalogue, mcp_transport
// and unexpected_shape were raised and never named). The tables are now written
// from this package's own table by scripts/docs-facts, and a second test reads
// the source for every error code the CLI can raise.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const cliReferencePath = "../../docs/src/content/docs/reference/cli.md"

const (
	exitCodesBegin = "<!-- generated:exit-codes -->"
	exitCodesEnd   = "<!-- /generated:exit-codes -->"
)

func TestCliMdExitCodeSectionIsGenerated(t *testing.T) {
	raw, err := os.ReadFile(cliReferencePath)
	if err != nil {
		t.Fatalf("read cli.md: %v", err)
	}
	page := string(raw)
	if strings.Count(page, exitCodesBegin) != 1 || strings.Count(page, exitCodesEnd) != 1 {
		t.Fatalf("cli.md must carry exactly one %s ... %s block around the exit-code tables; "+
			"run `make generate-docs-facts`", exitCodesBegin, exitCodesEnd)
	}
	from := strings.Index(page, exitCodesBegin) + len(exitCodesBegin)
	to := strings.Index(page, exitCodesEnd)
	if to < from {
		t.Fatalf("cli.md has %s before %s", exitCodesEnd, exitCodesBegin)
	}

	if got, want := strings.TrimSpace(page[from:to]), strings.TrimSpace(RenderExitCodeReference()); got != want {
		t.Errorf("cli.md's exit-code tables are not the ones the binary renders; run `make generate-docs-facts`\n"+
			"committed:\n%s\n\nrendered:\n%s", got, want)
	}
}

// The table is the contract's own list, so a constant added to exit.go without a
// row, or a row without a constant, is the drift this exists to catch.
func TestExitCodeTableHasARowForEveryExitConstant(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "exit.go", nil, 0)
	if err != nil {
		t.Fatalf("parse exit.go: %v", err)
	}
	constants := map[int]string{}
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			for index, name := range value.Names {
				if !strings.HasPrefix(name.Name, "Exit") || index >= len(value.Values) {
					continue
				}
				literal, ok := value.Values[index].(*ast.BasicLit)
				if !ok {
					continue
				}
				number, err := strconv.Atoi(literal.Value)
				if err != nil {
					t.Fatalf("%s = %s is not an integer", name.Name, literal.Value)
				}
				constants[number] = name.Name
			}
		}
	}
	if len(constants) < 7 {
		t.Fatalf("found %d Exit* constants in exit.go, want at least 7; the test is reading the wrong thing", len(constants))
	}

	rows := map[int]ExitCodeDoc{}
	for _, row := range ExitCodes() {
		if _, repeated := rows[row.Code]; repeated {
			t.Errorf("ExitCodes() lists code %d twice", row.Code)
		}
		if strings.TrimSpace(row.Meaning) == "" || strings.TrimSpace(row.Response) == "" {
			t.Errorf("ExitCodes() row %d has an empty meaning or response", row.Code)
		}
		rows[row.Code] = row
	}
	for number, name := range constants {
		if _, found := rows[number]; !found {
			t.Errorf("%s = %d has no row in ExitCodes()", name, number)
		}
	}
	for number := range rows {
		if _, found := constants[number]; !found {
			t.Errorf("ExitCodes() documents code %d, which no Exit* constant names", number)
		}
	}
}

// The status table is built by asking exitForStatus, not by restating it, so the
// check here is that the rendering carries what the function answers.
func TestStatusExitsAreWhatExitForStatusAnswers(t *testing.T) {
	rendered := RenderExitCodeReference()
	for _, want := range []string{
		"| `200`, `201`, `202`, `204` | 0 | — |",
		"| `400`, `422` | 2 | `bad_request` |",
		"| `401` | 3 | `unauthenticated` |",
		"| `403` | 3 | `scope_denied` |",
		"| `404` | 4 | `not_found` |",
		"| `409` | 5 | `conflict` |",
		"| `429` | 6 | `rate_limited` |",
		"| `503` | 6 | `not_ready` |",
		"| any other `5xx` | 1 | `server_error` |",
		"| any other status | 1 | `http_error` |",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("RenderExitCodeReference() has no row %q", want)
		}
	}

	for _, row := range StatusExits() {
		if strings.TrimSpace(row.Statuses) == "" {
			t.Errorf("StatusExits() has a row with no statuses: %+v", row)
		}
	}
}

// Code 3 is four refusals told apart by error.code, so each code in its table
// has to be one the CLI really uses with that exit.
func TestRefusalTableNamesTheCodesCodeThreeCarries(t *testing.T) {
	var codes []string
	for _, row := range refusals() {
		codes = append(codes, row.ErrCode)
		if strings.TrimSpace(row.Means) == "" {
			t.Errorf("refusal %q has no meaning", row.ErrCode)
		}
	}
	sort.Strings(codes)
	want := []string{confirmationCode, monthlyLimitCode, scopeDeniedCode, "unauthenticated"}
	sort.Strings(want)
	if strings.Join(codes, ",") != strings.Join(want, ",") {
		t.Fatalf("refusals() names %v, want %v", codes, want)
	}
	if exit, code := exitForStatus(401); exit != ExitRefused || code != "unauthenticated" {
		t.Errorf("exitForStatus(401) = %d %q, want %d unauthenticated", exit, code, ExitRefused)
	}
	if exit, code := exitForStatus(403); exit != ExitRefused || code != scopeDeniedCode {
		t.Errorf("exitForStatus(403) = %d %q, want %d %s", exit, code, ExitRefused, scopeDeniedCode)
	}
}

// raisedErrorCodes reads the CLI's own source for every error code it can put in
// error.code: each `ErrCode:` field of a composite literal (a string, or a
// constant the package declares) and each code exitForStatus returns.
func raisedErrorCodes(t *testing.T) map[string]string {
	t.Helper()
	fileSet := token.NewFileSet()
	// Every non-test Go file in the directory that belongs to package cli,
	// keyed by its name. parser.ParseDir did this before it was deprecated;
	// like it, this reads every file regardless of build tags, which is what
	// a scan for every code the CLI can raise wants.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read internal/cli: %v", err)
	}
	files := map[string]*ast.File{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, name, nil, 0)
		if err != nil {
			t.Fatalf("parse internal/cli: %v", err)
		}
		if file.Name.Name == "cli" {
			files[name] = file
		}
	}
	if len(files) == 0 {
		t.Fatal("package cli not found in the working directory")
	}

	constants := map[string]string{}
	for _, file := range files {
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for index, name := range value.Names {
					if index >= len(value.Values) {
						continue
					}
					if literal, ok := value.Values[index].(*ast.BasicLit); ok && literal.Kind == token.STRING {
						text, _ := strconv.Unquote(literal.Value)
						constants[name.Name] = text
					}
				}
			}
		}
	}

	raised := map[string]string{}
	record := func(expression ast.Expr, where string) {
		switch value := expression.(type) {
		case *ast.BasicLit:
			if value.Kind != token.STRING {
				return
			}
			text, _ := strconv.Unquote(value.Value)
			if text != "" {
				raised[text] = where
			}
		case *ast.Ident:
			if text, ok := constants[value.Name]; ok {
				if text != "" {
					raised[text] = where
				}

				return
			}
			// A variable (client.go builds one from a status) is covered by
			// the exitForStatus codes below; an unknown name is a code this
			// test cannot see, which is worth failing for.
			if value.Name != "errCode" && value.Name != "code" {
				t.Errorf("%s: ErrCode is %s, which is neither a string literal nor a constant this test can resolve; "+
					"give it one or teach the test", where, value.Name)
			}
		}
	}

	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.CompositeLit:
				// Only an ExitError's field is an error code the CLI raises; the
				// documentation tables in exit.go carry the same field name.
				if named, ok := current.Type.(*ast.Ident); !ok || named.Name != "ExitError" {
					return true
				}
				for _, element := range current.Elts {
					pair, ok := element.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if key, ok := pair.Key.(*ast.Ident); ok && key.Name == "ErrCode" {
						record(pair.Value, fileSet.Position(pair.Pos()).String())
					}
				}
			case *ast.FuncDecl:
				if current.Name.Name != "exitForStatus" {
					return true
				}
				ast.Inspect(current, func(inner ast.Node) bool {
					if returned, ok := inner.(*ast.ReturnStmt); ok && len(returned.Results) == 2 {
						record(returned.Results[1], name+": exitForStatus")
					}

					return true
				})
			}

			return true
		})
	}

	return raised
}

func TestEveryErrorCodeTheCLIRaisesIsDocumented(t *testing.T) {
	raw, err := os.ReadFile(cliReferencePath)
	if err != nil {
		t.Fatalf("read cli.md: %v", err)
	}
	page := string(raw)

	raised := raisedErrorCodes(t)
	if len(raised) < 15 {
		t.Fatalf("found only %d error codes in the CLI's source (%v); the test is reading the wrong thing", len(raised), raised)
	}
	codes := make([]string, 0, len(raised))
	for code := range raised {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		if !strings.Contains(page, "`"+code+"`") {
			t.Errorf("cli.md never names the error code `%s` (raised at %s) in backticks; add it to the vocabulary "+
				"under \"Exit codes\" or to the section of the verb that raises it", code, raised[code])
		}
	}
}

// Every failure is reported with what to do about it (FEAT-fs3pjr, CLI-14), and
// the sentence comes from nextActions when the site that raised the failure
// names none. So a code with no row there is a failure that stops at "what went
// wrong", which is what this fails for.
func TestEveryErrorCodeHasANextAction(t *testing.T) {
	raised := raisedErrorCodes(t)
	// asExitError gives this code to any error that is not an ExitError.
	raised["error"] = "cli.go: asExitError"

	for code, where := range raised {
		if strings.TrimSpace(nextActions[code]) == "" {
			t.Errorf("error code %q (raised at %s) has no row in nextActions; say what a caller should do next", code, where)
		}
	}
	for code := range nextActions {
		if _, found := raised[code]; !found {
			t.Errorf("nextActions has a row for %q, a code the CLI never raises", code)
		}
	}
}

// A next action that names a command the binary does not have sends the caller
// to another failure, so every `kilasflow …` a row quotes has to be a verb.
func TestNextActionsNameRealCommands(t *testing.T) {
	verbs := registry()
	sentences := map[string]string{}
	for code, sentence := range nextActions {
		sentences["nextActions["+code+"]"] = sentence
	}
	for verb, byCode := range verbNextActions {
		if _, found := lookupVerb(verbs, verb); !found {
			t.Errorf("verbNextActions names %q, which is not a verb", verb)
		}
		for code, sentence := range byCode {
			sentences["verbNextActions["+verb+"]["+code+"]"] = sentence
		}
	}

	for where, sentence := range sentences {
		parts := strings.Split(sentence, "`")
		for index := 1; index < len(parts); index += 2 {
			command := strings.ReplaceAll(parts[index], "{verb}", "workflow get")
			words := strings.Fields(command)
			if len(words) < 2 || words[0] != "kilasflow" {
				t.Errorf("%s quotes %q, which is not a kilasflow command", where, parts[index])

				continue
			}
			if _, _, found := splitVerb(verbs, words[1:]); !found {
				t.Errorf("%s quotes `%s`, which names no verb", where, command)
			}
		}
	}
}

// Standalone rather than a case of TestErrorEnvelopeCarriesTheProblemDocumentVerbatim:
// that test pins one status's envelope fields, and this one walks every kind of
// failure through both output modes to read the sentence a caller is left with.
func TestEveryReportedFailureNamesTheNextAction(t *testing.T) {
	problem := func(status int, detail string) http.HandlerFunc {
		return problemBody(status, `{"title":"x","status":`+strconv.Itoa(status)+`,"detail":"`+detail+`"}`)
	}
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows":                        problem(http.StatusUnauthorized, "this request is not authenticated"),
		apiPrefix + "/datastores":                       problem(http.StatusForbidden, "This agent token cannot read."),
		apiPrefix + "/workflows/wf_x":                   problem(http.StatusNotFound, "workflow not found"),
		apiPrefix + "/workflows/wf_1/versions/wfv_nope": problem(http.StatusNotFound, "workflow not found"),
		apiPrefix + "/executions/exec_1/retry":          problem(http.StatusConflict, "execution is still running"),
		apiPrefix + "/executions/exec_1/eval":           problem(http.StatusUnprocessableEntity, "the execution's trace has no such node: Prepare"),
		apiPrefix + "/executions":                       problem(http.StatusTooManyRequests, "slow down"),
		apiPrefix + "/executions/exec_month/retry": problemBody(http.StatusTooManyRequests, `{"title":"x","status":429,"detail":"this workspace has used its 5 runs for this month",`+
			`"errors":[{"message":"x","value":{"code":"monthly_execution_limit_reached","limit":5}}]}`),
		apiPrefix + "/ready":       problem(http.StatusServiceUnavailable, "migrations outstanding"),
		apiPrefix + "/health":      problem(http.StatusInternalServerError, "boom"),
		apiPrefix + "/credentials": jsonBody(http.StatusTeapot, `"short and stout"`),
		apiPrefix + "/node-types":  jsonBody(http.StatusOK, `"not a list"`),
	})

	cases := []struct {
		name string
		args []string
		code string
		// reason is the failure's own text, which the next action must follow
		// rather than replace.
		reason string
		next   string
		// terminal is what stderr carries instead, for the one failure whose
		// human form is the help itself rather than a pointer to it.
		terminal string
	}{
		{name: "401", args: []string{"workflow", "list"}, code: "unauthenticated", reason: "this request is not authenticated", next: "`kilasflow auth login"},
		{name: "403", args: []string{"datastore", "list"}, code: "scope_denied", reason: "This agent token cannot read", next: "`kilasflow auth whoami` lists the scopes"},
		{name: "404", args: []string{"workflow", "get", "wf_x"}, code: "not_found", reason: "workflow not found", next: "`kilasflow workflow list`"},
		{name: "404 on a revision", args: []string{"workflow", "get-version", "wf_1", "wfv_nope"}, code: "not_found", reason: "workflow not found", next: "`kilasflow workflow versions <workflow id>`"},
		{name: "409", args: []string{"exec", "retry", "exec_1"}, code: "conflict", reason: "execution is still running", next: "read the resource again"},
		{name: "422 on an unknown node", args: []string{"debug", "eval", "$json.a", "--execution", "exec_1", "--node", "Prepare"}, code: "bad_request", reason: "no such node: Prepare", next: "`kilasflow exec get <execution id>`"},
		{name: "429", args: []string{"exec", "list"}, code: "rate_limited", reason: "slow down", next: "wait, then run it again"},
		{name: "429 for the month", args: []string{"exec", "retry", "exec_month"}, code: "monthly_execution_limit_reached", reason: "has used its 5 runs", next: "do not retry: `kilasflow usage`"},
		{name: "503", args: []string{"ready"}, code: "not_ready", reason: "migrations outstanding", next: "`kilasflow ready`"},
		{name: "500", args: []string{"health"}, code: "server_error", reason: "boom", next: "report it"},
		{name: "an unnamed status", args: []string{"credential", "list"}, code: "http_error", reason: "HTTP 418", next: "`kilasflow health`"},
		{name: "an unreadable response", args: []string{"node", "list"}, code: "unexpected_response", reason: "is not a page", next: "`kilasflow version`"},
		{name: "a missing argument", args: []string{"workflow", "get"}, code: "usage", reason: "no workflow id", next: "`kilasflow workflow get --help`"},
		{name: "an unknown flag", args: []string{"workflow", "list", "--nope"}, code: "usage", reason: "-nope", next: "`kilasflow workflow list --help`", terminal: "usage: kilasflow workflow list"},
		{name: "an unknown command", args: []string{"wrokflow"}, code: "usage", reason: `unknown command "wrokflow"`, next: "`kilasflow help`"},
		{name: "an unknown verb of a noun", args: []string{"workflow", "frobnicate"}, code: "usage", reason: `unknown workflow verb "frobnicate"`, next: "`kilasflow workflow --help`"},
		{name: "a guarded verb without --yes", args: []string{"workflow", "delete", "wf_x"}, code: "confirmation_required", reason: "workflow delete", next: "pass --yes to confirm"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, stdout, _ := runCLI(t, Env{
				Args:   append(append([]string{}, tc.args...), "--url", srv.URL, "--json"),
				Getenv: homeEnv(t.TempDir(), nil),
			})
			failure, _ := envelope(t, stdout)["error"].(map[string]any)
			if failure["code"] != tc.code {
				t.Fatalf("error.code = %v, want %s (stdout=%q)", failure["code"], tc.code, stdout)
			}
			message, _ := failure["message"].(string)
			reasonAt, nextAt := strings.Index(message, tc.reason), strings.Index(message, tc.next)
			if reasonAt < 0 || nextAt < reasonAt {
				t.Errorf("error.message = %q, want %q and then %q", message, tc.reason, tc.next)
			}

			// A person at a terminal is told the same thing on stderr.
			_, _, _, stderr := runCLI(t, Env{
				Args:   append(append([]string{}, tc.args...), "--url", srv.URL),
				Getenv: homeEnv(t.TempDir(), nil),
				TTY:    true,
			})
			want := tc.next
			if tc.terminal != "" {
				want = tc.terminal
			}
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr = %q, want it to name %q", stderr, want)
			}
		})
	}
}
