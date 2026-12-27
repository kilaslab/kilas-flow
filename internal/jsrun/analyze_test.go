package jsrun_test

import (
	"encoding/json"
	"errors"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

func analyze(t *testing.T, source string) (jsrun.Analysis, error) {
	t.Helper()
	return jsrun.Analyze(source, jsrun.ModeAllItems)
}

// refusedFor asserts a body is refused in the one Refusal sentence, naming
// what it uses.
func refusedFor(t *testing.T, source, subject string) {
	t.Helper()
	_, err := analyze(t, source)
	if !errors.Is(err, jsrun.ErrUnsupported) {
		t.Fatalf("%q: Analyze() error = %v, want it refused", source, err)
	}
	if !strings.HasPrefix(err.Error(), "this node's code "+subject) || !strings.Contains(err.Error(), "which this server does not run") {
		t.Fatalf("%q: error = %q, want the refusal to say it %s", source, err, subject)
	}
}

func accepted(t *testing.T, source string) jsrun.Analysis {
	t.Helper()
	analysis, err := analyze(t, source)
	if err != nil {
		t.Fatalf("%q: Analyze() error = %v, want it accepted", source, err)
	}
	return analysis
}

func TestTheRefusalSentenceIsTheOneForEveryLanguage(t *testing.T) {
	got := jsrun.Refusal("is written in Python", "Use native nodes.")
	if want := "this node's code is written in Python, which this server does not run. Use native nodes."; got != want {
		t.Fatalf("Refusal() = %q, want %q", got, want)
	}
}

// The analyser reads a syntax tree, not text, so what a string or a comment
// merely mentions is not what the code does.
func TestAnalysisIgnoresStringsAndComments(t *testing.T) {
	analysis := accepted(t, strings.Join([]string{
		`const text = "this.getCredentials() require('fs') /\\p{L}/u for await import"`,
		`// require('child_process'); this.helpers.httpRequest()`,
		`/* async function* never() {} */`,
		"return [{ json: { text } }]",
	}, "\n"))
	if len(analysis.Requires) != 0 || analysis.UsesLuxon {
		t.Fatalf("analysis = %#v, want nothing found in strings and comments", analysis)
	}
}

func TestAnAsyncGeneratorIsRefusedByName(t *testing.T) {
	refusedFor(t, "async function* numbers() { yield 1 }\nreturn []", "uses an async generator")
	refusedFor(t, "const source = { async *numbers() { yield 1 } }\nreturn []", "uses an async generator")
}

func TestTheVAndDRegexFlagsAreRefused(t *testing.T) {
	refusedFor(t, "return [{ json: { ok: /[a]/v.test('a') } }]", `uses the regular-expression flag 'v'`)
	refusedFor(t, "return [{ json: { ok: /a/d.test('a') } }]", `uses the regular-expression flag 'd'`)
}

// goja accepts \p{…} under the u flag and matches nothing, so the code would
// run and compute something else. Without the u flag \p is just "p", as in
// every engine, and a doubled backslash is not an escape at all.
func TestUnicodePropertyEscapesAreRefusedOnlyWithTheUFlag(t *testing.T) {
	refusedFor(t, `return [{ json: { ok: /\p{L}+/u.test('é') } }]`, `uses a regular expression with \p{…} property escapes`)
	refusedFor(t, `return [{ json: { ok: new RegExp('\\P{Lu}', 'u').test('a') } }]`, `uses a regular expression with \p{…} property escapes`)
	accepted(t, `return [{ json: { ok: /\p{L}/.test('p{L}') } }]`)
	accepted(t, `return [{ json: { ok: /\\p{L}/u.test('\\p{L}') } }]`)
}

func TestForAwaitAndModulesAreRefusedByNameNotAsSyntaxErrors(t *testing.T) {
	refusedFor(t, "for await (const value of values) {}\nreturn []", "uses for await")
	refusedFor(t, "import lodash from 'lodash'\nreturn []", "uses import or export")
	refusedFor(t, "export const answer = 42", "uses import or export")
	refusedFor(t, "const module = await import('lodash')\nreturn []", "uses import or export")
}

func TestRequireOfAModuleNotShippedIsRefused(t *testing.T) {
	refusedFor(t, "const fs = require('fs')\nreturn []", `requires the module "fs"`)
	refusedFor(t, "const transcript = require('youtube-transcript')\nreturn []", `requires the module "youtube-transcript"`)
	analysis := accepted(t, "const crypto = require('node:crypto')\nconst util = require('node:util')\nconst _ = require('lodash')\nconst { DateTime } = require('luxon')\nreturn []")
	if strings.Join(analysis.Requires, ",") != "crypto,lodash,luxon,util" {
		t.Fatalf("analysis = %#v, want the four shipped modules", analysis)
	}
	if !accepted(t, "const name = 'lodash'\nconst module = require(name)\nreturn []").DynamicRequire {
		t.Fatal("a require() of a variable was not reported as dynamic")
	}
}

// Credentials are never reachable from a Code node, as in n8n. A class or a
// function has its own `this`, so only the code's own `this` counts; an
// arrow function shares it.
func TestCredentialsAreRefusedOnlyOnTheCodesOwnThis(t *testing.T) {
	refusedFor(t, "const key = await this.getCredentials('api')\nreturn []", "calls this.getCredentials")
	refusedFor(t, "const get = () => this['getCredentials']\nreturn []", "calls this.getCredentials")
	accepted(t, "class Client { credentials() { return this.getCredentials } }\nreturn []")
}

// Three helpers run; any other the code names is refused before it runs, and
// one reached by a computed name is refused when it is reached.
func TestOnlyTheSupportedHelpersAreAccepted(t *testing.T) {
	accepted(t, strings.Join([]string{
		"const page = await this.helpers.httpRequest({ url: 'https://example.com' })",
		"const bytes = await this.helpers['getBinaryDataBuffer'](0, 'data')",
		"const file = await this.helpers.prepareBinaryData(bytes, 'a.txt')",
		"const helpers = this.helpers",
		"return [{ json: { page }, binary: { data: file } }]",
	}, "\n"))
	refusedFor(t, "const page = await this.helpers.request({ uri: 'https://example.com' })\nreturn []", "uses this.helpers.request")
	refusedFor(t, "const get = () => this.helpers['httpRequestWithAuthentication']\nreturn []", "uses this.helpers.httpRequestWithAuthentication")
	accepted(t, "function helper() { return this.helpers.request }\nreturn []")
}

func TestStaticDataIsAccepted(t *testing.T) {
	accepted(t, "const state = $getWorkflowStaticData('global')\nstate.count = (state.count || 0) + 1\nreturn []")
}

func TestLuxonIsNoticedWhereverTheCodeNamesIt(t *testing.T) {
	for _, source := range []string{
		"return [{ json: { at: DateTime.now().toISO() } }]",
		"return [{ json: { at: $now.toISO() } }]",
		"const { DateTime } = require('luxon')\nreturn [{ json: { at: DateTime.now().toISO() } }]",
	} {
		if !accepted(t, source).UsesLuxon {
			t.Errorf("%q: UsesLuxon = false", source)
		}
	}
	if accepted(t, "return items").UsesLuxon {
		t.Error("a body that never names Luxon was marked as using it")
	}
}

// Positions are byte offsets. A body full of multi-byte characters must not
// look like it escapes its wrapper, and must still report its own lines.
func TestNonASCIICodeIsNotMistakenForAnEscape(t *testing.T) {
	source := "// Überprüfung für résumé 😀\nconst greeting = 'héllo wörld 😀'\nreturn [{ json: { greeting } }]"
	accepted(t, source)
	result := mustRun(t, newRunner(), jsTask(source))
	if result.Items[0].JSON["greeting"] != "héllo wörld 😀" {
		t.Fatalf("items = %#v", result.Items)
	}
	_, err := runAll(t, newRunner(), "// 😀😀😀\nconst x = 'é'\nnull.boom", nil)
	var script *jsrun.ScriptError
	if !errors.As(err, &script) || script.Line != 3 {
		t.Fatalf("error = %v, want it on line 3", err)
	}
}

func jsTask(source string) jsrun.Task { return jsrun.Task{Source: source} }

// goja's parser and compiler recurse on nesting, and a Go stack overflow cannot be recovered, so a body built to nest deeply
// would take the server down at save time. Some nesting is also quadratic to
// parse or compile. Such bodies are refused before goja does anything costly.
func TestOversizedOrDeeplyNestedCodeIsRefusedBeforeItCanHurtTheServer(t *testing.T) {
	// Without the parser's own bound these took 300 MB of stack. Past this one the
	// test process ends.
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	for name, check := range map[string]struct {
		source, subject string
	}{
		"too long":    {strings.Repeat("x = 1\n", jsrun.MaxSourceBytes/6+1), "is longer than 128 KiB"},
		"arrow chain": {"return " + strings.Repeat("a=>", 1001) + "1", "has more than 1000 arrow functions"},
		// Parentheses leave no trace in the tree, so only the parser sees them.
		"parentheses":    {"return " + strings.Repeat("(", 60000) + "1" + strings.Repeat(")", 60000), "nests more than 1000 levels deep"},
		"pattern":        {"let " + strings.Repeat("[", 60000) + "a" + strings.Repeat("]", 60000) + " = 1", "nests more than 1000 levels deep"},
		"sum":            {"return 1" + strings.Repeat("+a", 60000), "nests more than 1000 levels deep"},
		"parameters":     {"return " + strings.Repeat("(a=", 40) + "1" + strings.Repeat(")=>1", 40), "has too many arrow functions in the parameters of others"},
		"sum, commented": {"return 1" + strings.Repeat("+a", 60000) + " <!-- a", "nests more than 1000 levels deep"},
		"array nesting":  {"return " + strings.Repeat("[", 5000) + strings.Repeat("]", 5000), "nests more than 1000 levels deep"},
		"block nesting":  {strings.Repeat("{", 20000) + strings.Repeat("}", 20000) + "\nreturn []", "nests more than 1000 levels deep"},
	} {
		start := time.Now()
		_, err := analyze(t, check.source)
		if !errors.Is(err, jsrun.ErrUnsupported) || !strings.Contains(err.Error(), check.subject) {
			t.Errorf("%s: Analyze() error = %v, want it refused because it %s", name, err, check.subject)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("%s: refusing took %v; it must happen before the costly work", name, elapsed)
		}
	}
}

// Brackets around an expression are no level of the tree, and a body may have more of
// them than that has levels.
func TestDeepCodeWithinTheBoundsRuns(t *testing.T) {
	for source, want := range map[string]string{
		"return [{json: {a: " + strings.Repeat("(", 1400) + "1" + strings.Repeat(")", 1400) + "}}]": `{"a":1}`,
		`return [{json: {a: '\u{10FFFF}'.codePointAt(0)}}]`:                                         `{"a":1114111}`,
	} {
		result, err := jsrun.NewRunner(jsrun.Options{}).Run(t.Context(), jsTask(source))
		if err != nil {
			t.Errorf("%.40s: %v", source, err)
			continue
		}
		if text, _ := json.Marshal(result.Items[0].JSON); string(text) != want {
			t.Errorf("%.40s: %s, want %s", source, text, want)
		}
	}
}

// A label that is there already is one mistake, however many statements around have it.
func TestReadingManyMistakesTakesLittleMemory(t *testing.T) {
	source := strings.Repeat("l:{", 700) + strings.Repeat("l:;", 20000) + strings.Repeat("}", 700)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := jsrun.Analyze(source, jsrun.ModeAllItems)
	runtime.ReadMemStats(&after)
	var syntax *jsrun.SyntaxError
	if !errors.As(err, &syntax) || syntax.Message != "Label 'l' already exists" || syntax.Line != 1 {
		t.Errorf("%v", err)
	}
	if took := (after.TotalAlloc - before.TotalAlloc) >> 20; took > 100 {
		t.Errorf("%d MB", took)
	}
}
