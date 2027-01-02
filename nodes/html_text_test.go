package nodes_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// What n8n's node gives for one element of each kind is in
// internal/interop/n8n/testdata/data_shaping_answers.json. These are the ways they
// stand beside and inside of each other.
func TestHTMLTextWithItsLayout(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ page, want string }{
		"spaces":                 {"<div>\n  <b>a</b>,\n <i>b</i>c </div>", "a, bc"},
		"a line break":           {"<p>a<br>b <br> c</p>", "a\nb\nc"},
		"blocks in blocks":       {"<section><div><p>a</p></div></section><div>b</div>", "a\n\nb"},
		"nothing in a block":     {"<p>a</p><p> </p><div></div><p>b</p>", "a\n\nb"},
		"a list in a list":       {"<p>x</p><ul><li>a<ul><li>b</li><li>c</li></ul></li><li>d</li></ul><p>y</p>", "x\n\n * a\n    * b\n    * c\n * d\n\ny"},
		"paragraphs in an entry": {"<ul><li><p>a</p><p>b</p></li></ul>", " * a\n   \n   b"},
		"numbers as wide":        {"<ol start=9><li>a</li><li>b<br>c</li></ol>", "  9. a\n 10. b\n     c"},
		"a number that is none":  {"<ol start=x><li>a</li></ol>", " 1. a"},
		"a heading with a link":  {`<h2>Éa <a href="https://x.id/a">b</a></h2>c`, "ÉA B [https://x.id/a]\n\nc"},
		"a link, then a comma":   {`<a href="mailto:a@x.id">mail</a>, or <a href="/b"><img src="c.png"></a>`, "mail [a@x.id], or [c.png] [/b]"},
		"a link without text":    {`a <a href="/b"></a> <a>c</a>`, "a /b c"},
		"a quote":                {"<blockquote>a<blockquote>b</blockquote></blockquote>c", "> a\n> \n> > b\n\nc"},
		"text as it was typed":   {"a<pre>\nif x {\n\ty  z\n}</pre>b", "a\n\nif x {\n\ty  z\n}\n\nb"},
		"code":                   {"a<script>x()</script><style>p{}</style><template>t</template><!-- c -->b", "ab"},
		"a long line":            {"<p>" + strings.Repeat("12345678 ", 9) + "x</p>", strings.TrimSpace(strings.Repeat("12345678 ", 8)) + " 12345678\nx"},
		"a long word":            {"a " + strings.Repeat("x", 90) + " b", "a\n" + strings.Repeat("x", 90) + "\nb"},
		"a long line in a list":  {"<ul><li>" + strings.Repeat("1234567 ", 10) + "</li></ul>", " * " + strings.TrimSpace(strings.Repeat("1234567 ", 9)) + "\n   1234567"},
		"no text":                {"<p></p>", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			item, _ := json.Marshal([]any{map[string]any{"data": "<body>" + test.page + "</body>"}})
			want, _ := json.Marshal([]any{map[string]any{"k": test.want}})
			runShapeCases(t, nodes.HTMLNodeType, nodes.HTMLExecutorID, []string{string(item)}, map[string]shapeCase{
				"text": {`{"operation":"extractHtmlContent","textAs":"layout","extractionValues":{"values":[{"key":"k","cssSelector":"body"}]}}`, string(want)},
			})
		})
	}
}

func TestHTMLReadsWithAndWithoutLayout(t *testing.T) {
	t.Parallel()
	page, _ := json.Marshal([]any{map[string]any{"data": `<body><p title="it's &quot;x&quot;">It's<br>a&nbsp;b</p><p>c</p><pre>` + "\n\n" + `x</pre><script>a<br/>'b'</script></body>`}})
	extract := func(selector, more, options string) string {
		return `{"operation":"extractHtmlContent"` + options + `,"extractionValues":{"values":[{"key":"k","cssSelector":"` + selector + `"` + more + `}]}}`
	}
	const layout, markup = `,"textAs":"layout"`, `,"returnValue":"html"`
	runShapeCases(t, nodes.HTMLNodeType, nodes.HTMLExecutorID, []string{string(page)}, map[string]shapeCase{
		"plain, the first match":   {extract("p", "", ""), `[{"k":"It'sa b"}]`},
		"as it always was":         {extract("p", "", `,"old":true`), `[{"k":"It'sa bc"}]`},
		"layout, the first match":  {extract("p", "", layout), `[{"k":"It's\na\u00a0b"}]`},
		"layout, every match":      {extract("p", `,"returnArray":true`, layout), `[{"k":["It's\na\u00a0b","c"]}]`},
		"layout, cleaned up":       {extract("p", "", layout+`,"options":{"cleanUpText":true}`), `[{"k":"It'sa b"}]`},
		"layout, no match":         {extract("h1", "", layout), `[{"k":""}]`},
		"plain, no value":          {extract("h1", `,"returnValue":"attribute","attribute":"id"`, ""), `[{"k":null}]`},
		"layout, no value":         {extract("h1", `,"returnValue":"attribute","attribute":"id"`, layout), `[{}]`},
		"markup, plain":            {extract("body", markup, `,"options":{"cleanUpText":false}`), `[{"k":"<p title=\"it&#39;s &#34;x&#34;\">It&#39;s<br>a\u00a0b</p><p>c</p><pre>\n\nx</pre><script>a<br/>'b'</script>"}]`},
		"markup, as browsers have": {extract("body", markup, layout), `[{"k":"<p title=\"it's &quot;x&quot;\">It's<br>a&nbsp;b</p><p>c</p><pre>\n\nx</pre><script>a<br/>'b'</script>"}]`},
		"an unknown way":           {extract("p", "", `,"textAs":"wide"`), `error:"wide" is not supported`},
	})
}

func extractOne(t *testing.T, page string) string {
	t.Helper()
	output, err := flowExecutor(t, nodes.HTMLExecutorID).Execute(context.Background(), flowNode(t, nodes.HTMLNodeType, map[string]any{
		"operation": "extractHtmlContent", "textAs": "layout",
		"extractionValues": map[string]any{"values": []any{map[string]any{"key": "k", "cssSelector": "body"}}},
	}), workflow.NodeInput{"main": {{JSON: map[string]any{"data": page}}}}, engine.Request{})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := output[0][0].JSON["k"].(string)
	return text
}

// A page somebody else made stays cheap, however deep its lists are.
func TestHTMLTextOfDeepListsIsNoLongerThanItHasToBe(t *testing.T) {
	t.Parallel()
	page := strings.Repeat("<ul><li>a b ", 200) + strings.Repeat("<blockquote>", 90) + strings.Repeat("word ", 20000)
	started := time.Now()
	output := extractOne(t, page)
	if length := utf8.RuneCountInString(output); length < 100000 || length > 1000000 || time.Since(started) > 5*time.Second {
		t.Errorf("the text has %d characters after %s, want about those of the page", length, time.Since(started))
	}
}
