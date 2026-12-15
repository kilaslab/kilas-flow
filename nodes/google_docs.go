package nodes

import (
	"context"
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
		Credentials: []node.CredentialRequirement{{Type: GoogleDocsCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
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
				Key: "actionsUi", Label: "Actions", Kind: node.PropertyJSON,
				Description: "`{\"actionFields\": [{\"action\": \"insert\", \"object\": \"text\", \"text\": \"Hello\"}]}`. " +
					"Actions: insert text or pageBreak (at the end of the body, or at locationChoice location with index), " +
					"replaceAll text (text, replaceText, matchCase), delete contentRange (startIndex, endIndex).",
				VisibleWhen: shownFor("update"),
			},
			{
				Key: "updateFields", Label: "Update Fields", Kind: node.PropertyCollection,
				VisibleWhen: shownFor("update"),
				Fields: []node.PropertyDefinition{
					{Key: "writeControlObject", Label: "Write Control", Kind: node.PropertyJSON,
						Description: "`{\"control\": \"requiredRevisionId\", \"value\": \"…\"}`: refuse the edit unless the document is at this revision."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleDocsExecutorID,
		Validate:       validateGoogleDocs,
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
	control := mapValue(jsonCollection(mapValue(ir.Parameters["updateFields"])["writeControlObject"]))
	if kind := strings.TrimSpace(textValue(control["control"], "")); kind != "" {
		if kind != "requiredRevisionId" && kind != "targetRevisionId" {
			return nil, fmt.Errorf("node %q: write control %q is not requiredRevisionId or targetRevisionId", ir.Name, kind)
		}
		body["writeControl"] = map[string]any{kind: textValue(control["value"], "")}
	}
	var answer map[string]any
	if err := executor.call(ctx, request, ir, "documents.batchUpdate", http.MethodPost, docsAPIRoot+"/documents/"+url.PathEscape(documentID)+":batchUpdate", nil, body, &answer); err != nil {
		return nil, err
	}
	if !boolParameter(ir.Parameters["simple"], true) {
		return answer, nil
	}
	return map[string]any{"documentId": textValue(answer["documentId"], documentID)}, nil
}

// googleDocsRequests turns n8n's actions into batchUpdate requests, in order.
func googleDocsRequests(raw any) ([]any, error) {
	requests := make([]any, 0)
	for index, action := range collectionEntries(jsonCollection(raw), "actionFields") {
		verb := strings.TrimSpace(textValue(action["action"], ""))
		object := strings.TrimSpace(textValue(action["object"], ""))
		if !GoogleDocsSupportsAction(verb, object) {
			return nil, fmt.Errorf("action %d is %s %s, which this node does not send; it inserts text and page breaks, replaces text and deletes a content range", index+1, verb, object)
		}
		segment := strings.TrimSpace(textValue(action["segmentId"], ""))
		location := func() (map[string]any, error) {
			if textValue(action["locationChoice"], "endOfSegmentLocation") == "location" {
				position := intOr(action["index"], 0)
				if position < 1 {
					return nil, fmt.Errorf("action %d: a location's index starts at 1", index+1)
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
			if start < 1 || end <= start {
				return nil, fmt.Errorf("action %d: a content range needs a start index of at least 1 and an end index past it", index+1)
			}
			requests = append(requests, map[string]any{"deleteContentRange": map[string]any{
				"range": map[string]any{"startIndex": start, "endIndex": end, "segmentId": segment},
			}})
		}
	}
	return requests, nil
}
