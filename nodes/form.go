package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Form node: the pages a hosted form shows after its trigger's own.
const (
	FormNodeType   = "kilasflow.form"
	FormExecutorID = "core.form"
)

// Form node operations, n8n's own values: "Next Form Page" and "Form Ending".
const (
	formOperationPage       = "page"
	formOperationCompletion = "completion"
)

// How a Form page's fields are defined, n8n's defineForm values.
const (
	formDefineFields = "fields"
	formDefineJSON   = "json"
)

// Further field kinds, n8n's names; the trigger's own seven are in webhook.go.
const (
	FormFieldPassword = "password"
	FormFieldHidden   = "hiddenField"
	FormFieldHTML     = "html"
	FormFieldCheckbox = "checkbox"
	FormFieldRadio    = "radio"
)

// formEndingHold bounds how long a form's ending waits to be shown.
//
// The person who submitted the last page is sent to the ending the moment the
// run reaches it, so the hold matters only when nobody is there — a browser
// closed mid-form, or a run nobody started from a form. The ending is then a
// timer: when the hold passes the run goes on exactly as if the page had been
// shown, instead of failing as an unanswered wait would.
const formEndingHold = 5 * time.Minute

// formFieldsProperty is the field list every hosted form declares — the
// trigger's first page, a Form node's later pages and a form Wait — in n8n's
// shape, so an imported field lands in the same control and one reader
// (webhook.FormFromParameters) serves all three.
func formFieldsProperty(visible []node.VisibilityCondition) node.PropertyDefinition {
	shownForKinds := func(kinds ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(kinds))
		for _, kind := range kinds {
			conditions = append(conditions, node.VisibilityCondition{Key: "fieldType", Equals: kind})
		}
		return conditions
	}
	return node.PropertyDefinition{
		Key: "formFields", Label: "Form fields", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add field"},
		Description: "One row per field. Each field's label is the key the submitted value arrives under.",
		VisibleWhen: visible,
		Groups: []node.PropertyGroup{{
			Key: "values", Label: "Field",
			Fields: []node.PropertyDefinition{
				{
					Key: "fieldLabel", Label: "Label", Kind: node.PropertyString, Required: true,
					Description: "Also the key this field's value arrives under.",
				},
				{
					Key: "fieldType", Label: "Field type", Kind: node.PropertyOptions, Default: FormFieldText,
					Options: []node.PropertyOption{
						{Label: "Text", Value: FormFieldText},
						{Label: "Email", Value: FormFieldEmail},
						{Label: "Number", Value: FormFieldNumber},
						{Label: "Date", Value: FormFieldDate},
						{Label: "Dropdown", Value: FormFieldDropdown},
						{Label: "Checkboxes", Value: FormFieldCheckbox},
						{Label: "Radio buttons", Value: FormFieldRadio},
						{Label: "Textarea", Value: FormFieldTextarea},
						{Label: "Password", Value: FormFieldPassword},
						{Label: "File", Value: FormFieldUpload},
						{Label: "File as base64 text", Value: FormFieldFile},
						{Label: "Hidden field", Value: FormFieldHidden},
						{Label: "Custom HTML (shown as text)", Value: FormFieldHTML},
					},
				},
				{
					Key: "requiredField", Label: "Required field", Kind: node.PropertyBoolean, Default: false,
				},
				{
					Key: "placeholder", Label: "Placeholder", Kind: node.PropertyString,
				},
				{
					Key: "fieldOptions", Label: "Options", Kind: node.PropertyFixedCollection,
					TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add option"},
					VisibleWhen: shownForKinds(FormFieldDropdown, FormFieldCheckbox, FormFieldRadio),
					Groups: []node.PropertyGroup{{
						Key: "values", Label: "Option",
						Fields: []node.PropertyDefinition{
							{Key: "option", Label: "Option", Kind: node.PropertyString, Required: true},
						},
					}},
				},
				{
					Key: "multiselect", Label: "Multiple choice", Kind: node.PropertyBoolean, Default: false,
					Description: "Let the person pick several options; the value then arrives as a list.",
					VisibleWhen: shownForKinds(FormFieldDropdown),
				},
				{
					Key: "multipleFiles", Label: "Several files", Kind: node.PropertyBoolean, Default: false,
					Description: "Let the person choose more than one file. The field is then a list, also of one file.",
					VisibleWhen: shownForKinds(FormFieldUpload),
				},
				{
					Key: "acceptFileTypes", Label: "Accepted file types", Kind: node.PropertyString,
					Description: "What the browser offers to choose from: endings or media types with commas between them, such as .pdf, image/*. " +
						"It is a help and no check, so test the file's type in the workflow where it matters.",
					VisibleWhen: shownForKinds(FormFieldUpload),
				},
				{
					Key: "fieldValue", Label: "Field value", Kind: node.PropertyString,
					Description: "Submitted with the form without being shown. Supports expressions.",
					VisibleWhen: shownForKinds(FormFieldHidden),
				},
				{
					Key: "html", Label: "HTML", Kind: node.PropertyString,
					Description: "Shown on the page as its text only: tags are removed, and nothing here runs " +
						"or is styled. Hosted forms are served on this instance's own origin, so no " +
						"author markup reaches them.",
					TypeOptions: &node.TypeOptions{Rows: 4},
					VisibleWhen: shownForKinds(FormFieldHTML),
				},
			},
		}},
	}
}

// formNode is n8n's Form node: a further page of a form that began at a form
// trigger, or the form's ending.
//
// A page suspends the run, durably, with the page it rendered; the browser
// that submitted the page before it is sent to this one, and its submission
// resumes the run with the fields as this node's output. An ending is shown
// once and the run goes on with the items that reached it.
func formNode() node.Definition {
	shownFor := func(key string, values ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(values))
		for _, value := range values {
			conditions = append(conditions, node.VisibilityCondition{Key: key, Equals: value})
		}
		return conditions
	}
	return node.Definition{
		Type:        FormNodeType,
		Version:     workflow.V(1),
		DisplayName: "Form Page",
		Description: "Adds a further page, or the ending, to a form that starts at a Form trigger. " +
			"The run waits for the page to be submitted.",
		Category: "Flow",
		Group:    []node.NodeGroup{node.GroupTransform},
		// Its own glyph, a stack of tabbed pages, so a page never reads as a
		// second trigger on the canvas.
		Icon:      &node.NodeIcon{Light: "builtin:notebook-tabs"},
		IconColor: "#8b5cf6",
		Subtitle:  "{{ $parameter.operation }}",
		Inputs:    mainInput(),
		Outputs:   mainOutput(),
		FormPage:  true,
		Pauses:    true,
		// One page for the whole node, however many items reach it: a person
		// fills in a page once, and n8n's own node waits once.
		WholeBatch: true,
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Page type", Kind: node.PropertyOptions, Required: true, Default: formOperationPage,
				Options: []node.PropertyOption{
					{Label: "Next form page", Value: formOperationPage},
					{Label: "Form ending", Value: formOperationCompletion},
				},
				Description: "A page waits for the person to fill it in; the ending is the last screen they see.",
			},
			{
				Key: "defineForm", Label: "Define form", Kind: node.PropertyOptions, Default: formDefineFields,
				Options: []node.PropertyOption{
					{Label: "Using fields below", Value: formDefineFields},
					{Label: "Using JSON", Value: formDefineJSON},
				},
				VisibleWhen: shownFor("operation", formOperationPage),
			},
			{
				Key: "jsonOutput", Label: "Form fields (JSON)", Kind: node.PropertyJSON,
				Description: "An array of fields in the same shape as the rows below, such as " +
					"[{\"fieldLabel\": \"Name\", \"requiredField\": true}]. Supports expressions.",
				VisibleWhen: append(shownFor("operation", formOperationPage), shownFor("defineForm", formDefineJSON)...),
			},
			formFieldsProperty(append(shownFor("operation", formOperationPage), shownFor("defineForm", formDefineFields)...)),
			{
				Key: "respondWith", Label: "On form submission", Kind: node.PropertyOptions, Default: webhook.FormEndingText,
				Options: []node.PropertyOption{
					{Label: "Show completion screen", Value: webhook.FormEndingText},
					{Label: "Redirect to URL", Value: webhook.FormEndingRedirect},
					{Label: "Show text", Value: webhook.FormEndingShowText},
				},
				VisibleWhen: shownFor("operation", formOperationCompletion),
			},
			{
				Key: "redirectUrl", Label: "URL", Kind: node.PropertyString,
				Description: "Where the browser is sent. Only an absolute http or https address is followed.",
				VisibleWhen: append(shownFor("operation", formOperationCompletion), shownFor("respondWith", webhook.FormEndingRedirect)...),
			},
			{
				Key: "completionTitle", Label: "Completion title", Kind: node.PropertyString,
				VisibleWhen: append(shownFor("operation", formOperationCompletion), shownFor("respondWith", webhook.FormEndingText)...),
			},
			{
				Key: "completionMessage", Label: "Completion message", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 2},
				VisibleWhen: append(shownFor("operation", formOperationCompletion), shownFor("respondWith", webhook.FormEndingText)...),
			},
			{
				Key: "responseText", Label: "Text", Kind: node.PropertyString,
				Description: "Shown as text: markup is not rendered.",
				TypeOptions: &node.TypeOptions{Rows: 2},
				VisibleWhen: append(shownFor("operation", formOperationCompletion), shownFor("respondWith", webhook.FormEndingShowText)...),
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "formTitle", Label: "Form title", Kind: node.PropertyString, Description: "The page's heading and its browser title."},
					{Key: "formDescription", Label: "Form description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2}, Description: "Shown under the title on a page."},
					{Key: "buttonLabel", Label: "Button label", Kind: node.PropertyString, Default: "Submit"},
					{Key: "appendAttribution", Label: "Append attribution", Kind: node.PropertyBoolean, Default: true},
					typedAnswersProperty(nil),
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     FormExecutorID,
		Validate:       validateFormNodeConfiguration,
	}
}

func validateFormNodeConfiguration(n workflow.Node) error {
	switch operation := textValue(n.Parameters["operation"], formOperationPage); operation {
	case formOperationPage:
		switch define := textValue(n.Parameters["defineForm"], formDefineFields); define {
		case formDefineFields:
			if len(webhook.FormFromParameters(n.Parameters).Fields) == 0 && !expression.IsExpression(n.Parameters["formFields"]) {
				return fmt.Errorf("a form page needs at least one field, or a submission carries nothing")
			}
		case formDefineJSON:
			raw := n.Parameters["jsonOutput"]
			if raw == nil {
				return fmt.Errorf("a form page defined using JSON needs its fields in jsonOutput")
			}
			if !expression.IsExpression(raw) {
				if _, err := formRowsFromJSON(raw); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("defineForm %q is not supported", define)
		}
	case formOperationCompletion:
		switch with := textValue(n.Parameters["respondWith"], webhook.FormEndingText); with {
		case webhook.FormEndingText, webhook.FormEndingShowText:
		case webhook.FormEndingRedirect:
			if n.Parameters["redirectUrl"] == nil || (!expression.IsExpression(n.Parameters["redirectUrl"]) &&
				webhook.FormEnding{RedirectURL: textParameter(n.Parameters, "redirectUrl")}.RedirectTarget() == "") {
				return fmt.Errorf("a form ending that redirects needs an absolute http or https URL")
			}
		case "returnBinary":
			return fmt.Errorf("a form ending that returns a file needs the response streamed from the binary " +
				"store, which this server does not do yet; show a completion screen with a link to the file instead")
		default:
			return fmt.Errorf("respondWith %q is not supported", with)
		}
	default:
		return fmt.Errorf("operation %q is not supported", operation)
	}
	return nil
}

// formRowsFromJSON reads a Form page's fields "defined using JSON": the
// array itself, or the text of one.
func formRowsFromJSON(value any) ([]any, error) {
	switch typed := value.(type) {
	case []any:
		return typed, nil
	case string:
		var rows []any
		if err := json.Unmarshal([]byte(strings.TrimSpace(typed)), &rows); err != nil {
			return nil, fmt.Errorf("the form's JSON fields must be an array of field objects: %w", err)
		}
		return rows, nil
	default:
		return nil, fmt.Errorf("the form's JSON fields must be an array of field objects")
	}
}

// executeForm suspends the run on the page this node renders.
//
// The page is resolved here, against the first item, and kept with the
// suspension: the HTTP boundary serves exactly what the run resolved and never
// evaluates an expression itself. The submission that resumes the run becomes
// this node's output, one item of the submitted fields, which is what n8n's
// Form page hands on.
func executeForm(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	first := workflow.Item{JSON: map[string]any{}}
	if len(items) > 0 {
		first = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(first, input, request, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	page, err := formPageFromParameters(parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		return nil, fmt.Errorf("node %q: encode the form page: %w", ir.Name, err)
	}
	if page.Ending != nil {
		return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(formEndingHold), Page: raw}
	}
	// No deadline of its own: the engine's wait lifetime bounds it, and an
	// unanswered page fails the run by name when it passes.
	return nil, &engine.SuspendError{Mode: engine.WaitModeForm, Page: raw}
}

// formPageFromParameters renders a Form node's resolved parameters as the
// page it serves.
func formPageFromParameters(parameters map[string]any) (webhook.FormPage, error) {
	options, _ := parameters["options"].(map[string]any)
	attribution := true
	if value, ok := options["appendAttribution"].(bool); ok {
		attribution = value
	}
	title := strings.TrimSpace(textValue(options["formTitle"], ""))
	if textValue(parameters["operation"], formOperationPage) == formOperationCompletion {
		ending := &webhook.FormEnding{
			RespondWith: textValue(parameters["respondWith"], webhook.FormEndingText),
			Title:       textValue(parameters["completionTitle"], ""),
			Message:     textValue(parameters["completionMessage"], ""),
			RedirectURL: textValue(parameters["redirectUrl"], ""),
			Text:        textValue(parameters["responseText"], ""),
			Attribution: attribution,
		}
		if ending.RespondWith == webhook.FormEndingShowText || strings.TrimSpace(ending.Title) == "" {
			// The page title option names the screen when the ending has no
			// title of its own, as it does on n8n's "show text" ending.
			ending.Title = title
		}
		if ending.RespondWith == webhook.FormEndingRedirect && ending.RedirectTarget() == "" {
			return webhook.FormPage{}, fmt.Errorf("the redirect URL %q is not an absolute http or https address", ending.RedirectURL)
		}
		return webhook.FormPage{Ending: ending}, nil
	}

	form := webhook.Form{
		Title:       title,
		Description: textValue(options["formDescription"], ""),
		ButtonLabel: textValue(options["buttonLabel"], ""),
		Attribution: attribution,
		Typed:       options["typedAnswers"] == true,
	}
	if form.Title == "" {
		form.Title = "Form"
	}
	if textValue(parameters["defineForm"], formDefineFields) == formDefineJSON {
		rows, err := formRowsFromJSON(parameters["jsonOutput"])
		if err != nil {
			return webhook.FormPage{}, err
		}
		form.Fields = webhook.FormFieldsFromRows(rows)
	} else {
		form.Fields = webhook.FormFromParameters(parameters).Fields
	}
	if len(form.Fields) == 0 {
		return webhook.FormPage{}, fmt.Errorf("the form page has no fields to show")
	}
	return webhook.FormPage{Form: form}, nil
}

// typedAnswersProperty is the switch of the three nodes that take answers from
// a page. Off is how they have always given them; an import turns it on.
func typedAnswersProperty(visible []node.VisibilityCondition) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "typedAnswers", Label: "Read answers by field type", Kind: node.PropertyBoolean, Default: false,
		Description: "A number field gives a number, and checkboxes or a multiple-choice dropdown give a list even with one choice. " +
			"Off, a number is text and one choice is text.",
		VisibleWhen: visible,
	}
}
