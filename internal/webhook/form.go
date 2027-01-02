package webhook

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	nethtml "golang.org/x/net/html"

	"github.com/kilaslab/kilas-flow/internal/expression"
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
	// multiselect, and an upload field several files, its multipleFiles: the
	// submission then carries a list under the label.
	Multiple bool `json:"multiple,omitempty"`
	// Accept is the types of file an upload field asks for, as a browser reads
	// them: ".pdf, image/*". The browser offers those first, and nothing makes
	// sure of it.
	Accept string `json:"accept,omitempty"`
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
	"text": true, "email": true, "number": true, "date": true, "textarea": true, "dropdown": true, "file": true, formFieldUpload: true,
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
	// Typed has an answer read by its field's kind (see TypedAnswers) rather
	// than as the text or list that was posted.
	Typed bool `json:"typed,omitempty"`
	// ButtonLabel is the submit button's text; empty is "Submit".
	ButtonLabel string `json:"buttonLabel,omitempty"`
	// Action is where the page submits to. Empty posts to the page's own
	// address, which is what a form served at its own URL wants.
	Action string `json:"-"`
	// SendKey is this copy of the page's own one-time value, posted back with
	// the answers so that sending them twice starts one run (see
	// form_repeat.go). Empty renders none.
	SendKey string `json:"-"`
	// FileLimit is the largest file the server takes, in bytes, which the page
	// says beside an upload field. Zero says nothing.
	FileLimit int64 `json:"-"`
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
	form.Typed, _ = parameters["typedAnswers"].(bool)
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
		if field.Kind == formFieldUpload {
			field.Multiple, _ = row["multipleFiles"].(bool)
			field.Accept = strings.TrimSpace(text(row["acceptFileTypes"]))
		}
		field.Value = text(row["fieldValue"])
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
			case map[string]any:
				if option := strings.TrimSpace(text(typed["option"])); option != "" {
					field.Options = append(field.Options, option)
				}
			default:
				if option := strings.TrimSpace(text(optionRow)); option != "" {
					field.Options = append(field.Options, option)
				}
			}
		}
		fields = append(fields, field)
	}
	return fields
}

// text is a setting of a page as it is shown. An expression gives a number, a switch or a
// date as what it is, and so does a form defined using JSON.
func text(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		// Not the shortest form, which is 6.28e+12 for a phone number.
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool, int, int64, json.Number:
		return fmt.Sprint(typed)
	}
	if at, isDate := expression.DateOf(value); isDate {
		return expression.DateText(at)
	}
	return ""
}

// RenderForm builds the hosted page.
//
// Everything that reaches the markup is escaped, including field labels, option
// values and the title: they come from a workflow document, which one tenant's
// editor writes and another tenant's browser reads, so an unescaped label is a
// stored cross-site scripting hole rather than a formatting bug.
//
// The page posts to its own address with `enctype="multipart/form-data"`, so a
// file field works without any client script and the submission arrives at the
// same URL that rendered the page.
func RenderForm(form Form, action string) []byte {
	return renderForm(pageEnglish, form, action, nil, nil)
}

// renderForm builds the page in a language. submitted and missing are set when
// a submission left required fields out: the page then comes back with the
// answers it was sent and the fields to look at marked, so nobody has to fill
// a form in twice.
func renderForm(language string, form Form, action string, submitted map[string]any, missing []string) []byte {
	var builder strings.Builder
	// The tab's title is the first thing a screen reader says of a page, and
	// the only thing about this one that can say at once that it is the form
	// again: the page's sandbox lets no field take the focus by itself.
	tab := form.Title
	if len(missing) > 0 {
		tab = pageWord(language, "Please check") + ": " + form.Title
	}
	openPageAs(&builder, language, tab, form.Title, "")
	if strings.TrimSpace(form.Description) != "" {
		builder.WriteString("<p class=\"description\">" + html.EscapeString(form.Description) + "</p>\n")
	}
	if len(missing) > 0 {
		// Each name leads to its field: a long form is not searched for them.
		links := make([]string, 0, len(missing))
		for index, field := range form.Fields {
			if slices.Contains(missing, field.Label) {
				links = append(links, "<a href=\"#field-"+strconv.Itoa(index)+"\">"+html.EscapeString(field.Label)+"</a>")
			}
		}
		builder.WriteString("<p class=\"problems\" role=\"alert\">" +
			html.EscapeString(pageWord(language, "Nothing has been sent yet. Please check:")) + " " + strings.Join(links, ", ") + ".</p>\n")
	}
	builder.WriteString("<form method=\"post\" enctype=\"multipart/form-data\" action=\"" + html.EscapeString(strings.TrimSpace(action)) + "\">\n")
	if form.SendKey != "" {
		// autocomplete off: Firefox otherwise puts an earlier copy's value
		// back into a page it reloads.
		builder.WriteString("<input type=\"hidden\" name=\"" + formSendKeyField + "\" value=\"" + html.EscapeString(form.SendKey) + "\" autocomplete=\"off\">\n")
	}
	builder.WriteString("<div class=\"fields\">\n")
	for index, field := range form.Fields {
		state := fieldState{language: language, index: index, value: submitted[field.Label], fileLimit: form.FileLimit}
		if slices.Contains(missing, field.Label) {
			state.problem = missingFieldProblem(field)
		}
		builder.WriteString(renderField(field, state))
	}
	button := strings.TrimSpace(form.ButtonLabel)
	if button == "" {
		button = "Submit"
	}
	builder.WriteString("</div>\n" + sendButton(language, button) + "\n</form>\n")
	line := ""
	if form.Attribution {
		line = pageWord(language, "This form was created with KilasFlow.")
	}
	closePage(&builder, line)
	return []byte(builder.String())
}

// sendButton is a form's submit button, which says that it is sending once
// it was pressed and the browser waits for the answer. The page runs no
// script, so the stylesheet decides (see .send): the button was clicked and
// nothing on the page is left to fill in, which is when a browser sends. The
// second word is hidden from a screen reader, which would read both.
//
// tabindex: Safari gives a clicked button no focus without one.
func sendButton(language, label string) string {
	return "<button type=\"submit\" class=\"send\" tabindex=\"0\"><span>" + html.EscapeString(pageWord(language, label)) +
		"</span><span aria-hidden=\"true\">" + html.EscapeString(pageWord(language, "Sending…")) + "</span></button>"
}

// RenderFormMessage builds the page a submission is answered with.
//
// A form is filled in by a person in a browser, so an immediate acknowledgement
// is a page and not a JSON body: n8n renders a thank-you page for the same
// reason, and a caller staring at `{"message":"Workflow was started"}` has no
// way to tell whether their submission was received.
func RenderFormMessage(title, message string, attribution bool) []byte {
	return renderMessage(pageEnglish, title, message, attribution)
}

// RenderFormEnding builds a form's last screen. A redirect ending is answered
// with a Location header by the caller instead; one whose address is not
// followable (see RedirectTarget) falls back to this page, so the person
// still learns that their answers arrived.
func RenderFormEnding(ending FormEnding) []byte {
	return renderFormEnding(pageEnglish, ending)
}

func renderFormEnding(language string, ending FormEnding) []byte {
	title := strings.TrimSpace(ending.Title)
	if title == "" {
		title = "Form submitted"
	}
	message := ending.Message
	switch {
	case ending.RespondWith == FormEndingShowText:
		message = ending.Text
	case ending.RespondWith == FormEndingRedirect && strings.TrimSpace(message) == "":
		message = "Your response has been recorded."
	}
	return renderMessage(language, title, message, ending.Attribution)
}

// renderFormWorking builds the page shown while the run between two pages is
// still working or pausing. The caller has the browser ask again at address by
// itself (see answerStep); the link is for one that is set not to.
func renderFormWorking(language, address string) []byte {
	var builder strings.Builder
	openPage(&builder, language, pageWord(language, "One moment"), "")
	builder.WriteString("<p class=\"description\" role=\"status\">" + html.EscapeString(pageWord(language,
		"Your answers were received and the next step is being prepared. This page continues by itself.")) + "</p>\n")
	builder.WriteString("<div class=\"working\" aria-hidden=\"true\"></div>\n")
	builder.WriteString("<p class=\"again\"><a href=\"" + html.EscapeString(address) + "\">" + html.EscapeString(pageWord(language, "Check now")) + "</a></p>\n")
	closePage(&builder, "")
	return []byte(builder.String())
}

// fieldState is what a page being shown again knows about one field.
type fieldState struct {
	language string
	index    int
	// value is what was submitted for the field: text, or a list.
	value     any
	problem   string
	fileLimit int64
}

// has reports whether option is among the submitted choices.
func (state fieldState) has(option string) bool {
	if state.value == nil {
		return false
	}
	for _, entry := range asList(state.value) {
		if text(entry) == option {
			return true
		}
	}
	return false
}

func missingFieldProblem(field FormField) string {
	switch {
	case field.Kind == formFieldCheckbox || (field.Kind == "dropdown" && field.Multiple):
		return "Choose at least one."
	case field.Kind == formFieldRadio || field.Kind == "dropdown":
		return "Choose one."
	case field.Kind == "file" || field.Kind == formFieldUpload:
		return "Choose a file."
	default:
		return "Fill in this field."
	}
}

// renderField writes one control, chosen by the field's own kind.
func renderField(field FormField, state fieldState) string {
	name := html.EscapeString(field.Label)
	word := func(english string) string { return html.EscapeString(pageWord(state.language, english)) }
	problemID := "problem-" + strconv.Itoa(state.index)
	attributes := ""
	if field.Required {
		attributes += " required"
	}
	if strings.TrimSpace(field.Placeholder) != "" {
		attributes += " placeholder=\"" + html.EscapeString(field.Placeholder) + "\""
	}
	if state.problem != "" {
		attributes += " aria-invalid=\"true\" aria-describedby=\"" + problemID + "\""
	}
	mark := ""
	if field.Required {
		// The control itself says "required" to a screen reader.
		mark = " <span class=\"mark\" aria-hidden=\"true\">*</span>"
	}
	problem := ""
	if state.problem != "" {
		problem = "<p class=\"problem\" id=\"" + problemID + "\">" + word(state.problem) + "</p>\n"
	} else if (field.Kind == "file" || field.Kind == formFieldUpload) && !blankSubmission(state.value) {
		// A browser never lets a page fill a file box in, so the choice made
		// before is gone and the person has to know.
		again := "Choose the file again."
		if field.Multiple {
			again = "Choose the files again."
		}
		problem = "<p class=\"note\">" + word(again) + "</p>\n"
	}
	wrap := func(control string) string {
		return "<div class=\"field\" id=\"field-" + strconv.Itoa(state.index) + "\">\n<label for=\"" + name + "\">" + name + mark + "</label>\n" + control + "\n" + problem + "</div>\n"
	}
	identity := " id=\"" + name + "\" name=\"" + name + "\""
	value := html.EscapeString(text(state.value))
	switch field.Kind {
	case formFieldHidden:
		return "<input type=\"hidden\" name=\"" + name + "\" value=\"" + html.EscapeString(field.Value) + "\">\n"
	case formFieldHTML:
		// n8n's Custom HTML field puts the author's markup into the page. Here
		// it is shown as its text alone: these pages are served on the
		// instance's own origin, written by one tenant and read by anyone, and
		// the page policy allows no script — so markup is the one
		// thing a field may not carry. The text survives, which is what most
		// such fields are for (an intro, a terms paragraph).
		content := htmlText(field.HTML)
		if strings.TrimSpace(content) == "" {
			return ""
		}
		return "<div class=\"field note\">" + html.EscapeString(content) + "</div>\n"
	case formFieldCheckbox, formFieldRadio:
		return renderChoices(field, state, field.Kind, mark, problem)
	case formFieldPassword:
		return wrap("<input type=\"password\"" + identity + attributes + ">")
	case "textarea":
		return wrap("<textarea" + identity + attributes + ">" + value + "</textarea>")
	case "dropdown":
		if field.Multiple {
			// A list box takes several choices only with a key held down,
			// which few people know and a phone does not have. Boxes to tick
			// post the same values under the same name.
			return renderChoices(field, state, formFieldCheckbox, mark, problem)
		}
		var options strings.Builder
		options.WriteString("<select" + identity + attributes + ">\n<option value=\"\">" + word("Choose…") + "</option>\n")
		for _, option := range field.Options {
			selected := ""
			if state.has(option) {
				selected = " selected"
			}
			options.WriteString("<option value=\"" + html.EscapeString(option) + "\"" + selected + ">" + html.EscapeString(option) + "</option>\n")
		}
		return wrap(options.String() + "</select>")
	case "file":
		// A required file input cannot be satisfied by a browser that has no
		// file to attach, which is the author's intent when they mark it
		// required; the boundary refuses a submission that omits it.
		return wrap("<input type=\"file\"" + identity + attributes + ">")
	case formFieldUpload:
		if field.Multiple {
			attributes += " multiple"
		}
		if field.Accept != "" {
			attributes += " accept=\"" + html.EscapeString(field.Accept) + "\""
		}
		limit := ""
		if state.fileLimit > 0 {
			most := "Up to %s."
			if field.Multiple {
				most = "Up to %s for each file."
			}
			limit = "\n<p class=\"note\">" + html.EscapeString(fmt.Sprintf(pageWord(state.language, most), sizeText(state.fileLimit))) + "</p>"
		}
		return wrap("<input type=\"file\"" + identity + attributes + ">" + limit)
	default:
		kind := field.Kind
		switch kind {
		case "email":
			// Lets a browser fill in the visitor's own address.
			attributes += " autocomplete=\"email\""
		case "date":
		case "number":
			// Without a step a browser takes whole numbers only.
			attributes += " step=\"any\""
		default:
			kind = "text"
		}
		if state.value != nil {
			attributes += " value=\"" + value + "\""
		}
		return wrap("<input type=\"" + kind + "\"" + identity + attributes + ">")
	}
}

// renderChoices writes a group of boxes to tick or one of several to pick.
//
// A radio group is required by marking any one of its inputs; a checkbox group
// cannot say "at least one" in HTML, so the boundary's own required check is
// what holds for it, and the page comes back with the group marked.
func renderChoices(field FormField, state fieldState, kind, mark, problem string) string {
	name := html.EscapeString(field.Label)
	attribute := ""
	if kind == formFieldRadio && field.Required {
		attribute = " required"
	}
	var group strings.Builder
	group.WriteString("<fieldset class=\"field\" id=\"field-" + strconv.Itoa(state.index) + "\"")
	if state.problem != "" {
		group.WriteString(" aria-describedby=\"problem-" + strconv.Itoa(state.index) + "\"")
	}
	required := ""
	if kind == formFieldCheckbox && field.Required {
		// No attribute says it for a group of boxes, and the star is hidden
		// from a screen reader, so words do.
		required = "<span class=\"unseen\"> (" + html.EscapeString(pageWord(state.language, "required")) + ")</span>"
	}
	group.WriteString(">\n<legend>" + name + mark + required + "</legend>\n<div class=\"choices\">\n")
	for index, option := range field.Options {
		value := html.EscapeString(option)
		extra := attribute
		if state.has(option) {
			extra += " checked"
		}
		group.WriteString("<label class=\"choice\"><input type=\"" + kind + "\" id=\"" + name + "-" + strconv.Itoa(index) + "\" name=\"" + name +
			"\" value=\"" + value + "\"" + extra + "> <span>" + value + "</span></label>\n")
	}
	group.WriteString("</div>\n" + problem)
	group.WriteString("</fieldset>\n")
	return group.String()
}

// htmlText is the text a fragment of markup shows, with its tags removed, the
// contents of script and style elements dropped and each block on a line of its
// own. A fragment that does not parse yields what was read before the error,
// never the raw markup.
func htmlText(fragment string) string {
	tokenizer := nethtml.NewTokenizer(strings.NewReader(fragment))
	var builder strings.Builder
	skipping := 0
	for {
		token := tokenizer.Next()
		switch token {
		case nethtml.ErrorToken:
			lines := make([]string, 0, 4)
			for _, line := range strings.Split(builder.String(), "\x00") {
				if line = strings.Join(strings.Fields(line), " "); line != "" {
					lines = append(lines, line)
				}
			}
			return strings.Join(lines, "\n")
		case nethtml.StartTagToken, nethtml.EndTagToken, nethtml.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			switch string(name) {
			case "script", "style":
				if token == nethtml.StartTagToken {
					skipping++
				} else if skipping > 0 {
					skipping--
				}
			case "td", "th":
				builder.WriteString(" ")
			case "br", "p", "div", "li", "ul", "ol", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "section", "blockquote", "hr":
				builder.WriteString("\x00")
			}
		case nethtml.TextToken:
			if skipping == 0 {
				builder.WriteString(strings.ReplaceAll(string(tokenizer.Text()), "\x00", ""))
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

// TypedAnswers reads a submission's answers by the kinds of the form's fields
// where the form asks for it, as n8n reads them: a number box gives a number,
// checkboxes and a multiple-choice dropdown a list with one choice as well as
// with three, and a field left empty null. A form that does not ask for it
// gives what was posted, which workflows built on it read.
func TypedAnswers(form Form, fields map[string]any) {
	if !form.Typed {
		return
	}
	for _, field := range form.Fields {
		if field.Kind != formFieldHTML && field.Kind != formFieldUpload {
			fields[field.Label] = typedAnswer(field, fields[field.Label])
		}
	}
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
