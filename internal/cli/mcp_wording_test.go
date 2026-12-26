package cli

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// shellWording is a sentence written for a terminal: a flag, a command to run,
// a standard stream.
var shellWording = regexp.MustCompile("--[a-z]|kilasflow [a-z]+|stdin|stdout|stderr")

// What the tool list says is about tools: no property is described by a flag
// or by a command line.
func TestMCPListingHasNoCommandLineWording(t *testing.T) {
	srv, _ := mcpStub(t, nil)
	session := startMCPServe(t, srv.URL)
	session.initialize()
	result, _ := session.request("tools/list", nil)["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) < 100 {
		t.Fatalf("listed %d tools, want all of them", len(tools))
	}
	for _, entry := range tools {
		tool, _ := entry.(map[string]any)
		if text, _ := tool["description"].(string); shellWording.MatchString(text) {
			t.Errorf("%s is described as %q", tool["name"], text)
		}
		schema, _ := tool["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		for name, declared := range properties {
			property, _ := declared.(map[string]any)
			if text, _ := property["description"].(string); shellWording.MatchString(text) {
				t.Errorf("%s: %s is described as %q", tool["name"], name, text)
			}
		}
	}
}

// Every tool that fails says what to do in a tool caller's words. Each is
// called with nothing but its required arguments, once as it is and once
// confirmed, on a server that refuses everything; a guarded one that was not
// confirmed asks for confirm: true, never for --yes.
func TestMCPFailuresHaveNoCommandLineWording(t *testing.T) {
	srv, _ := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		"/":                    jsonBody(http.StatusUnprocessableEntity, `{"title":"Unprocessable Entity","status":422,"detail":"the server says --yes to nothing"}`),
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		t.Fatal(err)
	}
	refused, failed := 0, 0
	for name, tool := range catalogue.byName {
		if mcpLocalRefusals[tool.verb.Path] != "" || name == "exec_tail" {
			// Those change this machine or wait for a stream.
			continue
		}
		arguments := map[string]any{}
		for _, arg := range tool.args {
			if !arg.optional {
				arguments[arg.property] = "zz"
			}
		}
		check := func(confirmed bool) {
			answer := session.call(name, arguments)
			if !answer.isError {
				return
			}
			failure, _ := envelope(t, answer.text)["error"].(map[string]any)
			message, _ := failure["message"].(string)
			// The server's own sentence is passed on as it is.
			if own := strings.Replace(message, "the server says --yes to nothing", "", 1); shellWording.MatchString(own) {
				t.Errorf("%s (confirm: %v) fails with %q", name, confirmed, message)
			}
			if tool.verb.Guarded && !confirmed {
				refused++
				if failure["code"] != confirmationCode || !strings.HasSuffix(message, "; "+mcpConfirmNext) {
					t.Errorf("%s without confirm fails with %q %q, want it to ask for confirm: true", name, failure["code"], message)
				}

				return
			}
			failed++
		}
		check(false)
		if tool.confirmable {
			arguments[mcpConfirmProperty] = true
			check(true)
		}
	}
	if refused < 30 || failed < 60 {
		t.Errorf("%d calls were refused and %d failed: the test no longer reaches the messages it reads", refused, failed)
	}
}

// The words a rewording changes, and those it leaves alone.
func TestMCPWording(t *testing.T) {
	flags := mcpVerbFlags(registryVerb(t, "workflow export"))
	for given, want := range map[string]string{
		"--all exports every workflow: pass --out-dir <directory> to say where": "all: true exports every workflow: pass out_dir to say where",
		"run `kilasflow schedule list` to see what exists":                      "run the schedule_list tool to see what exists",
		"`kilasflow skills install --force --scope user` replaces it":           "the skills_install tool with force and scope replaces it",
		"`kilasflow debug eval --help` shows the flags":                         "the input schema of the debug_eval tool shows the flags",
		"no document: pass --file <path>, or --file - to read it from stdin":    "no document: pass document with the document itself",
		"--yes is consent":          "confirm: true is consent",
		"raise --timeout":           "raise --timeout",
		"a text -- with --- dashes": "a text -- with --- dashes",
		"install it with `kilasflow pack install <directory> --yes`": "install it with `kilasflow pack install <directory> --yes`",
	} {
		if got := mcpWording(given, flags); got != want {
			t.Errorf("mcpWording(%q)\n = %q\nwant %q", given, got, want)
		}
	}
}

// What the caller typed comes back as it was typed, also where it reads like a
// flag, a command or one of the CLI's own asides.
func TestMCPWordingLeavesTheCallersTextAlone(t *testing.T) {
	srv, _ := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		"/":                    jsonBody(http.StatusOK, `{}`),
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()
	const typed = "note --filter x, `kilasflow schedule list`, or - for stdin \x000\x00 100%s"
	for _, row := range []struct {
		tool      string
		arguments map[string]any
		want      string
	}{
		{"datastore_rows", map[string]any{"datastore_id": "ds_1", "where": []any{typed}}, "where wants column=value, got " + strconv.Quote(typed) + "; any other operator goes in filter"},
		{"datastore_rows", map[string]any{"datastore_id": "ds_1", "where": []any{"a=1"}, "match": "--match"}, `match wants all or any; got "--match"`},
		{"run", map[string]any{"workflow_id": "wf_1", "input": "{--wait}"}, "input is not valid JSON: {--wait}"},
		{"tool_call", map[string]any{"tool_name": "t", "input": "{--input}"}, "input is not valid JSON: {--input}"},
		{"tool_call", map[string]any{"tool_name": "t", "input": "[1]"}, "input takes a JSON object"},
		{"debug_eval", map[string]any{"expression": "x", "execution": "x", "run": -1}, `invalid value "-1" for flag -run: it takes a whole number from 0`},
		{"workflow_export", map[string]any{"workflow_id": "--out", "all": true}, `workflow export all: true takes no arguments; got "--out"`},
	} {
		answer := session.call(row.tool, row.arguments)
		failure, _ := envelope(t, answer.text)["error"].(map[string]any)
		if message, _ := failure["message"].(string); !strings.HasPrefix(message, row.want) {
			t.Errorf("%s %v fails with\n %q, want\n %q", row.tool, row.arguments, message, row.want)
		}
	}
}

// An argument of the wrong type never reaches a verb, and is named by its
// property too.
func TestMCPTypeRefusalsNameTheProperty(t *testing.T) {
	srv, _ := mcpStub(t, nil)
	session := startMCPServe(t, srv.URL)
	session.initialize()
	for _, row := range []struct {
		tool      string
		arguments map[string]any
		want      string
	}{
		{"workflow_export", map[string]any{"out_dir": 1}, "out_dir takes a string"},
		{"workflow_export", map[string]any{"all": "yes"}, "all takes true or false"},
		{"debug_eval", map[string]any{"expression": "1", "item": "abc"}, "item takes a whole number"},
		{"datastore_rows", map[string]any{"datastore_id": "ds_1", "where": "a=1"}, "where takes a list of strings"},
		{"datastore_rows", map[string]any{"datastore_id": "ds_1", "where": []any{1}}, "where takes a list of strings"},
	} {
		failure, _ := session.request("tools/call", map[string]any{"name": row.tool, "arguments": row.arguments})["error"].(map[string]any)
		if failure["message"] != row.want {
			t.Errorf("%s with %v is refused with %v, want %q", row.tool, row.arguments, failure["message"], row.want)
		}
	}
}

// The same for a warning, and for a failure a batch put a file's name before.
func TestARewordedSentenceKeepsItsValues(t *testing.T) {
	verb := registryVerb(t, "workflow import")
	ctx := &Context{Env: Env{overMCP: true, Stderr: io.Discard}, Verb: verb}
	ctx.warn("run `kilasflow workflow get %s --verbose`, then pass --file %s", "wf_1", "/tmp/a --dir b.json")
	if want := "run the workflow_get tool, then pass file /tmp/a --dir b.json"; ctx.Warnings[0] != want {
		t.Errorf("warned %q, want %q", ctx.Warnings[0], want)
	}

	ctx.Flags = &GlobalFlags{SkillsUsed: "no-such-skill"}
	warnUnknownSkills(ctx)
	if want := "skills_used names a skill this binary"; !strings.HasPrefix(ctx.Warnings[1], want) {
		t.Errorf("warned %q, want it to start with %q", ctx.Warnings[1], want)
	}

	var failure *ExitError
	errors.As(annotatePathError("/tmp/--file.json", usageError("--file %q is empty", "--file")), &failure)
	if want := `/tmp/--file.json: file "--file" is empty; `; !strings.HasPrefix(mcpFailureMessage(failure, verb, false), want) {
		t.Errorf("failed with %q, want %q", mcpFailureMessage(failure, verb, false), want)
	}
}
