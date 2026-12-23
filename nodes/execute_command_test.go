//go:build unix

package nodes_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TestMain lets this binary be the supervisor a command runs under, as the
// server's own is.
func TestMain(m *testing.M) {
	if code, handled := codingagent.ServeRole(); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func commandRunner(t *testing.T) (*hostcommand.Runner, string) {
	t.Helper()
	root := t.TempDir()
	return hostcommand.New(hostcommand.Options{
		Home: "home", Root: root, Timeout: 20 * time.Second, MaxOutput: 1 << 20, MaxConcurrent: 4,
	}), filepath.Join(root, "home")
}

func runCommand(t *testing.T, runner *hostcommand.Runner, parameters map[string]any, request engine.Request, items ...map[string]any) ([]workflow.Item, error) {
	t.Helper()
	input := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		input = append(input, workflow.Item{JSON: item})
	}
	request.Execution = engine.ExecutionContext{ID: "exec-1", TenantID: "home"}
	output, err := nodes.NewExecuteCommandExecutor(runner).Execute(context.Background(),
		flowNode(t, nodes.ExecuteCommandNodeType, parameters), workflow.NodeInput{"main": input}, request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func fieldExpression(text string) map[string]any {
	return map[string]any{"mode": "expression", "value": text}
}

func rows(entries ...map[string]any) map[string]any {
	list := make([]any, 0, len(entries))
	for _, entry := range entries {
		list = append(list, entry)
	}
	return map[string]any{"values": list}
}

func TestExecuteCommandAnswersWhatTheCommandPrinted(t *testing.T) {
	runner, folder := commandRunner(t)
	for name, test := range map[string]struct {
		parameters map[string]any
		want       map[string]any
	}{
		"a line": {map[string]any{"command": "echo out; echo err >&2"}, map[string]any{"exitCode": 0.0, "stdout": "out", "stderr": "err"}},
		"a line with an expression": {map[string]any{"command": fieldExpression(`echo {{ $json.word }}-{{ $json.word }}`)},
			map[string]any{"exitCode": 0.0, "stdout": "one-one", "stderr": ""}},
		"text with braces is left alone": {map[string]any{"command": `echo '{{ $json.word }}'`},
			map[string]any{"exitCode": 0.0, "stdout": "{{ $json.word }}", "stderr": ""}},
		"a code that is no error": {map[string]any{"command": "echo no; exit 3", "options": map[string]any{"neverError": true}},
			map[string]any{"exitCode": 3.0, "stdout": "no", "stderr": ""}},
		"standard input": {map[string]any{"command": "tr a-z A-Z", "options": map[string]any{"input": fieldExpression("{{ $json.word }}")}},
			map[string]any{"exitCode": 0.0, "stdout": "ONE", "stderr": ""}},
		"a program": {map[string]any{"run": "program", "program": "printf", "arguments": rows(map[string]any{"value": "%s|"}, map[string]any{"value": fieldExpression("{{ $json.evil }}")}, map[string]any{"value": 7.0})},
			map[string]any{"exitCode": 0.0, "stdout": `"; touch hacked; $(touch hacked) '|7|`, "stderr": ""}},
		"a variable": {map[string]any{"command": `printf %s "$TEXT"`, "variables": rows(map[string]any{"name": "TEXT", "value": fieldExpression("{{ $json.evil }}")})},
			map[string]any{"exitCode": 0.0, "stdout": `"; touch hacked; $(touch hacked) '`, "stderr": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runCommand(t, runner, test.parameters, engine.Request{},
				map[string]any{"word": "one", "evil": `"; touch hacked; $(touch hacked) '`}, map[string]any{"word": "two"})
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 1 {
				t.Fatalf("%d items, want the one of the first", len(out))
			}
			for key, want := range test.want {
				if out[0].JSON[key] != want {
					t.Errorf("%s = %#v, want %#v", key, out[0].JSON[key], want)
				}
			}
			if len(out[0].JSON) != len(test.want) {
				t.Errorf("answer = %v", out[0].JSON)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(folder, "hacked")); err == nil {
		t.Error("text in an argument or a variable was run")
	}
}

func TestExecuteCommandRunsOnceOrForEveryItem(t *testing.T) {
	runner, _ := commandRunner(t)
	each := map[string]any{"executeOnce": false, "command": fieldExpression(`test {{ $json.n }} != 2 && echo n{{ $json.n }}`)}
	items := []map[string]any{{"n": 1}, {"n": 2}, {"n": 3}}

	if out, err := runCommand(t, runner, map[string]any{"command": "echo x"}, engine.Request{}, items...); err != nil || len(out) != 1 {
		t.Errorf("once: %v, %v", out, err)
	}
	if out, err := runCommand(t, runner, map[string]any{"command": "echo x"}, engine.Request{}); err != nil || len(out) != 0 {
		t.Errorf("without an item: %v, %v", out, err)
	}
	_, err := runCommand(t, runner, each, engine.Request{}, items...)
	wantErrorContaining(t, err, "the command failed with exit code 1", "it printed nothing")

	// Tolerated, the items that went well are kept.
	_, err = runCommand(t, runner, each, engine.Request{TolerateItemFailures: true}, items...)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || len(outcomes) != 3 {
		t.Fatalf("error = %v, want one outcome for each item", err)
	}
	for index, want := range []string{"n1", "", "n3"} {
		if failed := outcomes[index].Err != nil; failed != (want == "") {
			t.Errorf("item %d: %v", index, outcomes[index].Err)
		} else if !failed && outcomes[index].Items[0].JSON["stdout"] != want {
			t.Errorf("item %d answered %v", index, outcomes[index].Items[0].JSON)
		}
	}
	var batch *engine.BatchFailure
	if _, err = runCommand(t, runner, map[string]any{"command": "exit 1"}, engine.Request{TolerateItemFailures: true}, items...); !errors.As(err, &batch) {
		t.Errorf("one command for the batch failed with %v, want one failure for the batch", err)
	}
}

func TestExecuteCommandSaysWhyItFailed(t *testing.T) {
	runner, _ := commandRunner(t)
	for name, test := range map[string]struct {
		parameters map[string]any
		want       []string
	}{
		"its own words":        {map[string]any{"command": "echo first; echo 'No such filter' >&2; exit 8"}, []string{"exit code 8", "No such filter"}},
		"what it printed":      {map[string]any{"command": "echo only this; exit 1"}, []string{"exit code 1", "only this"}},
		"a missing program":    {map[string]any{"run": "program", "program": "no-such-program"}, []string{"not installed where KilasFlow runs"}},
		"too long":             {map[string]any{"command": "sleep 20", "options": map[string]any{"timeoutSeconds": 0.2}}, []string{"took longer than 200ms"}},
		"a limit that is none": {map[string]any{"command": "true", "options": map[string]any{"timeoutSeconds": fieldExpression("{{ 'soon' }}")}}, []string{"number of seconds", "soon"}},
		"a limit below zero":   {map[string]any{"command": "true", "options": map[string]any{"timeoutSeconds": -1.0}}, []string{"above zero"}},
		"an empty command":     {map[string]any{"command": fieldExpression("{{ '' }}")}, []string{"the command is empty"}},
		"a list for a command": {map[string]any{"command": fieldExpression("{{ [1] }}")}, []string{"the command must be text"}},
		"a NUL":                {map[string]any{"run": "program", "program": "echo", "arguments": rows(map[string]any{"value": "a\x00b"})}, []string{"NUL"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runCommand(t, runner, test.parameters, engine.Request{}, map[string]any{})
			wantErrorContaining(t, err, test.want...)
		})
	}
	_, err := runCommand(t, nil, map[string]any{"command": "true"}, engine.Request{}, map[string]any{})
	wantErrorContaining(t, err, "switched off", "commands.mode")
}

func TestAnExecuteCommandNodeIsCheckedWhenItIsSaved(t *testing.T) {
	definition := flowNode(t, nodes.ExecuteCommandNodeType, nil).Definition
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"no command":              {map[string]any{}, "command is required"},
		"a blank command":         {map[string]any{"command": "  "}, "command is required"},
		"no program":              {map[string]any{"run": "program"}, "program is required"},
		"a program from the data": {map[string]any{"run": "program", "program": fieldExpression("{{ $json.p }}")}, "cannot be an expression"},
		"another way":             {map[string]any{"run": "ssh", "command": "true"}, "not a way to run"},
		"a way from the data":     {map[string]any{"run": fieldExpression("{{ $json.r }}"), "command": "true"}, "cannot be an expression"},
		"a name from the data":    {map[string]any{"command": "true", "variables": rows(map[string]any{"name": fieldExpression("{{ $json.n }}"), "value": "x"})}, "cannot be an expression"},
		"a name that is none":     {map[string]any{"command": "true", "variables": rows(map[string]any{"name": "a=b", "value": "x"})}, "cannot be a variable's name"},
		"a line":                  {map[string]any{"command": "true"}, ""},
		"a line from the data":    {map[string]any{"command": fieldExpression("{{ $json.c }}")}, ""},
		"a program and arguments": {map[string]any{"run": "program", "program": "ffmpeg", "arguments": rows(map[string]any{"value": fieldExpression("{{ $json.a }}")})}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := definition.Validate(workflow.Node{ID: "n", Name: "Run", Type: nodes.ExecuteCommandNodeType, Parameters: test.parameters})
			if test.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			wantErrorContaining(t, err, test.want)
		})
	}
}

func TestAConfinedCallerMayNotUseAnExecuteCommandNode(t *testing.T) {
	document := workflow.Document{Nodes: []workflow.Node{
		{ID: "a", Name: "Start", Type: "kilasflow.manual"},
		{ID: "b", Name: "Render", Type: nodes.ExecuteCommandNodeType},
	}}
	if issues := nodes.ExecuteCommandIssues(document, "an embed session"); len(issues) != 1 || !strings.Contains(issues[0], "Render") {
		t.Errorf("issues = %q", issues)
	}
}
