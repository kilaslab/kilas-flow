package cli

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// shellWording is a sentence written for a terminal: a flag, a command to run,
// standard input.
var shellWording = regexp.MustCompile("--[a-z]|kilasflow [a-z]+|stdin")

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
