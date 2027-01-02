package nodes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Docs node. Resource, operation and parameter names are n8n's own;
// the calls are Google Docs API v1, plus Drive's files.create when a new
// document goes into a folder.
const (
	GoogleDocsExecutorID = "core.googleDocs"
	GoogleDocsNodeType   = "kilasflow.googleDocs"
	// GoogleDocsCredentialType is n8n's ID for it.
	GoogleDocsCredentialType = "googleDocsOAuth2Api"

	googleDocsAPIBase       = "https://docs.googleapis.com/v1"
	googleDocumentMIMEType  = "application/vnd.google-apps.document"
	googleDocsDefaultFolder = "default"

	googleDocsRequiredRevision = "requiredRevisionId"
	googleDocsTargetRevision   = "targetRevisionId"
)

// docsAPIRoot is a variable only so a test can aim it at a stub.
var docsAPIRoot = googleDocsAPIBase

var googleDocsAPI = googleService{name: "Google Docs", credentialType: GoogleDocsCredentialType}

// googleDocsOperations are the operations the node runs on its one resource.
var googleDocsOperations = map[string]bool{"create": true, "get": true, "update": true}

// googleDocsActions are the update actions the node sends, as action and
// object pairs.
var googleDocsActions = map[string]map[string]bool{
	"insert":     {"text": true, "pageBreak": true},
	"replaceAll": {"text": true},
	"delete":     {"contentRange": true},
}

// GoogleDocsSupports reports whether the node runs an operation.
func GoogleDocsSupports(resource, operation string) bool {
	return resource == "document" && googleDocsOperations[operation]
}

// GoogleDocsSupportsAction reports whether the node sends an update action.
func GoogleDocsSupportsAction(action, object string) bool {
	return googleDocsActions[action][object]
}

func googleDocsNode() node.Definition {
	shownFor := calendarShownFor
	return node.Definition{
		Type:        GoogleDocsNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Docs",
		Description: "Creates Google Docs documents, reads their text and edits them: insert text or a page break, replace text everywhere, delete a range.",
		Category:    "Productivity",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:file-pen-line"},
		IconColor:   "#4285f4",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: googleCredentials(GoogleDocsCredentialType),
		Parameters: []node.PropertyDefinition{
			googleAuthentication(googleAuthOnFiles),
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "document",
				Options: []node.PropertyOption{{Label: "Document", Value: "document"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "create",
				Options: []node.PropertyOption{
					{Label: "Create", Value: "create"},
					{Label: "Get", Value: "get"},
					{Label: "Update", Value: "update"},
				},
			},
			{
				Key: "driveId", Label: "Drive", Kind: node.PropertyString, Default: "myDrive",
				Description: "myDrive for the signed-in account's own Drive, or a shared drive's ID.",
				VisibleWhen: shownFor("create"),
			},
			{
				Key: "folderId", Label: "Folder", Kind: node.PropertyString, Default: googleDocsDefaultFolder,
				Description: "The ID of the folder the document goes into; default puts it at the top of the drive.",
				VisibleWhen: shownFor("create"),
			},
			{
				Key: "title", Label: "Title", Kind: node.PropertyString, Required: true,
				VisibleWhen: shownFor("create"),
			},
			{
				Key: "documentURL", Label: "Doc ID or URL", Kind: node.PropertyString, Required: true,
				Description: "The document's link, https://docs.google.com/document/d/…, or the ID inside it.",
				VisibleWhen: shownFor("get", "update"),
			},
			{
				Key: "simple", Label: "Simplify", Kind: node.PropertyBoolean, Default: true,
				Description: "Get answers the document's text; Update answers the document's ID. Off answers Google's full response.",
				VisibleWhen: shownFor("get", "update"),
			},
			{
				Key: "actionsUi", Label: "Actions", Kind: node.PropertyFixedCollection,
				Description: "What to change in the document. They run from top to bottom.",
				TypeOptions: &node.TypeOptions{MultipleValues: true, JSONValue: true},
				Groups:      []node.PropertyGroup{{Key: "actionFields", Label: "Action", Fields: googleDocsActionFields()}},
				VisibleWhen: shownFor("update"),
			},
			{
				Key: "updateFields", Label: "Write control", Kind: node.PropertyFixedCollection,
				Description: "Makes sure nobody changed the document since you read it. Empty updates it whatever its revision is.",
				TypeOptions: &node.TypeOptions{JSONValue: true},
				Groups: []node.PropertyGroup{{Key: "writeControlObject", Label: "Write control", Fields: []node.PropertyDefinition{
					{
						Key: "control", Label: "Revision mode", Kind: node.PropertyOptions, Default: googleDocsRequiredRevision,
						Options: []node.PropertyOption{
							{Label: "Stop if the document has changed", Value: googleDocsRequiredRevision},
							{Label: "Merge with newer changes", Value: googleDocsTargetRevision},
						},
					},
					{
						Key: "value", Label: "Revision ID", Kind: node.PropertyString,
						Description: "The revisionId that Get answers with Simplify off.",
					},
				}}},
				VisibleWhen: shownFor("update"),
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleDocsExecutorID,
		Validate:       validateGoogleDocs,
	}
}

// googleDocsActionFields are one update action's fields, under n8n's names.
func googleDocsActionFields() []node.PropertyDefinition {
	when := func(key string, values ...any) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(values))
		for _, value := range values {
			conditions = append(conditions, node.VisibilityCondition{Key: key, Equals: value})
		}
		return conditions
	}
	both := func(first, second []node.VisibilityCondition) []node.VisibilityCondition {
		return append(append([]node.VisibilityCondition{}, first...), second...)
	}
	inserts := when("action", "insert")
	deletes := when("action", "delete")
	replaces := when("action", "replaceAll")
	placed := when("action", "insert", "delete")
	return []node.PropertyDefinition{
		{
			Key: "action", Label: "Action", Kind: node.PropertyOptions, Default: "insert",
			Options: []node.PropertyOption{
				{Label: "Insert", Value: "insert"},
				{Label: "Find and replace text", Value: "replaceAll"},
				{Label: "Delete", Value: "delete"},
			},
		},
		{
			Key: "object", Label: "Object", Kind: node.PropertyOptions, Default: "text",
			Options: []node.PropertyOption{
				{Label: "Text", Value: "text", VisibleWhen: when("action", "insert", "replaceAll")},
				{Label: "Page break", Value: "pageBreak", VisibleWhen: inserts},
				{Label: "Content range", Value: "contentRange", VisibleWhen: deletes},
			},
		},
		{
			Key: "text", Label: "Text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3},
			Description: "The text to insert, or the text to look for when it is replaced. To look for a placeholder such as {{name}}, switch the field to Fixed after typing it.",
			VisibleWhen: when("object", "text"),
		},
		{
			Key: "replaceText", Label: "Replace with", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3},
			Description: "Empty removes the text that was found.",
			VisibleWhen: replaces,
		},
		{Key: "matchCase", Label: "Match case", Kind: node.PropertyBoolean, Default: false, VisibleWhen: replaces},
		{
			Key: "insertSegment", Label: "Part of the document", Kind: node.PropertyOptions, Default: "body",
			Options: []node.PropertyOption{
				{Label: "Body", Value: "body"},
				{Label: "Header", Value: "header"},
				{Label: "Footer", Value: "footer"},
			},
			VisibleWhen: placed,
		},
		{
			Key: "segmentId", Label: "Header or footer ID", Kind: node.PropertyString,
			Description: "Get lists it under headers or footers, with Simplify off.",
			VisibleWhen: both(placed, when("insertSegment", "header", "footer")),
		},
		{
			Key: "locationChoice", Label: "Position", Kind: node.PropertyOptions, Default: "endOfSegmentLocation",
			Options: []node.PropertyOption{
				{Label: "At the end", Value: "endOfSegmentLocation"},
				{Label: "At an index", Value: "location"},
			},
			VisibleWhen: inserts,
		},
		{
			Key: "index", Label: "Index", Kind: node.PropertyNumber, Default: float64(1),
			Description: "Where it goes, counted in characters. 1 is the start of the body.",
			VisibleWhen: both(inserts, when("locationChoice", "location")),
		},
		{
			Key: "startIndex", Label: "Start index", Kind: node.PropertyNumber, Required: true,
			Description: "The first character to delete. 1 is the start of the body.",
			VisibleWhen: deletes,
		},
		{
			Key: "endIndex", Label: "End index", Kind: node.PropertyNumber, Required: true,
			Description: "The first character to keep after the range.",
			VisibleWhen: deletes,
		},
	}
}

func validateGoogleDocs(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource := strings.TrimSpace(textValue(n.Parameters["resource"], "document"))
	operation := strings.TrimSpace(textValue(n.Parameters["operation"], "create"))
	if !GoogleDocsSupports(resource, operation) {
		return fmt.Errorf("the Google Docs node does not implement %s: %s; it creates, gets and updates documents", resource, operation)
	}
	return nil
}

// GoogleDocsExecutor runs the Google Docs node.
type GoogleDocsExecutor struct {
	google *GoogleClient
}

// NewGoogleDocsExecutor builds the node over the egress policy.
func NewGoogleDocsExecutor(policy safehttp.Policy) *GoogleDocsExecutor {
	return &GoogleDocsExecutor{google: NewGoogleClient(policy)}
}

func (executor *GoogleDocsExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.FromAIArguments != nil {
		// Run as an agent's tool form: refused before anything is sent to Google.
		if err := refuseWorkspaceToolRun(GoogleDocsToolNodeType, ir); err != nil {
			return nil, err
		}
	}
	return workspaceItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		resource, operation := chatOperation(resolved, "document", "create")
		var (
			payload map[string]any
			err     error
		)
		switch {
		case !GoogleDocsSupports(resource, operation):
			return nil, unsupportedChatOperation(resolved, "Google Docs", resource, operation)
		case operation == "create":
			payload, err = executor.create(ctx, resolved, request)
		case operation == "get":
			payload, err = executor.get(ctx, resolved, request)
		default:
			payload, err = executor.update(ctx, resolved, request)
		}
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
	})
}

func (executor *GoogleDocsExecutor) call(ctx context.Context, request engine.Request, ir workflow.IRNode, action, method, rawURL string, query url.Values, body any, dest any) error {
	return googleDocsAPI.call(ctx, executor.google, request, ir, action, method, rawURL, query, body, dest)
}

var (
	googleDocumentInURL = regexp.MustCompile(`/document/(?:u/\d+/)?d/([A-Za-z0-9_-]+)`)
	googleDocumentID    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// googleDocumentIDFrom reads the document a parameter names: its ID, or the
// ID inside its link. The ID goes into a URL path, so anything else is refused.
func googleDocumentIDFrom(raw any) (string, error) {
	text := locatorValue(raw)
	if text == "" {
		return "", fmt.Errorf("the document's ID or URL is required")
	}
	if match := googleDocumentInURL.FindStringSubmatch(text); match != nil {
		return match[1], nil
	}
	if googleDocumentID.MatchString(text) {
		return text, nil
	}
	// A link of Drive's own, such as https://drive.google.com/open?id=…
	if id := driveID(text); id != text && !strings.Contains(text, "/folders/") && !strings.Contains(text, "docs.google.com/") {
		return id, nil
	}
	return "", fmt.Errorf("%q is neither a Google Docs ID nor a link to a document", text)
}

func (executor *GoogleDocsExecutor) create(ctx context.Context, ir workflow.IRNode, request engine.Request) (map[string]any, error) {
	title := strings.TrimSpace(textValue(ir.Parameters["title"], ""))
	if title == "" {
		return nil, fmt.Errorf("node %q: the document's title is required", ir.Name)
	}
	folder := locatorValue(ir.Parameters["folderId"])
	drive := locatorValue(ir.Parameters["driveId"])
	parent := ""
	switch {
	case folder != "" && folder != googleDocsDefaultFolder && folder != "root":
		parent = folder
	case drive != "" && drive != "myDrive" && drive != "sharedWithMe":
		parent = drive
	}
	if parent == "" {
		var document map[string]any
		if err := executor.call(ctx, request, ir, "documents.create", http.MethodPost, docsAPIRoot+"/documents", nil, map[string]any{"title": title}, &document); err != nil {
			return nil, err
		}
		if document == nil {
			document = map[string]any{}
		}
		// n8n makes every document through Drive and answers Drive's file,
		// so a template reads $json.id and $json.name after Create; the
		// Docs answer carries the same under documentId and title.
		if _, present := document["id"]; !present {
			document["id"] = document["documentId"]
		}
		if _, present := document["name"]; !present {
			document["name"] = document["title"]
		}
		return document, nil
	}
	// The Docs API makes a document at the top of My Drive only; a document
	// in a folder is made through Drive.
	query := url.Values{}
	query.Set("supportsAllDrives", "true")
	query.Set("fields", "id,name,mimeType,parents,driveId,webViewLink")
	var file map[string]any
	body := map[string]any{"name": title, "mimeType": googleDocumentMIMEType, "parents": []any{parent}}
	if err := executor.call(ctx, request, ir, "drive.files.create", http.MethodPost, driveAPIRoot+"/files", query, body, &file); err != nil {
		var refusal *GoogleAPIError
		if errors.As(err, &refusal) && refusal.Status == http.StatusNotFound && refusal.Account == nil {
			// The credential's drive.file scope reaches only the files and
			// folders this app made or was handed, so a folder the user made
			// in Drive reads as missing.
			refusal.Hint = "The folder does not exist, or the Google Docs credential cannot see it: it asks for drive.file access, " +
				"which reaches only folders made through this app. Leave Folder at default, or use a folder a workflow created"
		}
		return nil, err
	}
	if file == nil {
		file = map[string]any{}
	}
	file["documentId"] = file["id"]
	file["title"] = file["name"]
	return file, nil
}

func (executor *GoogleDocsExecutor) get(ctx context.Context, ir workflow.IRNode, request engine.Request) (map[string]any, error) {
	documentID, err := googleDocumentIDFrom(ir.Parameters["documentURL"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	var document map[string]any
	if err := executor.call(ctx, request, ir, "documents.get", http.MethodGet, docsAPIRoot+"/documents/"+url.PathEscape(documentID), nil, nil, &document); err != nil {
		return nil, err
	}
	if !boolParameter(ir.Parameters["simple"], true) {
		return document, nil
	}
	var text strings.Builder
	writeDocumentText(&text, mapValue(document["body"])["content"])
	return map[string]any{"documentId": textValue(document["documentId"], documentID), "content": text.String()}, nil
}

// writeDocumentText appends the text of a document's structural elements:
// paragraphs' text runs, and the cells of tables and tables of contents.
func writeDocumentText(out *strings.Builder, raw any) {
	elements, _ := raw.([]any)
	for _, element := range elements {
		structural := mapValue(element)
		if paragraph := mapValue(structural["paragraph"]); paragraph != nil {
			parts, _ := paragraph["elements"].([]any)
			for _, part := range parts {
				if run := mapValue(mapValue(part)["textRun"]); run != nil {
					out.WriteString(textValue(run["content"], ""))
				}
			}
		}
		if table := mapValue(structural["table"]); table != nil {
			rows, _ := table["tableRows"].([]any)
			for _, row := range rows {
				cells, _ := mapValue(row)["tableCells"].([]any)
				for _, cell := range cells {
					writeDocumentText(out, mapValue(cell)["content"])
				}
			}
		}
		if contents := mapValue(structural["tableOfContents"]); contents != nil {
			writeDocumentText(out, contents["content"])
		}
	}
}

func (executor *GoogleDocsExecutor) update(ctx context.Context, ir workflow.IRNode, request engine.Request) (map[string]any, error) {
	documentID, err := googleDocumentIDFrom(ir.Parameters["documentURL"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	requests, err := googleDocsRequests(ir.Parameters["actionsUi"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(requests) == 0 {
		return nil, fmt.Errorf("node %q: add at least one action to update the document with", ir.Name)
	}
	body := map[string]any{"requests": requests}
	control := mapValue(jsonCollection(mapValue(jsonCollection(ir.Parameters["updateFields"]))["writeControlObject"]))
	kind := strings.TrimSpace(textValue(control["control"], ""))
	if kind == "" && strings.TrimSpace(textValue(control["value"], "")) != "" {
		// n8n's export leaves the mode out at its default.
		kind = googleDocsRequiredRevision
	}
	if kind != "" {
		if kind != googleDocsRequiredRevision && kind != googleDocsTargetRevision {
			return nil, fmt.Errorf("node %q: write control %q is not requiredRevisionId or targetRevisionId", ir.Name, kind)
		}
		body["writeControl"] = map[string]any{kind: textValue(control["value"], "")}
	}
	var answer map[string]any
	if err := executor.call(ctx, request, ir, "documents.batchUpdate", http.MethodPost, docsAPIRoot+"/documents/"+url.PathEscape(documentID)+":batchUpdate", nil, body, &answer); err != nil {
		return nil, err
	}
	if answer == nil {
		answer = map[string]any{}
	}
	if !boolParameter(ir.Parameters["simple"], true) {
		answer["documentId"] = textValue(answer["documentId"], documentID)
		return answer, nil
	}
	// n8n's simplified answer: the first request's reply, unwrapped (so a
	// Replace All answers occurrencesChanged), with the document's ID.
	simplified := map[string]any{}
	if replies, _ := answer["replies"].([]any); len(replies) > 0 {
		for _, reply := range mapValue(replies[0]) {
			if object := mapValue(reply); object != nil {
				for key, value := range object {
					simplified[key] = value
				}
			}
		}
	}
	simplified["documentId"] = textValue(answer["documentId"], documentID)
	return simplified, nil
}

// googleDocsRequests turns n8n's actions into batchUpdate requests, in order.
func googleDocsRequests(raw any) ([]any, error) {
	requests := make([]any, 0)
	parsed := jsonCollection(raw)
	if list, bare := parsed.([]any); bare {
		// A list on its own is read as the form shows it: as the actions.
		parsed = map[string]any{"actionFields": list}
	}
	for index, action := range collectionEntries(parsed, "actionFields") {
		verb := strings.TrimSpace(textValue(action["action"], "insert"))
		// n8n's export leaves an entry's fields out at their defaults, and
		// Object's default is text.
		object := strings.TrimSpace(textValue(action["object"], "text"))
		if !GoogleDocsSupportsAction(verb, object) {
			return nil, fmt.Errorf("action %d is %s %s, which this node does not send; it inserts text and page breaks, replaces text and deletes a content range", index+1, verb, object)
		}
		// n8n sends the segment ID only when Insert Segment is a header or a
		// footer; a leftover ID beside Body is not sent.
		segment := ""
		if strings.TrimSpace(textValue(action["insertSegment"], "")) != "body" {
			segment = strings.TrimSpace(textValue(action["segmentId"], ""))
		}
		// The body begins with a section break at index 0, so its text starts
		// at 1; a header's or footer's starts at 0.
		firstIndex := 1
		if segment != "" {
			firstIndex = 0
		}
		location := func() (map[string]any, error) {
			if textValue(action["locationChoice"], "endOfSegmentLocation") == "location" {
				position := intOr(action["index"], 1)
				if position < firstIndex {
					return nil, fmt.Errorf("action %d: a location's index starts at %d", index+1, firstIndex)
				}
				return map[string]any{"location": map[string]any{"index": position, "segmentId": segment}}, nil
			}
			return map[string]any{"endOfSegmentLocation": map[string]any{"segmentId": segment}}, nil
		}
		switch verb + ":" + object {
		case "insert:text":
			at, err := location()
			if err != nil {
				return nil, err
			}
			at["text"] = textValue(action["text"], "")
			requests = append(requests, map[string]any{"insertText": at})
		case "insert:pageBreak":
			at, err := location()
			if err != nil {
				return nil, err
			}
			requests = append(requests, map[string]any{"insertPageBreak": at})
		case "replaceAll:text":
			find := textValue(action["text"], "")
			if find == "" {
				return nil, fmt.Errorf("action %d: the text to replace is required", index+1)
			}
			requests = append(requests, map[string]any{"replaceAllText": map[string]any{
				"containsText": map[string]any{"text": find, "matchCase": boolParameter(action["matchCase"], false)},
				"replaceText":  textValue(action["replaceText"], ""),
			}})
		case "delete:contentRange":
			start, end := intOr(action["startIndex"], 0), intOr(action["endIndex"], 0)
			if start < firstIndex || end <= start {
				return nil, fmt.Errorf("action %d: a content range needs a start index of at least %d and an end index past it", index+1, firstIndex)
			}
			requests = append(requests, map[string]any{"deleteContentRange": map[string]any{
				"range": map[string]any{"startIndex": start, "endIndex": end, "segmentId": segment},
			}})
		}
	}
	return requests, nil
}
