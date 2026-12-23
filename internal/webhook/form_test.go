package webhook_test

import (
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// formParameters is a form trigger's own configuration, as a workflow stores
// it: n8n's field names, which is what an import writes and what the node's own
// controls save.
func formParameters() map[string]any {
	return map[string]any{
		"path":              "signup",
		"formTitle":         "Join the list",
		"formDescription":   "Tell us who you are.",
		"appendAttribution": true,
		"formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": "Name", "fieldType": "text", "requiredField": true, "placeholder": "Ada"},
			map[string]any{"fieldLabel": "Email", "fieldType": "email"},
			map[string]any{"fieldLabel": "Plan", "fieldType": "dropdown", "fieldOptions": map[string]any{
				"values": []any{map[string]any{"option": "free"}, map[string]any{"option": "pro"}},
			}},
			map[string]any{"fieldLabel": "Notes", "fieldType": "textarea"},
			map[string]any{"fieldLabel": "Attachment", "fieldType": "file"},
			map[string]any{"fieldLabel": "", "fieldType": "text"},
		}},
	}
}

func TestFormFromParametersReadsTheDeclaration(t *testing.T) {
	t.Parallel()

	form := webhook.FormFromParameters(formParameters())
	if form.Title != "Join the list" || form.Description != "Tell us who you are." {
		t.Errorf("form = %#v, want the title and description", form)
	}
	if !form.Attribution {
		t.Error("attribution = false, want the configured footer")
	}
	labels := make([]string, 0, len(form.Fields))
	for _, field := range form.Fields {
		labels = append(labels, field.Label)
	}
	// The nameless row is dropped rather than rendered as a control nobody can
	// key a value under.
	if strings.Join(labels, ",") != "Name,Email,Plan,Notes,Attachment" {
		t.Fatalf("fields = %v, want the declared labels in order", labels)
	}
	if !form.Fields[0].Required || form.Fields[0].Placeholder != "Ada" {
		t.Errorf("first field = %#v, want required with its placeholder", form.Fields[0])
	}
	if len(form.Fields[2].Options) != 2 || form.Fields[2].Options[1] != "pro" {
		t.Errorf("dropdown options = %#v, want the declared options", form.Fields[2].Options)
	}
}

// Every value that reaches the page comes from a workflow document one tenant
// edits and another tenant's browser reads, so an unescaped label is a stored
// cross-site scripting hole.
func TestRenderedFormEscapesEverythingFromTheDocument(t *testing.T) {
	t.Parallel()

	form := webhook.Form{
		Title:       `"><script>alert(1)</script>`,
		Description: `<img src=x onerror=alert(2)>`,
		Fields: []webhook.FormField{{
			Label:       `x" onfocus="alert(3)`,
			Kind:        "dropdown",
			Placeholder: `"><script>alert(4)</script>`,
			Options:     []string{`<script>alert(5)</script>`},
		}},
	}
	page := string(webhook.RenderForm(form, ""))
	// The property is that no *tag or attribute delimiter* survives: a label
	// whose text happens to read `onerror=` is inert once its angle brackets and
	// quotes are entities, and asserting on the bare substring would fail on
	// correctly escaped markup.
	for _, injected := range []string{"<script>", "<img", `onfocus="alert`} {
		if strings.Contains(page, injected) {
			t.Errorf("rendered page contains %q as live markup:\n%s", injected, page)
		}
	}
	for _, escaped := range []string{"&lt;script&gt;", "&lt;img", "&#34;"} {
		if !strings.Contains(page, escaped) {
			t.Errorf("rendered page is missing the escaped form %q:\n%s", escaped, page)
		}
	}
}

// The page has to work with no client script and no second request: it posts to
// its own address, so a file field and an ordinary text field both arrive.
func TestRenderedFormCarriesEachFieldKindAndPostsToItself(t *testing.T) {
	t.Parallel()

	form := webhook.FormFromParameters(formParameters())
	page := string(webhook.RenderForm(form, "https://flows.example.test/webhook/abc"))

	if !strings.Contains(page, `method="post"`) || !strings.Contains(page, `enctype="multipart/form-data"`) {
		t.Error("the form does not post a multipart body to itself")
	}
	if !strings.Contains(page, `action="https://flows.example.test/webhook/abc"`) {
		t.Error("the form does not post to the address it was served from")
	}
	for _, expected := range []string{
		`type="text" id="Name" name="Name" required`,
		`type="email" id="Email" name="Email"`,
		`<select id="Plan" name="Plan"`,
		`<option value="pro">pro</option>`,
		`<textarea id="Notes" name="Notes"`,
		`type="file" id="Attachment" name="Attachment"`,
		`placeholder="Ada"`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("rendered page is missing %q:\n%s", expected, page)
		}
	}
}

// A browser that disabled its own validation must not start a run with an empty
// required field: the workflow would then have to defend itself against a
// submission it never expected.
func TestMissingRequiredFieldsRefusesAnIncompleteSubmission(t *testing.T) {
	t.Parallel()

	form := webhook.FormFromParameters(formParameters())
	missing := webhook.MissingRequiredFields(form, map[string]any{"Email": "ada@example.test"})
	if len(missing) != 1 || missing[0] != "Name" {
		t.Fatalf("missing = %v, want the required field that was omitted", missing)
	}
	if missing := webhook.MissingRequiredFields(form, map[string]any{"Name": "Ada"}); len(missing) != 0 {
		t.Errorf("missing = %v, want none", missing)
	}
	if missing := webhook.MissingRequiredFields(form, map[string]any{"Name": "   "}); len(missing) != 1 {
		t.Errorf("missing = %v, want a whitespace-only value treated as omitted", missing)
	}
	// A JSON body can name the field and still answer nothing: a null, or a
	// list (a checkbox group, a multi-select) of blank entries.
	for name, value := range map[string]any{"null": nil, "empty list": []any{}, "blank entries": []any{"", " "}} {
		if missing := webhook.MissingRequiredFields(form, map[string]any{"Name": value}); len(missing) != 1 {
			t.Errorf("%s: missing = %v, want the field treated as omitted", name, missing)
		}
	}
	if missing := webhook.MissingRequiredFields(form, map[string]any{"Name": []any{"", "Ada"}}); len(missing) != 0 {
		t.Errorf("missing = %v, want a list with one answer accepted", missing)
	}
	// A submission that is not an object at all cannot satisfy a required
	// field, and must not panic on the way to saying so.
	if missing := webhook.MissingRequiredFields(form, "not an object"); len(missing) != 1 {
		t.Errorf("missing = %v, want the required field reported", missing)
	}
}

// n8n's form item carries the submitted fields plus `submittedAt` and
// `formMode`, and an expression reading them is written against those names.
func TestSubmissionFieldsStampsTheTimeAndMode(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 9, 20, 10, 30, 0, 0, time.UTC)
	fields := webhook.SubmissionFields(map[string]any{"Name": "Ada", "Plan": "pro"}, at)

	if fields["Name"] != "Ada" || fields["Plan"] != "pro" {
		t.Errorf("fields = %#v, want the submitted values", fields)
	}
	if fields["submittedAt"] != "2026-09-20T10:30:00Z" {
		t.Errorf("submittedAt = %#v, want the RFC3339 stamp", fields["submittedAt"])
	}
	if fields["formMode"] != "production" {
		t.Errorf("formMode = %#v, want production", fields["formMode"])
	}
	// A body that is not an object cannot be spread, so it is carried rather
	// than dropped.
	raw := webhook.SubmissionFields("plain text", at)
	if raw["body"] != "plain text" {
		t.Errorf("body = %#v, want the unreadable body kept", raw["body"])
	}
}

// The field kinds a later page uses render as controls a browser submits with
// no script, and every value from the document is escaped. A block of custom
// HTML is shown as its text only: no tag, attribute or script content from it
// reaches the page.
func TestRenderedFormShowsTheFurtherFieldKindsSafely(t *testing.T) {
	t.Parallel()

	form := webhook.Form{
		Title: "Page", ButtonLabel: `Next "><b>`,
		Fields: webhook.FormFieldsFromRows([]any{
			map[string]any{"fieldType": "hiddenField", "fieldName": "Who", "fieldValue": `"><script>alert(1)</script>`},
			map[string]any{"fieldType": "html", "html": `<p onclick="x()">Read <a href="javascript:alert(2)">this</a></p><script>alert(3)</script><style>body{}</style>`},
			map[string]any{"fieldLabel": "Topics", "fieldType": "checkbox", "fieldOptions": map[string]any{"values": []any{"A", `B"><i>`}}},
			map[string]any{"fieldLabel": "Size", "fieldType": "radio", "requiredField": true, "fieldOptions": map[string]any{"values": []any{"S", "M"}}},
			map[string]any{"fieldLabel": "Many", "fieldType": "dropdown", "multiselect": true, "fieldOptions": map[string]any{"values": []any{"x", "y"}}},
			map[string]any{"fieldLabel": "Secret", "fieldType": "password"},
		}),
	}
	page := string(webhook.RenderForm(form, ""))
	for _, live := range []string{"<script", "<style>body", "<a ", "onclick", "javascript:", "<i>", "<b>"} {
		if strings.Contains(page, live) {
			t.Errorf("page carries %q as live markup:\n%s", live, page)
		}
	}
	for _, expected := range []string{
		`<input type="hidden" name="Who" value="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;">`,
		"Read this",
		`type="checkbox" id="Topics-0" name="Topics" value="A"`,
		`value="B&#34;&gt;&lt;i&gt;"`,
		`type="radio" id="Size-0" name="Size" value="S" required`,
		// Several choices are boxes to tick, posted under the same name.
		`type="checkbox" id="Many-1" name="Many" value="y"`,
		`type="password"`,
		`Next &#34;&gt;&lt;b&gt;</button>`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("page is missing %q:\n%s", expected, page)
		}
	}
	if strings.Contains(page, "alert(3)") {
		t.Errorf("the contents of a script element were shown as text:\n%s", page)
	}
	// Content is not a control: neither a block of text nor a hidden value is
	// something the person can be asked for.
	if missing := webhook.MissingRequiredFields(form, map[string]any{"Size": "S"}); len(missing) != 0 {
		t.Errorf("missing = %v, want nothing required beyond the radio group", missing)
	}
}

// An ending redirects only to an absolute http or https address. Anything
// else — a script URL, a relative path, a protocol-relative one — would let a
// value that reached the run choose what the browser does next.
func TestAFormEndingRedirectsOnlyToAnAbsoluteWebAddress(t *testing.T) {
	t.Parallel()

	for address, want := range map[string]string{
		"https://example.com/thanks?x=1": "https://example.com/thanks?x=1",
		" http://example.com ":           "http://example.com",
		"javascript:alert(1)":            "",
		"/webhook/elsewhere":             "",
		"//evil.example/":                "",
		"data:text/html,hi":              "",
		"https://":                       "",
		"":                               "",
	} {
		if got := (webhook.FormEnding{RespondWith: webhook.FormEndingRedirect, RedirectURL: address}).RedirectTarget(); got != want {
			t.Errorf("RedirectTarget(%q) = %q, want %q", address, got, want)
		}
	}
	page := string(webhook.RenderFormEnding(webhook.FormEnding{RespondWith: webhook.FormEndingShowText, Text: "<b>done</b>"}))
	if strings.Contains(page, "<b>") || !strings.Contains(page, "&lt;b&gt;done") {
		t.Errorf("show-text ending is not escaped:\n%s", page)
	}
}
