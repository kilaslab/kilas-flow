package cli

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// A refusal's headline is the same for every broken workflow, so a terminal
// also gets the list the server sent: what is wrong, and where. Against the
// real API, for each verb that has a workflow compiled.
func TestARefusedWorkflowSaysWhyOnATerminal(t *testing.T) {
	srv, _ := bootSubworkflowServer(t)
	run := func(args ...string) (int, string) {
		code, _, stdout, stderr := runCLI(t, Env{
			Args: append(args, "--url", srv.URL), TTY: true, Stdin: strings.NewReader(brokenDocument), Getenv: homeEnv(t.TempDir(), nil),
		})

		return code, stdout + stderr
	}
	code, id := run("workflow", "create", "--file", "-", "--quiet")
	id = strings.TrimSpace(id)
	if code != ExitOK || id == "" {
		t.Fatalf("create = %d %q", code, id)
	}
	for _, args := range [][]string{
		{"workflow", "activate", id, "--yes"},
		{"workflow", "activate", id, "--yes", "--quiet"},
		{"run", id},
		{"workflow", "run-draft", id, "--file", "-"},
		{"api", "run-workflow", "--path", "id=" + id},
	} {
		code, printed := run(args...)
		if code != ExitUsage {
			t.Errorf("%v = %d %q, want exit %d", args, code, printed, ExitUsage)
		}
		for _, want := range []string{
			"kilasflow: workflow validation failed; ",
			"\n  connection c1 (body/connections/0): connection must reference declared source and target ports; " +
				"node \"Call API\" has no input \"nope\", only \"main\"\n",
			"\n  node call (body/nodes/1/parameters/url): node \"call\": url is required\n",
		} {
			if !strings.Contains(printed, want) {
				t.Errorf("%v printed %q\nwant it to contain %q", args, printed, want)
			}
		}
	}
}

const brokenDocument = `{
  "schemaVersion": 1,
  "name": "Broken",
  "nodes": [
    {"id": "hook", "name": "Webhook", "type": "kilasflow.webhook", "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": {"path": "broken", "httpMethod": "POST"}},
    {"id": "call", "name": "Call API", "type": "kilasflow.httpRequest", "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": {}}
  ],
  "connections": [
    {"id": "c1", "kind": "main", "source": {"nodeId": "hook", "port": "main"}, "target": {"nodeId": "call", "port": "nope"}}
  ],
  "settings": {}
}`

// The list is every problem but those the headline has already said, on one
// line each whatever they hold; an envelope carries the document instead.
func TestAFailureListsTheServersReasons(t *testing.T) {
	// long is a document with that many problems, and how the first lines of
	// it are printed.
	long := func(count, printed int) (string, string) {
		issues, lines := make([]string, count), ""
		for index := range issues {
			issues[index] = fmt.Sprintf(`{"message":"required","location":"body.f%d"}`, index)
			if index < printed {
				lines += fmt.Sprintf("  body.f%d: required\n", index)
			}
		}

		return `{"status":422,"detail":"validation failed","errors":[` + strings.Join(issues, ",") + `]}`, lines
	}
	twenty, twentyLines := long(20, 20)
	many, manyLines := long(400, 20)

	for _, row := range []struct{ name, problem, want string }{
		{"a schema failure", `{"status":422,"detail":"validation failed","errors":[{"message":"expected string","location":"body.name","value":5},{"message":"unexpected property","location":"body.nmae"}]}`,
			"  body.name: expected string\n  body.nmae: unexpected property\n"},
		{"the headline repeated", `{"status":422,"detail":"cron never fires","errors":[{"message":"cron never fires","location":"body.cron"}]}`, ""},
		{"no place", `{"status":422,"detail":"no","errors":[{"message":"the first"},{"message":"the second","value":{"nodeId":"n1"}}]}`, "  the first\n  node n1: the second\n"},
		{"a line break and a terminal code", `{"status":422,"detail":"no","errors":[{"message":"a\nb\u001b[31m","location":"body"}]}`, "  body: a\\nb\\x1b[31m\n"},
		{"the headline holds a message", `{"status":422,"detail":"the field is required","errors":[{"message":"required","location":"body.name"}]}`, "  body.name: required\n"},
		{"the headline is the first of two", `{"status":422,"detail":"required","errors":[{"message":"required","location":"body.name"},{"message":"required","location":"body.type"}]}`,
			"  body.name: required\n  body.type: required\n"},
		{"as many as fit", twenty, twentyLines},
		{"more than fit", many, manyLines + "  … and 380 more; --json lists all\n"},
		{"no list", `{"status":422,"detail":"no"}`, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			srv := stubAPI(t, newRecordingAPI(map[string]http.HandlerFunc{"/": jsonBody(http.StatusUnprocessableEntity, row.problem)}).routesFor(t))
			for _, mode := range []string{"", "--quiet"} {
				args := []string{"schedule", "list", "--url", srv.URL}
				if mode != "" {
					args = append(args, mode)
				}
				_, _, _, stderr := runCLI(t, Env{Args: args, TTY: true, Getenv: homeEnv(t.TempDir(), nil)})
				if _, listed, _ := strings.Cut(stderr, "\n"); listed != row.want {
					t.Errorf("%v listed %q, want %q", args, listed, row.want)
				}
			}
			_, _, stdout, stderr := runCLI(t, Env{Args: []string{"schedule", "list", "--url", srv.URL, "--json"}, TTY: true, Getenv: homeEnv(t.TempDir(), nil)})
			if envelope(t, stdout)["ok"] != false || stderr != "" {
				t.Errorf("--json printed %q and on stderr %q, want the envelope alone", stdout, stderr)
			}
		})
	}
}

// The headline is the server's text too, so it cannot act on the terminal, and
// it stays one line.
func TestAHeadlineCannotActOnTheTerminal(t *testing.T) {
	problem := `{"status":422,"detail":"no \u001b[31mred\u001b[0m\nkilasflow: done – é"}`
	srv := stubAPI(t, newRecordingAPI(map[string]http.HandlerFunc{"/": jsonBody(http.StatusUnprocessableEntity, problem)}).routesFor(t))
	_, _, _, stderr := runCLI(t, Env{Args: []string{"schedule", "list", "--url", srv.URL}, TTY: true, Getenv: homeEnv(t.TempDir(), nil)})
	if want := `kilasflow: no \x1b[31mred\x1b[0m\nkilasflow: done – é; `; !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
		t.Errorf("printed %q, want one line that starts with %q", stderr, want)
	}
}
