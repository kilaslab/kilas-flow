package webhook

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	nethtml "golang.org/x/net/html"
)

// FormField is one field a hosted form declares.
//
// It is a plain struct rather than a decoded node parameter because the page
// renderer is the only reader: the node writes the declaration, the boundary
// renders it, and nothing in between needs a second interpretation of it.
//
// The JSON names exist because a waiting form's page is stored: a Form node or
// a form Wait renders its page when it runs and the suspension keeps it (see
// FormPage), so the page served later is the one the run resolved, with its
// expressions already evaluated against the items that reached the node.
type FormField struct {
	Label       string   `json:"label"`
	Kind        string   `json:"kind"`
	Required    bool     `json:"required,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
	// Multiple lets a dropdown take several choices, which is n8n's
	// multiselect: the submission then carries a list under the label.
	Multiple bool `json:"multiple,omitempty"`
	// Value is a hidden field's value, which n8n calls fieldValue: it reaches
	// the submission without the person seeing it. On a page a waiting run
	// serves it is also kept from being changed — the stored value replaces
	// whatever is posted (pinHiddenFields); a form trigger's own first page
	// reads it back from the post, as n8n's does.
	Value string `json:"value,omitempty"`
	// HTML is a Custom HTML field's content as the author wrote it. It is
	// never served as markup: see renderField.
	HTML string `json:"html,omitempty"`
	// Name is n8n's custom field name, set beside a label: the key a send
	// and wait's custom-form answer carries this field's value under (see
	// SendAndWaitFormData). The page itself still posts under the label, and
	// every other form keys its submission by the label alone.
	Name string `json:"name,omitempty"`
}

// renderedFormFieldKinds are the field kinds renderField draws as their own
// control. Any other kind would be drawn as a text box, which is not the
// field its author asked for.
var renderedFormFieldKinds = map[string]bool{
	"text": true, "email": true, "number": true, "date": true, "textarea": true, "dropdown": true, "file": true,
	formFieldPassword: true, formFieldHidden: true, formFieldHTML: true, formFieldCheckbox: true, formFieldRadio: true,
}

// FormFieldKindRendered reports whether the hosted form draws a field of this
// kind (n8n's fieldType) as its own control.
func FormFieldKindRendered(kind string) bool {
	return renderedFormFieldKinds[kind]
}

// UnrenderedFormFields names the fields whose kind this server's hosted form
// does not draw, each as "label (kind)". A page that must ask exactly what
// its author wrote refuses them rather than showing a text box in their
// place.
func UnrenderedFormFields(fields []FormField) []string {
	var unrendered []string
	for _, field := range fields {
		if !renderedFormFieldKinds[field.Kind] {
			unrendered = append(unrendered, fmt.Sprintf("%s (%s)", field.Label, field.Kind))
		}
	}
	return unrendered
}

// Form is the page a form trigger serves.
type Form struct {
	Title       string      `json:"title"`
	Description string      `json:"description,omitempty"`
	Fields      []FormField `json:"fields"`
	Attribution bool        `json:"attribution"`
	// ButtonLabel is the submit button's text; empty is "Submit".
	ButtonLabel string `json:"buttonLabel,omitempty"`
	// Action is where the page submits to. Empty posts to the page's own
	// address, which is what a form served at its own URL wants.
	Action string `json:"-"`
}

// Form field kinds beyond the ones a form trigger has always rendered, using
// n8n's own names so an imported field lands in the same control.
const (
	formFieldPassword = "password"
	formFieldHidden   = "hiddenField"
	formFieldHTML     = "html"
	formFieldCheckbox = "checkbox"
	formFieldRadio    = "radio"
)

// FormPage is one page of a hosted form that a waiting execution serves: the
// next page of a multi-page form, the form a Wait declares, or a form's ending.
//
// It is rendered by the node when the run reaches it and kept with the
// suspension, so the HTTP boundary needs neither the workflow document nor an
// expression engine to serve it, and a page whose title reads
// `{{ $json.name }}` shows the name the run had rather than the template.
type FormPage struct {
	// Form is the page to fill in. Ignored when Ending is set.
	Form Form `json:"form"`
	// Ending, when set, makes this the form's last screen: nothing to fill
	// in, shown once and then the run goes on.
	Ending *FormEnding `json:"ending,omitempty"`
	// SendAndWait, when set, makes this the page a sent message links to,
	// answered by its recipient (see send_and_wait.go). A free-text answer
	// is still Form; an approval is drawn from this alone.
	SendAndWait *SendAndWaitPage `json:"sendAndWait,omitempty"`
}

// Ending kinds, n8n's respondWith values for a Form node's ending page.
const (
	FormEndingText     = "text"
	FormEndingRedirect = "redirect"
	FormEndingShowText = "showText"
)

// FormEnding is what a form's ending page shows.
type FormEnding struct {
	// RespondWith is text (a title and a message), redirect (send the
	// browser elsewhere) or showText (one block of text).
	RespondWith string `json:"respondWith"`
	Title       string `json:"title,omitempty"`
	Message     string `json:"message,omitempty"`
	RedirectURL string `json:"redirectUrl,omitempty"`
	Text        string `json:"text,omitempty"`
	Attribution bool   `json:"attribution"`
}

// RedirectTarget is where an ending sends the browser, or empty when the
// configured address is not one a page may send a person to.
//
// Only an absolute http or https address is followed. The address is the
// author's, but a `javascript:` or `data:` URL in a Location header is the
// one shape that turns a redirect into script, and a relative one would
// resolve against this instance's own origin.
func (ending FormEnding) RedirectTarget() string {
	target := strings.TrimSpace(ending.RedirectURL)
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	return parsed.String()
}

// FormFromParameters reads the page a form trigger's node parameters describe.
//
// A binding carries the trigger node's own configuration, so the page is
// rendered from exactly what the author wrote — there is no second copy of the
// form definition to drift from it. The node validates the same reader's
// result, so a form that renders is a form that validates.
func FormFromParameters(parameters map[string]any) Form {
	form := Form{
		Title:       text(parameters["formTitle"]),
		Description: text(parameters["formDescription"]),
		ButtonLabel: text(parameters["buttonLabel"]),
		Attribution: true,
	}
	if attribution, ok := parameters["appendAttribution"].(bool); ok {
		form.Attribution = attribution
	}
	if strings.TrimSpace(form.Title) == "" {
		form.Title = "Form"
	}
	collection, _ := parameters["formFields"].(map[string]any)
	entries, _ := collection["values"].([]any)
	form.Fields = FormFieldsFromRows(entries)
	return form
}

// FormFieldsFromRows reads n8n's field rows: the `formFields.values` list a
// node stores, or the array a Form node defined "using JSON" resolves to.
// Rows without a label are dropped, because a control nobody can key a value
// under submits nothing anyone can read.
func FormFieldsFromRows(entries []any) []FormField {
	fields := make([]FormField, 0, len(entries))
	for index, entry := range entries {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		kind := text(row["fieldType"])
		// n8n names a hidden field by fieldName and a block of HTML by an
		// optional elementName rather than by a label, and a form defined
		// using JSON is written in n8n's shape, so both are read as the label.
		label := strings.TrimSpace(text(row["fieldLabel"]))
		name := ""
		if label != "" && kind != formFieldHTML {
			name = strings.TrimSpace(text(row["fieldName"]))
		}
		if label == "" {
			label = strings.TrimSpace(text(row["fieldName"]))
		}
		if label == "" {
			label = strings.TrimSpace(text(row["elementName"]))
		}
		if label == "" && kind == formFieldHTML {
			// A block of text submits nothing, so its name only has to be
			// unique on the page.
			label = fmt.Sprintf("html_%d", index+1)
		}
		if label == "" {
			continue
		}
		field := FormField{
			Label:       label,
			Kind:        kind,
			Placeholder: text(row["placeholder"]),
			Name:        name,
		}
		if field.Kind == "" {
			field.Kind = "text"
		}
		if required, ok := row["requiredField"].(bool); ok {
			field.Required = required
		}
		if multiple, ok := row["multiselect"].(bool); ok {
			field.Multiple = multiple
		}
		field.Value = fieldValueText(row["fieldValue"])
		field.HTML = text(row["html"])
		if field.Kind == formFieldHTML {
			// Content, not a control: there is nothing to require.
			field.Required = false
		}
		// A dropdown's choices arrive either as the node's own
		// `{values: [{option}]}` rows or as the list of strings an import
		// writes, and both are read: the importer reduces n8n's rows to
		// strings, and the node's control stores rows.
		options, _ := row["fieldOptions"].(map[string]any)
		optionRows, _ := options["values"].([]any)
		for _, optionRow := range optionRows {
			switch typed := optionRow.(type) {
			case string:
				if option := strings.TrimSpace(typed); option != "" {
					field.Options = append(field.Options, option)
				}
			case map[string]any:
				if option := strings.TrimSpace(text(typed["option"])); option != "" {
					field.Options = append(field.Options, option)
				}
			}
		}
		fields = append(fields, field)
	}
	return fields
}

func text(value any) string {
	typed, _ := value.(string)
	return typed
}

// fieldValueText reads a value that may be stored as text or as a number or a
// boolean, which is how a hidden field's value arrives from a JSON definition.
func fieldValueText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case float64, bool, int, int64:
		return fmt.Sprint(typed)
	default:
		return ""
	}
}

// RenderForm builds the hosted page.
//
// Everything that reaches the markup is escaped, including field labels, option
// values and the title: they come from a workflow document, which one tenant's
// editor writes and another tenant's browser reads, so an unescaped label is a
// stored cross-site scripting hole rather than a formatting bug.
//
// The page carries no JavaScript and posts to its own address with
// `enctype="multipart/form-data"`, so a file field works without any client
// script and the submission arrives at the same URL that rendered the page.
func RenderForm(form Form, action string) []byte {
	if strings.TrimSpace(action) == "" {
		action = ""
	}
	var builder strings.Builder
	builder.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	builder.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	builder.WriteString("<title>" + html.EscapeString(form.Title) + "</title>\n")
	builder.WriteString("<style>\n" + formStyles + "</style>\n</head>\n<body>\n<main>\n")
	builder.WriteString("<h1>" + html.EscapeString(form.Title) + "</h1>\n")
	if strings.TrimSpace(form.Description) != "" {
		builder.WriteString("<p class=\"description\">" + html.EscapeString(form.Description) + "</p>\n")
	}
	builder.WriteString("<form method=\"post\" enctype=\"multipart/form-data\" action=\"" + html.EscapeString(action) + "\">\n")
	for _, field := range form.Fields {
		builder.WriteString(renderField(field))
	}
	button := strings.TrimSpace(form.ButtonLabel)
	if button == "" {
		button = "Submit"
	}
	builder.WriteString("<button type=\"submit\">" + html.EscapeString(button) + "</button>\n</form>\n")
	if form.Attribution {
		builder.WriteString("<p class=\"attribution\">This form was created with KilasFlow.</p>\n")
	}
	builder.WriteString("</main>\n</body>\n</html>\n")
	return []byte(builder.String())
}

// RenderFormMessage builds the page a submission is answered with.
//
// A form is filled in by a person in a browser, so an immediate acknowledgement
// is a page and not a JSON body: n8n renders a thank-you page for the same
// reason, and a caller staring at `{"message":"Workflow was started"}` has no
// way to tell whether their submission was received.
func RenderFormMessage(title, message string, attribution bool) []byte {
	var builder strings.Builder
	builder.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	builder.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	builder.WriteString("<title>" + html.EscapeString(title) + "</title>\n")
	builder.WriteString("<style>\n" + formStyles + "</style>\n</head>\n<body>\n<main>\n")
	builder.WriteString("<h1>" + html.EscapeString(title) + "</h1>\n")
	if strings.TrimSpace(message) != "" {
		builder.WriteString("<p class=\"description\">" + html.EscapeString(message) + "</p>\n")
	}
	if attribution {
		builder.WriteString("<p class=\"attribution\">This form was created with KilasFlow.</p>\n")
	}
	builder.WriteString("</main>\n</body>\n</html>\n")
	return []byte(builder.String())
}

// RenderFormEnding builds a form's last screen. A redirect ending is answered
// with a Location header by the caller instead; one whose address is not
// followable (see RedirectTarget) falls back to this page, so the person
// still learns that their answers arrived.
func RenderFormEnding(ending FormEnding) []byte {
	switch ending.RespondWith {
	case FormEndingShowText:
		title := strings.TrimSpace(ending.Title)
		if title == "" {
			title = "Form submitted"
		}
		return RenderFormMessage(title, ending.Text, ending.Attribution)
	default:
		title := strings.TrimSpace(ending.Title)
		if title == "" {
			title = "Form submitted"
		}
		message := ending.Message
		if ending.RespondWith == FormEndingRedirect && strings.TrimSpace(message) == "" {
			message = "Your response has been recorded."
		}
		return RenderFormMessage(title, message, ending.Attribution)
	}
}

// RenderFormWorking builds the page shown while the run between two pages is
// still working: it reloads itself from the address it names, which the
// caller keeps scoped to the execution. A meta refresh rather than script,
// because the page policy allows no script at all.
func RenderFormWorking(refresh string) []byte {
	var builder strings.Builder
	builder.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	builder.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	builder.WriteString("<meta http-equiv=\"refresh\" content=\"2;url=" + html.EscapeString(refresh) + "\">\n")
	builder.WriteString("<title>One moment</title>\n")
	builder.WriteString("<style>\n" + formStyles + "</style>\n</head>\n<body>\n<main>\n")
	builder.WriteString("<h1>One moment</h1>\n<p class=\"description\">Your answers were received and the next step is being prepared. " +
		"This page reloads on its own.</p>\n")
	builder.WriteString("</main>\n</body>\n</html>\n")
	return []byte(builder.String())
}

// renderField writes one control, chosen by the field's own kind.
func renderField(field FormField) string {
	name := html.EscapeString(field.Label)
	required := ""
	if field.Required {
		required = " required"
	}
	placeholder := ""
	if strings.TrimSpace(field.Placeholder) != "" {
		placeholder = " placeholder=\"" + html.EscapeString(field.Placeholder) + "\""
	}
	label := "<label for=\"" + name + "\">" + name + "</label>\n"
	switch field.Kind {
	case formFieldHidden:
		return "<input type=\"hidden\" name=\"" + name + "\" value=\"" + html.EscapeString(field.Value) + "\">\n"
	case formFieldHTML:
		// n8n's Custom HTML field puts the author's markup into the page. Here
		// it is shown as its text alone: these pages are served on the
		// instance's own origin, written by one tenant and read by anyone, and
		// the page policy allows no script — so markup is the one thing a
		// field may not carry. The text survives, which is what most such
		// fields are for (an intro, a terms paragraph).
		content := htmlText(field.HTML)
		if strings.TrimSpace(content) == "" {
			return ""
		}
		return "<div class=\"field note\">" + html.EscapeString(content) + "</div>\n"
	case formFieldCheckbox, formFieldRadio:
		kind := "checkbox"
		if field.Kind == formFieldRadio {
			kind = "radio"
		}
		var group strings.Builder
		group.WriteString("<fieldset class=\"field\">\n<legend>" + name + "</legend>\n")
		for index, option := range field.Options {
			value := html.EscapeString(option)
			id := name + "-" + fmt.Sprint(index)
			// A radio group is required by marking any one of its inputs; a
			// checkbox group cannot say "at least one" in HTML, so the
			// boundary's own required check is what holds for it.
			attribute := ""
			if kind == "radio" && field.Required {
				attribute = " required"
			}
			group.WriteString("<label class=\"choice\"><input type=\"" + kind + "\" id=\"" + id + "\" name=\"" + name +
				"\" value=\"" + value + "\"" + attribute + "> " + value + "</label>\n")
		}
		group.WriteString("</fieldset>\n")
		return group.String()
	case formFieldPassword:
		return "<div class=\"field\">\n" + label + "<input type=\"password\" id=\"" + name + "\" name=\"" + name + "\"" + required + placeholder + ">\n</div>\n"
	case "textarea":
		return "<div class=\"field\">\n" + label + "<textarea id=\"" + name + "\" name=\"" + name + "\"" + required + placeholder + "></textarea>\n</div>\n"
	case "dropdown":
		var options strings.Builder
		multiple := ""
		if field.Multiple {
			multiple = " multiple"
		}
		options.WriteString("<div class=\"field\">\n" + label + "<select id=\"" + name + "\" name=\"" + name + "\"" + required + multiple + ">\n")
		if !field.Multiple {
			options.WriteString("<option value=\"\"></option>\n")
		}
		for _, option := range field.Options {
			options.WriteString("<option value=\"" + html.EscapeString(option) + "\">" + html.EscapeString(option) + "</option>\n")
		}
		options.WriteString("</select>\n</div>\n")
		return options.String()
	case "file":
		// A required file input cannot be satisfied by a browser that has no
		// file to attach, which is the author's intent when they mark it
		// required; the boundary refuses a submission that omits it.
		return "<div class=\"field\">\n" + label + "<input type=\"file\" id=\"" + name + "\" name=\"" + name + "\"" + required + ">\n</div>\n"
	default:
		kind := field.Kind
		switch kind {
		case "email", "number", "date", "text":
		default:
			kind = "text"
		}
		return "<div class=\"field\">\n" + label + "<input type=\"" + kind + "\" id=\"" + name + "\" name=\"" + name + "\"" + required + placeholder + ">\n</div>\n"
	}
}

// htmlText is the text a fragment of markup shows, with its tags removed and
// the contents of script and style elements dropped. A fragment that does not
// parse yields what was read before the error, never the raw markup.
func htmlText(fragment string) string {
	tokenizer := nethtml.NewTokenizer(strings.NewReader(fragment))
	var builder strings.Builder
	skipping := 0
	for {
		switch tokenizer.Next() {
		case nethtml.ErrorToken:
			return strings.Join(strings.Fields(builder.String()), " ")
		case nethtml.StartTagToken:
			name, _ := tokenizer.TagName()
			switch string(name) {
			case "script", "style":
				skipping++
			case "br", "p", "div", "li", "h1", "h2", "h3", "h4", "h5", "h6":
				builder.WriteString(" ")
			}
		case nethtml.EndTagToken:
			name, _ := tokenizer.TagName()
			if (string(name) == "script" || string(name) == "style") && skipping > 0 {
				skipping--
			}
			builder.WriteString(" ")
		case nethtml.TextToken:
			if skipping == 0 {
				builder.Write(tokenizer.Text())
			}
		}
	}
}

// SubmissionFields adds the two keys n8n's own form trigger puts beside the
// submitted values.
//
// `submittedAt` is stamped here rather than in a node, because the boundary is
// the only place that knows when the submission arrived; `formMode` says
// whether the submission came from a live endpoint, which is the same
// distinction n8n draws between its production and test modes.
func SubmissionFields(body any, at time.Time) map[string]any {
	fields := map[string]any{}
	if decoded, ok := body.(map[string]any); ok {
		for key, value := range decoded {
			fields[key] = value
		}
	} else if body != nil {
		fields["body"] = body
	}
	fields["submittedAt"] = at.UTC().Format(time.RFC3339)
	fields["formMode"] = ExecutionModeProduction
	return fields
}

// MissingRequiredFields reports the required fields a submission omitted.
//
// It is checked at the boundary so a browser that disabled its own validation
// cannot start a run with an empty required field — the workflow would then have
// to defend itself against a submission it never expected.
func MissingRequiredFields(form Form, body any) []string {
	fields, ok := body.(map[string]any)
	if !ok {
		fields = map[string]any{}
	}
	missing := make([]string, 0, 1)
	for _, field := range form.Fields {
		if !field.Required || field.Kind == formFieldHTML || field.Kind == formFieldHidden {
			continue
		}
		if value, present := fields[field.Label]; !present || blankSubmission(value) {
			missing = append(missing, field.Label)
		}
	}
	return missing
}

// blankSubmission reports whether a submitted value answers nothing: absent
// text, a JSON null (which fmt prints as "<nil>"), or a list — a checkbox
// group, a multi-select — whose every entry is blank.
func blankSubmission(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case []any:
		for _, entry := range typed {
			if !blankSubmission(entry) {
				return false
			}
		}
		return true
	default:
		return strings.TrimSpace(fmt.Sprint(typed)) == ""
	}
}

// formStyles is inline because the page has to work on a server that serves no
// other asset: a form trigger's route is the only URL it owns.
const formStyles = `:root { color-scheme: light dark; }
body { margin: 0; font-family: system-ui, -apple-system, "Segoe UI", sans-serif; background: #f6f7f9; color: #111827; }
main { max-width: 34rem; margin: 3rem auto; padding: 2rem; background: #ffffff; border-radius: 0.75rem; box-shadow: 0 1px 3px rgba(0,0,0,0.12); }
h1 { margin-top: 0; font-size: 1.5rem; }
.description { color: #4b5563; }
.field { margin-bottom: 1rem; display: flex; flex-direction: column; gap: 0.35rem; }
label { font-weight: 600; font-size: 0.9rem; }
input, textarea, select { padding: 0.55rem 0.65rem; border: 1px solid #d1d5db; border-radius: 0.5rem; font: inherit; }
textarea { min-height: 6rem; }
fieldset { border: 0; padding: 0; }
legend { font-weight: 600; font-size: 0.9rem; margin-bottom: 0.35rem; }
.choice { font-weight: 400; display: flex; gap: 0.5rem; align-items: center; }
.note { color: #4b5563; white-space: pre-line; }
button { margin-top: 0.5rem; padding: 0.6rem 1.1rem; border: 0; border-radius: 0.5rem; background: #7c3aed; color: #ffffff; font: inherit; cursor: pointer; }
.attribution { margin-top: 1.5rem; color: #6b7280; font-size: 0.8rem; }
@media (prefers-color-scheme: dark) {
  body { background: #0b1020; color: #e5e7eb; }
  main { background: #151a2d; box-shadow: none; }
  .description, .attribution { color: #9ca3af; }
  input, textarea, select { background: #0b1020; color: #e5e7eb; border-color: #374151; }
}`
