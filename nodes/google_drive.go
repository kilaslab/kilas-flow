package nodes

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	GoogleDriveExecutorID        = "core.googleDrive"
	GoogleDriveTriggerExecutorID = "core.googleDriveTrigger"
	GoogleDriveNodeType          = "kilasflow.googleDrive"
	GoogleDriveTriggerNodeType   = "kilasflow.googleDriveTrigger"
	GoogleDriveCredentialType    = "googleDriveOAuth2Api"
)

func googleDriveNode() node.Definition {
	return node.Definition{
		Type:           GoogleDriveNodeType,
		Version:        workflow.V(1),
		DisplayName:    "Google Drive",
		Description:    "Searches, downloads, moves and manages files in Google Drive, My Drive and shared drives, and manages shared drives.",
		Category:       "Files",
		Group:          []node.NodeGroup{node.GroupOutput},
		Icon:           &node.NodeIcon{Light: "builtin:folder"},
		IconColor:      "#4285f4",
		Subtitle:       "{{ $parameter.operation }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Credentials:    googleCredentials(GoogleDriveCredentialType),
		Parameters:     googleDriveParameters(),
		SharedSettings: settingsSince020("A search that finds nothing gives one empty item, and a download puts the file's id, name, type and size in place of the item's own."),
		ExecutorID:     GoogleDriveExecutorID,
	}
}

func googleDriveTrigger() node.Definition {
	return node.Definition{
		Type:        GoogleDriveTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Drive Trigger",
		Description: "Starts a workflow when a file or folder in Google Drive is created or updated, in My Drive or a shared drive.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:folder"},
		IconColor:   "#4285f4",
		Subtitle:    "{{ $parameter.event }}",
		Outputs:     mainOutput(),
		Credentials: googleCredentials(GoogleDriveCredentialType),
		Parameters: []node.PropertyDefinition{
			googleAuthentication(googleAuthOnFiles),
			{
				Key: "triggerOn", Label: "Trigger on", Kind: node.PropertyOptions, Default: "specificFolder",
				Options: []node.PropertyOption{
					{Label: "Changes to a specific file", Value: "specificFile"},
					{Label: "Changes involving a specific folder", Value: "specificFolder"},
					{Label: "Changes to any file or folder", Value: "anyFileFolder"},
				},
			},
			{
				Key: "event", Label: "Event", Kind: node.PropertyOptions, Default: "fileUpdated",
				Options: []node.PropertyOption{
					{Label: "File created", Value: "fileCreated"},
					{Label: "File updated", Value: "fileUpdated"},
					{Label: "Folder created", Value: "folderCreated"},
					{Label: "Folder updated", Value: "folderUpdated"},
					{Label: "Watch folder updated", Value: "watchFolderUpdated"},
				},
			},
			{
				Key: "fileToWatch", Label: "File to watch", Kind: node.PropertyString,
				Description: "The file's ID: the long code in its link.",
				VisibleWhen: []node.VisibilityCondition{{Key: "triggerOn", Equals: "specificFile"}},
			},
			{
				Key: "folderToWatch", Label: "Folder to watch", Kind: node.PropertyString,
				Description: "The folder's ID: the long code in its link.",
				VisibleWhen: []node.VisibilityCondition{{Key: "triggerOn", Equals: "specificFolder"}},
			},
			{
				Key: "driveToWatch", Label: "Drive to watch", Kind: node.PropertyString,
				Description: "A shared drive's ID; empty or My Drive watches My Drive.",
				VisibleWhen: []node.VisibilityCondition{{Key: "triggerOn", Equals: "anyFileFolder"}},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "fileType", Label: "File type", Kind: node.PropertyString, Default: "all",
						Description: "Only files of this MIME type, such as application/pdf, or all."},
				},
			},
			pollTimesProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleDriveTriggerExecutorID,
		ValidateNew:    validatePollTimes,
	}
}

// GoogleDriveExecutor runs Drive file and folder operations.
type GoogleDriveExecutor struct {
	google *GoogleClient
}

// NewGoogleDriveExecutor builds the Drive action node.
func NewGoogleDriveExecutor(policy safehttp.Policy) *GoogleDriveExecutor {
	return &GoogleDriveExecutor{google: NewGoogleClient(policy)}
}

func (executor *GoogleDriveExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ir = withoutALimitOfNothing(ir)
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		resolved, err := resolveGoogleIR(ir, item, input, request, index)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		produced, err := executor.executeItem(ctx, resolved, item, request)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		output = append(output, produced...)
	}
	return workflow.NodeOutput{output}, nil
}

func (executor *GoogleDriveExecutor) executeItem(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	operation := strings.ToLower(strings.TrimSpace(textValue(ir.Parameters["operation"], "search")))
	resource := driveResource(ir)
	if resource == "drive" {
		return executor.sharedDrive(ctx, ir, item, request, operation)
	}
	switch {
	case operation == "search" || operation == "list" || resource == "filefolder" && operation == "":
		return executor.search(ctx, ir, item, request)
	case operation == "download":
		return executor.download(ctx, ir, item, request)
	case operation == "move":
		return executor.move(ctx, ir, item, request)
	case operation == "copy":
		return executor.copy(ctx, ir, item, request)
	case operation == "delete":
		return executor.delete(ctx, ir, item, request)
	case operation == "deletefile" || operation == "deletefolder":
		return executor.deleteOrTrash(ctx, ir, item, request, operation)
	case operation == "create" && resource == "folder":
		return executor.createFolder(ctx, ir, item, request)
	case operation == "create" || operation == "createfromtext":
		return executor.createFromText(ctx, ir, item, request)
	case operation == "upload":
		return executor.upload(ctx, ir, item, request)
	case operation == "share":
		return executor.share(ctx, ir, item, request)
	case operation == "update":
		return executor.update(ctx, ir, item, request)
	default:
		return nil, fmt.Errorf("node %q: unsupported google drive operation %q", ir.Name, operation)
	}
}

const (
	// driveDefaultLimit is how many files a search returns when it names
	// no limit; driveMaxListed bounds Return All.
	driveDefaultLimit = 100
	driveMaxListed    = 1000
)

// driveParams marks a request as one that may touch a shared drive. Drive
// refuses a shared drive's file or folder to a call that does not say so,
// so every call says so.
func driveParams(values url.Values) url.Values {
	if values == nil {
		values = url.Values{}
	}
	values.Set("supportsAllDrives", "true")
	return values
}

// isMyDrive is true for every way n8n and this node name My Drive: nothing,
// its list-mode label, or the root alias.
func isMyDrive(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "", "my drive", "mydrive", "root":
		return true
	}
	return false
}

// driveSharedDriveID is the shared drive the node works in: driveId, or a
// search filter's driveId; empty for My Drive.
func driveSharedDriveID(ir workflow.IRNode) string {
	id := driveID(ir.Parameters["driveId"])
	if id == "" {
		filter, _ := ir.Parameters["filter"].(map[string]any)
		id = driveID(filter["driveId"])
	}
	if isMyDrive(id) {
		return ""
	}
	return id
}

// driveListScope sets which drives a files.list covers: a named shared drive
// alone, the corpora the node names, and always items from every drive the
// credential can see, so a shared drive's files are never silently left out.
func driveListScope(ir workflow.IRNode, params url.Values, sharedDrive string) {
	driveParams(params)
	params.Set("includeItemsFromAllDrives", "true")
	corpora := strings.TrimSpace(textValue(ir.Parameters["corpora"], ""))
	if options, _ := ir.Parameters["options"].(map[string]any); corpora == "" && options != nil {
		corpora = strings.TrimSpace(textValue(options["corpora"], ""))
	}
	if sharedDrive != "" {
		params.Set("corpora", "drive")
		params.Set("driveId", sharedDrive)
		return
	}
	if corpora != "" {
		params.Set("corpora", corpora)
	}
}

// driveFileFields is what a step that makes or changes a file answers with. Left
// to itself Drive answers the id, the name and the type, without a link.
const driveFileFields = "kind,id,name,mimeType,parents,driveId,createdTime,modifiedTime,size,webViewLink,webContentLink"

var driveFieldName = regexp.MustCompile(`^[A-Za-z]+$`)

// driveFields is the usual fields and the ones options.fields adds, as an n8n
// workflow names them: a list, or * for all there are.
func driveFields(ir workflow.IRNode, usual string) string {
	fields := strings.Split(usual, ",")
	for _, field := range stringList(mapValue(ir.Parameters["options"])["fields"]) {
		if field == "*" {
			return field
		}
		if driveFieldName.MatchString(field) && !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	return strings.Join(fields, ",")
}

// driveResult asks for the fields a step answers with.
func driveResult(ir workflow.IRNode) url.Values {
	return driveParams(url.Values{"fields": []string{driveFields(ir, driveFileFields)}})
}

func driveLimit(ir workflow.IRNode) (int, error) {
	if boolValue(ir.Parameters["returnAll"]) {
		return driveMaxListed, nil
	}
	limit, err := googleLimit(ir, driveDefaultLimit)
	return min(limit, driveMaxListed), err
}

// driveSearchQuery builds the files.list query: the node's own query (or a
// name search), else the folder's children, with n8n's filter on what to
// search and whether trash counts.
func driveSearchQuery(ir workflow.IRNode, item workflow.Item) string {
	filter, _ := ir.Parameters["filter"].(map[string]any)
	raw := strings.TrimSpace(textValue(ir.Parameters["queryString"], textValue(ir.Parameters["query"], "")))
	clauses := make([]string, 0, 4)
	if raw != "" {
		if strings.EqualFold(strings.TrimSpace(textValue(ir.Parameters["searchMethod"], "")), "name") {
			clauses = append(clauses, fmt.Sprintf("name contains '%s'", escapeDriveQueryValue(raw)))
		} else if filter == nil {
			// The query as written, the way the node always ran it.
			return raw
		} else {
			clauses = append(clauses, "("+raw+")")
		}
	}
	// n8n's filter names the root (or My Drive) when the whole drive is
	// searched, so only another folder narrows the search.
	folder := driveID(filter["folderId"])
	if isMyDrive(folder) {
		folder = ""
	}
	if folder == "" && raw == "" && filter["folderId"] == nil {
		folder = driveFolderID(ir, item)
	}
	if folder != "" {
		clauses = append(clauses, fmt.Sprintf("'%s' in parents", escapeDriveQueryValue(folder)))
	}
	switch strings.ToLower(strings.TrimSpace(textValue(filter["whatToSearch"], ""))) {
	case "files":
		clauses = append(clauses, "mimeType != '"+driveFolderMimeType+"'")
	case "folders":
		clauses = append(clauses, "mimeType = '"+driveFolderMimeType+"'")
	}
	if types := stringList(filter["fileTypes"]); len(types) > 0 {
		alternatives := make([]string, 0, len(types))
		for _, mimeType := range types {
			if strings.EqualFold(mimeType, "*") || strings.EqualFold(mimeType, "all") {
				alternatives = nil
				break
			}
			alternatives = append(alternatives, fmt.Sprintf("mimeType = '%s'", escapeDriveQueryValue(mimeType)))
		}
		if len(alternatives) > 0 {
			clauses = append(clauses, "("+strings.Join(alternatives, " or ")+")")
		}
	}
	if !boolValue(filter["includeTrashed"]) {
		clauses = append(clauses, "trashed = false")
	}
	return strings.Join(clauses, " and ")
}

const driveFolderMimeType = "application/vnd.google-apps.folder"

func (executor *GoogleDriveExecutor) search(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	params := url.Values{}
	if query := driveSearchQuery(ir, item); query != "" {
		params.Set("q", query)
	}
	params.Set("fields", "nextPageToken,files("+driveFields(ir, "id,name,mimeType,parents,driveId,modifiedTime,size,webViewLink")+")")
	driveListScope(ir, params, driveSharedDriveID(ir))
	limit, err := driveLimit(ir)
	if err != nil {
		return nil, err
	}
	files, err := executor.listPages(ctx, ir, request, "/files", params, "files", limit)
	if err != nil {
		return nil, err
	}
	items := make([]workflow.Item, 0, len(files))
	for _, file := range files {
		items = append(items, workflow.Item{JSON: file, Paired: item.Paired})
	}
	if len(items) == 0 {
		return nothingFound(ir, item), nil
	}
	return items, nil
}

// listPages follows nextPageToken until limit entries under key are read.
func (executor *GoogleDriveExecutor) listPages(ctx context.Context, ir workflow.IRNode, request engine.Request, path string, params url.Values, key string, limit int) ([]map[string]any, error) {
	out := make([]map[string]any, 0)
	pageToken := ""
	for len(out) < limit {
		query := url.Values{}
		for name, values := range params {
			query[name] = append([]string(nil), values...)
		}
		pageSize := limit - len(out)
		if pageSize > 100 {
			pageSize = 100
		}
		query.Set("pageSize", strconv.Itoa(pageSize))
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		var page map[string]any
		if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodGet, driveAPIRoot+path, query, nil, &page); err != nil {
			return nil, err
		}
		entries, _ := page[key].([]any)
		for _, entry := range entries {
			if row, ok := entry.(map[string]any); ok && len(out) < limit {
				out = append(out, row)
			}
		}
		pageToken = strings.TrimSpace(textValue(page["nextPageToken"], ""))
		if pageToken == "" || len(entries) == 0 {
			break
		}
	}
	return out, nil
}

func (executor *GoogleDriveExecutor) download(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fileID := driveFileID(ir, item)
	if fileID == "" {
		return nil, fmt.Errorf("node %q: fileId is required to download", ir.Name)
	}
	var meta map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodGet, driveAPIRoot+"/files/"+url.PathEscape(fileID), driveParams(url.Values{"fields": []string{"id,name,mimeType,size"}}), nil, &meta); err != nil {
		return nil, err
	}
	mime := textValue(meta["mimeType"], "")
	downloadURL := driveAPIRoot + "/files/" + url.PathEscape(fileID)
	query := driveParams(url.Values{"alt": []string{"media"}})
	if strings.HasPrefix(mime, "application/vnd.google-apps.") {
		// An export knows nothing of shared drives and takes the format alone.
		downloadURL += "/export"
		query = url.Values{"mimeType": []string{driveExportType(ir, mime)}}
	}
	contents, response, err := executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodGet, downloadURL, query, nil)
	if err != nil {
		return nil, err
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: binary storage is not configured", ir.Name)
	}
	options := mapValue(ir.Parameters["options"])
	name := firstNonEmpty(strings.TrimSpace(textValue(options["fileName"], "")), textValue(meta["name"], ""), fileID)
	media := mime
	if response != nil && response.Header.Get("Content-Type") != "" {
		media = response.Header.Get("Content-Type")
	}
	reference, err := request.Binaries.Put(name, binary.MediaType(media, name, contents), bytes.NewReader(contents))
	if err != nil {
		return nil, fmt.Errorf("node %q: store downloaded file: %w", ir.Name, err)
	}
	awaiting.Got(ctx, -reference.Size)
	// n8n keeps the name of the file's field among the options.
	property := textValue(ir.Parameters["binaryPropertyName"], textValue(options["binaryPropertyName"], "data"))
	if property == "" {
		property = "data"
	}
	// Copies: the incoming item is also what the node before put out, and what
	// another branch reads.
	out := item
	out.JSON = make(map[string]any, len(item.JSON)+len(meta))
	// What came in stays as it was: an order's id and name are not the file's.
	first, last := meta, item.JSON
	if workflow.KeepsOldResults(ir.Settings) {
		first, last = last, first
	}
	maps.Copy(out.JSON, first)
	maps.Copy(out.JSON, last)
	out.Binary = workflow.WithFile(item.Binary, property, reference)
	return []workflow.Item{out}, nil
}

// driveExportType is the format a Google document is downloaded in: the one the
// step names for its kind, as an n8n workflow does, or a PDF.
func driveExportType(ir workflow.IRNode, mimeType string) string {
	conversion := mapValue(mapValue(mapValue(ir.Parameters["options"])["googleFileConversion"])["conversion"])
	key := map[string]string{
		"application/vnd.google-apps.document":     "docsToFormat",
		"application/vnd.google-apps.spreadsheet":  "sheetsToFormat",
		"application/vnd.google-apps.presentation": "slidesToFormat",
		"application/vnd.google-apps.drawing":      "drawingsToFormat",
	}[mimeType]
	if format := strings.TrimSpace(textValue(conversion[key], "")); format != "" {
		return format
	}
	return "application/pdf"
}

func (executor *GoogleDriveExecutor) move(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fileID := driveFileID(ir, item)
	if fileID == "" {
		return nil, fmt.Errorf("node %q: fileId is required to move", ir.Name)
	}
	destination := driveID(ir.Parameters["folderId"])
	if destination == "" {
		destination = driveID(item.JSON["folderId"])
	}
	if strings.EqualFold(destination, "root") && driveSharedDriveID(ir) != "" {
		destination = driveSharedDriveID(ir)
	}
	if destination == "" {
		return nil, fmt.Errorf("node %q: folderId is required to move", ir.Name)
	}
	// A file has one parent, and Drive refuses a second: the move has to name
	// the one it leaves. The item tells it only when it is that very file.
	parents := stringList(item.JSON["parents"])
	if len(parents) == 0 || textValue(item.JSON["id"], fileID) != fileID {
		var file map[string]any
		if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodGet, driveAPIRoot+"/files/"+url.PathEscape(fileID),
			driveParams(url.Values{"fields": []string{"parents"}}), nil, &file); err != nil {
			return nil, err
		}
		parents = stringList(file["parents"])
	}
	parents = slices.DeleteFunc(parents, func(parent string) bool { return parent == destination })
	query := driveParams(url.Values{"addParents": []string{destination}, "fields": []string{"id,name,parents,driveId"}})
	if len(parents) > 0 {
		query.Set("removeParents", strings.Join(parents, ","))
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPatch, driveAPIRoot+"/files/"+url.PathEscape(fileID), query, map[string]any{}, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GoogleDriveExecutor) copy(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fileID := driveFileID(ir, item)
	if fileID == "" {
		return nil, fmt.Errorf("node %q: fileId is required to copy", ir.Name)
	}
	body := map[string]any{}
	if name := strings.TrimSpace(textValue(ir.Parameters["name"], "")); name != "" {
		body["name"] = name
	}
	if folder := driveParentID(ir, item); folder != "" {
		body["parents"] = []string{folder}
	}
	options := mapValue(ir.Parameters["options"])
	if description := textValue(options["description"], ""); description != "" {
		body["description"] = description
	}
	if boolValue(options["copyRequiresWriterPermission"]) {
		body["copyRequiresWriterPermission"] = true
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPost, driveAPIRoot+"/files/"+url.PathEscape(fileID)+"/copy", driveResult(ir), body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GoogleDriveExecutor) delete(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fileID, err := driveTargetID(ir, item)
	if err != nil {
		return nil, err
	}
	if fileID == "" {
		return nil, fmt.Errorf("node %q: name the file or folder to delete", ir.Name)
	}
	if _, _, err := executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodDelete, driveAPIRoot+"/files/"+url.PathEscape(fileID), driveParams(nil), nil); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: map[string]any{"id": fileID, "deleted": true}, Paired: item.Paired}}, nil
}

// deleteOrTrash runs n8n's version-3 Delete File and Delete Folder: the file
// (fileId) or folder (folderNoRootId) goes to the trash unless
// options.deletePermanently says to delete it for good, as in n8n.
func (executor *GoogleDriveExecutor) deleteOrTrash(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	targetID := ""
	if operation == "deletefolder" {
		targetID = driveID(ir.Parameters["folderNoRootId"])
		if targetID == "" {
			var err error
			if targetID, err = driveFolderTargetID(ir, item); err != nil {
				return nil, err
			}
		}
	} else {
		targetID = driveFileID(ir, item)
	}
	if targetID == "" || isMyDrive(targetID) {
		return nil, fmt.Errorf("node %q: name the file or folder to delete (My Drive's root cannot be deleted)", ir.Name)
	}
	options, _ := ir.Parameters["options"].(map[string]any)
	path := driveAPIRoot + "/files/" + url.PathEscape(targetID)
	if boolValue(options["deletePermanently"]) {
		if _, _, err := executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodDelete, path, driveParams(nil), nil); err != nil {
			return nil, err
		}
	} else {
		var trashed map[string]any
		if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPatch, path, driveParams(nil), map[string]any{"trashed": true}, &trashed); err != nil {
			return nil, err
		}
	}
	return []workflow.Item{{JSON: map[string]any{"fileId": targetID, "success": true}, Paired: item.Paired}}, nil
}

func (executor *GoogleDriveExecutor) createFolder(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	name := strings.TrimSpace(textValue(ir.Parameters["name"], textValue(item.JSON["name"], "Untitled folder")))
	body := map[string]any{"name": name, "mimeType": driveFolderMimeType}
	if color := strings.TrimSpace(textValue(mapValue(ir.Parameters["options"])["folderColorRgb"], "")); color != "" {
		body["folderColorRgb"] = color
	}
	if folder := driveParentID(ir, item); folder != "" {
		body["parents"] = []string{folder}
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPost, driveAPIRoot+"/files", driveResult(ir), body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GoogleDriveExecutor) createFromText(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	name := strings.TrimSpace(textValue(ir.Parameters["name"], textValue(item.JSON["name"], "Untitled.txt")))
	content := textValue(ir.Parameters["content"], textValue(item.JSON["content"], textValue(item.JSON["text"], "")))
	body := map[string]any{"name": name, "mimeType": "text/plain"}
	if boolValue(mapValue(ir.Parameters["options"])["convertToGoogleDocument"]) {
		// Drive turns the text that follows into the document's own.
		body["mimeType"] = "application/vnd.google-apps.document"
	}
	driveFileProperties(ir, body)
	if folder := driveParentID(ir, item); folder != "" {
		body["parents"] = []string{folder}
	}
	var created map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPost, driveAPIRoot+"/files", driveResult(ir), body, &created); err != nil {
		return nil, err
	}
	fileID := textValue(created["id"], "")
	if fileID != "" && content != "" {
		written, err := executor.uploadMedia(ctx, ir, request, fileID, "text/plain; charset=utf-8", []byte(content))
		if err != nil {
			executor.removeEmpty(ctx, ir, request, fileID)
			return nil, err
		}
		if written != nil {
			created = written
		}
	}
	return []workflow.Item{{JSON: created, Paired: item.Paired}}, nil
}

// driveFileProperties puts the key and value pairs a step keeps with its file in
// body: properties, which every app sees, and appProperties, which only this one
// does.
func driveFileProperties(ir workflow.IRNode, body map[string]any) {
	options := mapValue(ir.Parameters["options"])
	for _, kind := range []struct{ field, option, rows string }{
		{"properties", "propertiesUi", "propertyValues"},
		{"appProperties", "appPropertiesUi", "appPropertyValues"},
	} {
		pairs := map[string]any{}
		for _, row := range collectionEntries(options[kind.option], kind.rows) {
			if key := strings.TrimSpace(textValue(row["key"], "")); key != "" {
				pairs[key] = textValue(row["value"], "")
			}
		}
		if len(pairs) > 0 {
			body[kind.field] = pairs
		}
	}
}

// driveContentParams adds to query what a step says about a file's contents.
func driveContentParams(ir workflow.IRNode, query url.Values) url.Values {
	options := mapValue(ir.Parameters["options"])
	for _, name := range []string{"keepRevisionForever", "useContentAsIndexableText"} {
		if boolValue(options[name]) {
			query.Set(name, "true")
		}
	}
	if language := strings.TrimSpace(textValue(options["ocrLanguage"], "")); language != "" {
		query.Set("ocrLanguage", language)
	}
	return query
}

// uploadMedia writes a file's bytes through Drive's upload endpoint. It answers
// the file as it is with them in it, or nil where Drive does not say.
func (executor *GoogleDriveExecutor) uploadMedia(ctx context.Context, ir workflow.IRNode, request engine.Request, fileID, mediaType string, contents []byte) (map[string]any, error) {
	query := driveContentParams(ir, driveResult(ir))
	query.Set("uploadType", "media")
	answer, _, err := executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodPatch, driveUploadAPIRoot+"/files/"+url.PathEscape(fileID), query, googleMedia{mediaType: mediaType, contents: contents})
	if err != nil {
		return nil, err
	}
	var file map[string]any
	if json.Unmarshal(answer, &file) != nil || file["id"] == nil {
		return nil, nil
	}
	return file, nil
}

// removeEmpty takes back the file a step made for contents that did not arrive.
// Left there, every retry added an empty one. The step fails with the upload's
// own error, so what comes of this is not said.
func (executor *GoogleDriveExecutor) removeEmpty(ctx context.Context, ir workflow.IRNode, request engine.Request, fileID string) {
	_, _, _ = executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodDelete, driveAPIRoot+"/files/"+url.PathEscape(fileID), driveParams(nil), nil)
}

func (executor *GoogleDriveExecutor) upload(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	var files engine.HeldFiles
	defer files.Release(ctx)
	reference, contents, err := driveInputFile(ctx, &files, ir, item, request)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(textValue(ir.Parameters["name"], reference.FileName))
	if name == "" {
		name = "upload.bin"
	}
	// The type goes with the file, or Drive keeps a picture or a PDF as a file
	// of no kind, which it neither shows nor searches.
	meta := map[string]any{"name": name, "mimeType": driveFileType(reference)}
	driveFileProperties(ir, meta)
	if folder := driveParentID(ir, item); folder != "" {
		meta["parents"] = []string{folder}
	}
	var created map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPost, driveAPIRoot+"/files", driveResult(ir), meta, &created); err != nil {
		return nil, err
	}
	if fileID := textValue(created["id"], ""); fileID != "" {
		uploaded, err := executor.uploadMedia(ctx, ir, request, fileID, driveMediaType(reference), contents)
		if err != nil {
			executor.removeEmpty(ctx, ir, request, fileID)
			return nil, err
		}
		if uploaded != nil {
			created = uploaded
		}
	}
	return []workflow.Item{{JSON: created, Paired: item.Paired}}, nil
}

func driveMediaType(reference workflow.BinaryRef) string {
	if reference.MediaType == "" {
		return "application/octet-stream"
	}
	return reference.MediaType
}

// driveFileType is the type Drive files the upload under, which takes no
// parameters such as a charset.
func driveFileType(reference workflow.BinaryRef) string {
	mediaType, _, _ := strings.Cut(driveMediaType(reference), ";")
	return strings.TrimSpace(mediaType)
}

// driveInputFile reads the item's file that an upload or an update sends. The
// caller releases files once the bytes are sent.
func driveInputFile(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, item workflow.Item, request engine.Request) (workflow.BinaryRef, []byte, error) {
	key := "binaryPropertyName"
	if named, written := ir.Parameters[key]; !written || named == "" {
		key = "inputDataFieldName"
	}
	property, err := fileField(ir.Parameters, key)
	if err != nil {
		return workflow.BinaryRef{}, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if item.Binary == nil || item.Binary[property].ID == "" {
		return workflow.BinaryRef{}, nil, fmt.Errorf("node %q: incoming item has no binary property %q", ir.Name, property)
	}
	if request.Binaries == nil {
		return workflow.BinaryRef{}, nil, fmt.Errorf("node %q: binary storage is not configured", ir.Name)
	}
	if err := files.Hold(ctx, request.Binaries, 1, math.MaxInt64, item.Binary[property]); err != nil {
		return workflow.BinaryRef{}, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	contents, readErr := func() ([]byte, error) {
		body, stored, err := request.Binaries.Get(item.Binary[property].ID)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		return readWhole(body, stored.Size, math.MaxInt64-1)
	}()
	if readErr != nil {
		return workflow.BinaryRef{}, nil, fmt.Errorf("node %q: %w", ir.Name, readErr)
	}
	return item.Binary[property], contents, nil
}

func (executor *GoogleDriveExecutor) share(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fileID := ""
	if driveResource(ir) == "folder" && driveID(ir.Parameters["folderId"]) == "" {
		// Where n8n keeps the folder.
		fileID = driveID(ir.Parameters["folderNoRootId"])
	}
	if fileID == "" {
		var err error
		if fileID, err = driveTargetID(ir, item); err != nil {
			return nil, err
		}
	}
	if fileID == "" {
		return nil, fmt.Errorf("node %q: name the file or folder to share", ir.Name)
	}
	permissions, _ := ir.Parameters["permissions"].(map[string]any)
	if imported := mapValue(mapValue(ir.Parameters["permissionsUi"])["permissionsValues"]); len(permissions) == 0 && imported != nil {
		permissions = imported
	}
	role := textValue(permissions["role"], textValue(ir.Parameters["role"], "reader"))
	kind := textValue(permissions["type"], textValue(ir.Parameters["type"], "user"))
	email := textValue(permissions["emailAddress"], textValue(ir.Parameters["emailAddress"], ""))
	body := map[string]any{"role": role, "type": kind}
	if email != "" && (kind == "user" || kind == "group") {
		body["emailAddress"] = email
	}
	if domain := textValue(permissions["domain"], textValue(ir.Parameters["domain"], "")); domain != "" && kind == "domain" {
		body["domain"] = domain
	}
	options := mapValue(ir.Parameters["options"])
	discovery, set := permissions["allowFileDiscovery"]
	if !set {
		discovery, set = options["allowFileDiscovery"]
	}
	if set && (kind == "domain" || kind == "anyone") {
		body["allowFileDiscovery"] = boolValue(discovery)
	}
	query := driveParams(nil)
	for _, name := range []string{"sendNotificationEmail", "transferOwnership", "moveToNewOwnersRoot", "useDomainAdminAccess"} {
		if value, set := options[name]; set {
			query.Set(name, strconv.FormatBool(boolValue(value)))
		}
	}
	if message := textValue(options["emailMessage"], ""); message != "" {
		query.Set("emailMessage", message)
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPost, driveAPIRoot+"/files/"+url.PathEscape(fileID)+"/permissions", query, body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GoogleDriveExecutor) update(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fileID := driveFileID(ir, item)
	if fileID == "" {
		return nil, fmt.Errorf("node %q: fileId is required to update", ir.Name)
	}
	query := driveResult(ir)
	if !boolValue(ir.Parameters["changeFileContent"]) {
		driveContentParams(ir, query)
	} else {
		var files engine.HeldFiles
		defer files.Release(ctx)
		reference, contents, err := driveInputFile(ctx, &files, ir, item, request)
		if err != nil {
			return nil, err
		}
		if _, err := executor.uploadMedia(ctx, ir, request, fileID, driveMediaType(reference), contents); err != nil {
			return nil, err
		}
		files.Release(ctx)
	}
	body := map[string]any{}
	// newUpdatedFileName and changeFileContent are how an imported workflow
	// writes them.
	if name := strings.TrimSpace(textValue(ir.Parameters["name"], textValue(ir.Parameters["newUpdatedFileName"], ""))); name != "" {
		body["name"] = name
	}
	if trashed, set := mapValue(ir.Parameters["options"])["trashed"]; set {
		body["trashed"] = boolValue(trashed)
	}
	driveFileProperties(ir, body)
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPatch, driveAPIRoot+"/files/"+url.PathEscape(fileID), query, body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

// --- Shared drives -----------------------------------------------------------------

// sharedDrive runs n8n's Shared Drive resource: create, get, list, update and
// deleteDrive, on Drive's drives collection.
func (executor *GoogleDriveExecutor) sharedDrive(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	driveID := driveID(ir.Parameters["driveId"])
	needsID := func() error {
		if isMyDrive(driveID) {
			return fmt.Errorf("node %q: driveId (a shared drive's ID) is required", ir.Name)
		}
		return nil
	}
	options := mapValue(ir.Parameters["options"])
	// Drive takes these on an update alone.
	settings := map[string]any{}
	if color := strings.TrimSpace(textValue(options["colorRgb"], "")); color != "" {
		settings["colorRgb"] = color
	}
	if restrictions := mapValue(options["restrictions"]); len(restrictions) > 0 {
		settings["restrictions"] = restrictions
	}
	asAdmin := url.Values{}
	if boolValue(options["useDomainAdminAccess"]) {
		asAdmin.Set("useDomainAdminAccess", "true")
	}
	var payload map[string]any
	switch operation {
	case "create":
		name := strings.TrimSpace(textValue(ir.Parameters["name"], ""))
		if name == "" {
			return nil, fmt.Errorf("node %q: name is required to create a shared drive", ir.Name)
		}
		// Drive takes a request ID so a retried create makes one drive.
		buffer := make([]byte, 16)
		_, _ = rand.Read(buffer)
		query := url.Values{"requestId": []string{hex.EncodeToString(buffer)}}
		if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPost, driveAPIRoot+"/drives", query, map[string]any{"name": name}, &payload); err != nil {
			return nil, err
		}
		if created := textValue(payload["id"], ""); created != "" && len(settings) > 0 {
			path := driveAPIRoot + "/drives/" + url.PathEscape(created)
			if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPatch, path, nil, settings, &payload); err != nil {
				// Taken back, or every retry made another.
				_, _, _ = executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodDelete, path, nil, nil)
				return nil, err
			}
		}
	case "get":
		if err := needsID(); err != nil {
			return nil, err
		}
		if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodGet, driveAPIRoot+"/drives/"+url.PathEscape(driveID), asAdmin, nil, &payload); err != nil {
			return nil, err
		}
	case "update":
		if err := needsID(); err != nil {
			return nil, err
		}
		// An imported step keeps the name among its options.
		if name := strings.TrimSpace(textValue(ir.Parameters["name"], textValue(options["name"], ""))); name != "" {
			settings["name"] = name
		}
		if err := executor.google.json(ctx, request, ir, GoogleDriveCredentialType, http.MethodPatch, driveAPIRoot+"/drives/"+url.PathEscape(driveID), nil, settings, &payload); err != nil {
			return nil, err
		}
	case "deletedrive", "delete":
		if err := needsID(); err != nil {
			return nil, err
		}
		if _, _, err := executor.google.do(ctx, request, ir, GoogleDriveCredentialType, http.MethodDelete, driveAPIRoot+"/drives/"+url.PathEscape(driveID), nil, nil); err != nil {
			return nil, err
		}
		payload = map[string]any{"success": true}
	case "list":
		params := asAdmin
		if q := strings.TrimSpace(textValue(options["q"], "")); q != "" {
			params.Set("q", q)
		}
		limit, err := driveLimit(ir)
		if err != nil {
			return nil, err
		}
		drives, err := executor.listPages(ctx, ir, request, "/drives", params, "drives", limit)
		if err != nil {
			return nil, err
		}
		items := make([]workflow.Item, 0, len(drives))
		for _, drive := range drives {
			items = append(items, workflow.Item{JSON: drive, Paired: item.Paired})
		}
		if len(items) == 0 {
			return nothingFound(ir, item), nil
		}
		return items, nil
	default:
		return nil, fmt.Errorf("node %q: unsupported shared drive operation %q", ir.Name, operation)
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

// driveLinkID finds the id in a link to a file or a folder: /file/d/<id>/view,
// /document/d/<id>/edit, /drive/folders/<id>, or an older one with ?id=<id>.
var driveLinkID = regexp.MustCompile(`(?:/d/|/folders/|[?&]id=)([A-Za-z0-9_-]+)`)

// driveID reads a file's, a folder's or a shared drive's id from a locator. n8n
// takes a link there too, in its By URL mode, and the link can come from the data,
// as webViewLink of a listed file does.
func driveID(raw any) string {
	value := locatorValue(raw)
	link, err := url.Parse(value)
	if err != nil || (link.Scheme != "https" && link.Scheme != "http") {
		return value
	}
	if host := strings.ToLower(link.Hostname()); host != "drive.google.com" && host != "docs.google.com" {
		return value
	}
	if found := driveLinkID.FindStringSubmatch(value); found != nil {
		return found[1]
	}
	return value
}

func driveFileID(ir workflow.IRNode, item workflow.Item) string {
	if id := driveID(ir.Parameters["fileId"]); id != "" {
		return id
	}
	return driveID(item.JSON["id"])
}

// driveTargetID is what Share and Delete act on: for a folder the Folder ID,
// for anything else the File ID, and the incoming item's id when that one is
// empty. The other field is off the form and may hold what it did for another
// operation, and Delete skips the trash, so it is not a stand-in.
//
// A file step that names no file, on an item without an id, still takes the
// folder: 0.1.0 did, and nothing else is named that it could be instead.
func driveTargetID(ir workflow.IRNode, item workflow.Item) (string, error) {
	if driveResource(ir) == "folder" {
		return driveFolderTargetID(ir, item)
	}
	if id := driveFileID(ir, item); id != "" {
		return id, nil
	}
	return driveFolderID(ir, item), nil
}

// driveFolderTargetID is the folder a step deletes or shares. A step saved by
// 0.1.0 may name it in File ID, which its form had for folders too and the
// form no longer shows. That value may as well be a file from before the step
// was about a folder, so the step says what to do rather than pick one.
func driveFolderTargetID(ir workflow.IRNode, item workflow.Item) (string, error) {
	if id := driveID(ir.Parameters["folderId"]); id != "" {
		return id, nil
	}
	incoming := driveID(item.JSON["id"])
	if stored := driveID(ir.Parameters["fileId"]); stored != "" && stored != incoming {
		return "", fmt.Errorf("node %q: Folder ID is empty, and this step also holds the File ID %q. Nothing was changed. Put the folder's ID in Folder ID, or {{ $json.id }} for the incoming item's", ir.Name, stored)
	}
	if incoming != "" {
		return incoming, nil
	}
	return driveFolderID(ir, item), nil
}

// driveResource is what kind of thing a step is about, in lower case.
func driveResource(ir workflow.IRNode) string {
	return strings.ToLower(strings.TrimSpace(textValue(ir.Parameters["resource"], "file")))
}

func driveFolderID(ir workflow.IRNode, item workflow.Item) string {
	if id := driveID(ir.Parameters["folderId"]); id != "" {
		return id
	}
	if id := driveID(ir.Parameters["folderToWatch"]); id != "" {
		return id
	}
	return driveID(item.JSON["folderId"])
}

// driveParentID is where a new or copied file goes: the folder, and in a
// shared drive whose folder is its root, the drive itself (a shared drive's
// root folder has the drive's ID).
func driveParentID(ir workflow.IRNode, item workflow.Item) string {
	folder := driveFolderID(ir, item)
	shared := driveSharedDriveID(ir)
	if shared != "" && isMyDrive(folder) {
		return shared
	}
	return folder
}

// GoogleDriveTriggerExecutor emits the polled Drive change on a manual run.
type GoogleDriveTriggerExecutor struct{}

func (GoogleDriveTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// GoogleDrivePoller fetches files and folders changed since the last tick.
type GoogleDrivePoller struct {
	google *GoogleClient
}

// NewGoogleDrivePoller builds the Drive trigger poll handler.
func NewGoogleDrivePoller(policy safehttp.Policy) *GoogleDrivePoller {
	return &GoogleDrivePoller{google: newGooglePollClient(policy)}
}

type drivePollCursor struct {
	PageToken    string `json:"pageToken"`
	ModifiedTime string `json:"modifiedTime"`
}

// driveTriggerWatch is what one trigger watches, read from n8n's parameters.
type driveTriggerWatch struct {
	event       string // lower-cased n8n event
	triggerOn   string // specificfile, specificfolder or anyfilefolder
	file        string
	folder      string
	sharedDrive string
	fileType    string
}

func driveTriggerWatchOf(parameters map[string]any) driveTriggerWatch {
	watch := driveTriggerWatch{
		event:     strings.ToLower(strings.TrimSpace(textValue(parameters["event"], "fileUpdated"))),
		triggerOn: strings.ToLower(strings.TrimSpace(textValue(parameters["triggerOn"], ""))),
		file:      driveID(parameters["fileToWatch"]),
		folder:    driveID(parameters["folderToWatch"]),
	}
	if watch.folder == "" {
		watch.folder = driveID(parameters["folderId"])
	}
	if drive := driveID(parameters["driveToWatch"]); !isMyDrive(drive) {
		watch.sharedDrive = drive
	} else if drive := driveID(parameters["driveId"]); !isMyDrive(drive) {
		watch.sharedDrive = drive
	}
	if watch.triggerOn == "" {
		// Before triggerOn existed here a folder was the only thing watched.
		watch.triggerOn = "specificfolder"
		if watch.folder == "" {
			watch.triggerOn = "anyfilefolder"
		}
	}
	if options, _ := parameters["options"].(map[string]any); options != nil {
		watch.fileType = strings.TrimSpace(textValue(options["fileType"], ""))
	}
	if strings.EqualFold(watch.fileType, "all") {
		watch.fileType = ""
	}
	return watch
}

// driveTimeAfter compares two RFC 3339 times as times. Drive writes
// milliseconds (…T10:00:00.500Z) and the first cursor has none
// (…T10:00:00Z); as text the first sorts before the second, so a change in
// the cursor's own second would be missed, or fetched again every tick.
func driveTimeAfter(stamp, cursor string) bool {
	parsedStamp, stampErr := time.Parse(time.RFC3339Nano, stamp)
	parsedCursor, cursorErr := time.Parse(time.RFC3339Nano, cursor)
	if stampErr != nil || cursorErr != nil {
		return stamp > cursor
	}
	return parsedStamp.After(parsedCursor)
}

// createdEvent is true for the events that fire on creation, which page on
// createdTime rather than modifiedTime.
func (watch driveTriggerWatch) createdEvent() bool {
	return watch.event == "filecreated" || watch.event == "foldercreated"
}

// driveTriggerFields is what the trigger hands on of a file.
const driveTriggerFields = "id,name,mimeType,description,parents,driveId,modifiedTime,createdTime,size,md5Checksum," +
	"originalFilename,fileExtension,webViewLink,webContentLink,thumbnailLink,iconLink,owners,lastModifyingUser"

// drivePollBatch caps how many files one tick reads.
const drivePollBatch = 50

func (pollerHandler *GoogleDrivePoller) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	ir := irFromNode(claim.Node)
	var cursor drivePollCursor
	if strings.TrimSpace(claim.Cursor.Cursor) != "" {
		_ = json.Unmarshal([]byte(claim.Cursor.Cursor), &cursor)
	}
	watch := driveTriggerWatchOf(claim.Node.Parameters)

	// One file, or the watched folder itself: read it and fire when it
	// changed since the cursor.
	if watch.triggerOn == "specificfile" || watch.event == "watchfolderupdated" {
		target := watch.file
		if watch.event == "watchfolderupdated" {
			target = watch.folder
		}
		if target == "" {
			return nil, claim.Cursor.Cursor, fmt.Errorf("node %q: name the file or folder to watch", ir.Name)
		}
		var file map[string]any
		params := driveParams(url.Values{"fields": []string{driveTriggerFields + ",trashed"}})
		if err := pollerHandler.google.json(ctx, claim.Request, ir, GoogleDriveCredentialType, http.MethodGet, driveAPIRoot+"/files/"+url.PathEscape(target), params, nil, &file); err != nil {
			return nil, claim.Cursor.Cursor, err
		}
		modified := textValue(file["modifiedTime"], "")
		if cursor.ModifiedTime == "" {
			cursor.ModifiedTime = claim.Now.UTC().Format(time.RFC3339)
			encoded, _ := json.Marshal(cursor)
			return nil, string(encoded), nil
		}
		// Nothing in the trash starts a workflow, as in a watched folder.
		if boolValue(file["trashed"]) || !driveTimeAfter(modified, cursor.ModifiedTime) {
			return nil, claim.Cursor.Cursor, nil
		}
		delete(file, "trashed")
		cursor.ModifiedTime = modified
		encoded, _ := json.Marshal(cursor)
		return []workflow.Item{{JSON: file}}, string(encoded), nil
	}

	timeField := "modifiedTime"
	if watch.createdEvent() {
		timeField = "createdTime"
	}
	clauses := []string{"trashed = false"}
	if watch.triggerOn == "specificfolder" && watch.folder != "" {
		clauses = append(clauses, fmt.Sprintf("'%s' in parents", escapeDriveQueryValue(watch.folder)))
	}
	switch watch.event {
	case "filecreated", "fileupdated":
		clauses = append(clauses, "mimeType != '"+driveFolderMimeType+"'")
	case "foldercreated", "folderupdated":
		clauses = append(clauses, "mimeType = '"+driveFolderMimeType+"'")
	}
	if watch.fileType != "" && (watch.event == "filecreated" || watch.event == "fileupdated") {
		clauses = append(clauses, fmt.Sprintf("mimeType = '%s'", escapeDriveQueryValue(watch.fileType)))
	}
	if cursor.ModifiedTime != "" {
		clauses = append(clauses, fmt.Sprintf("%s > '%s'", timeField, escapeDriveQueryValue(cursor.ModifiedTime)))
	}
	params := url.Values{}
	params.Set("q", strings.Join(clauses, " and "))
	params.Set("fields", "files("+driveTriggerFields+")")
	params.Set("orderBy", timeField)
	params.Set("pageSize", strconv.Itoa(drivePollBatch))
	driveParams(params)
	params.Set("includeItemsFromAllDrives", "true")
	if watch.sharedDrive != "" {
		params.Set("corpora", "drive")
		params.Set("driveId", watch.sharedDrive)
	}
	var payload struct {
		Files []map[string]any `json:"files"`
	}
	if err := pollerHandler.google.json(ctx, claim.Request, ir, GoogleDriveCredentialType, http.MethodGet, driveAPIRoot+"/files", params, nil, &payload); err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	if cursor.ModifiedTime == "" {
		cursor.ModifiedTime = claim.Now.UTC().Format(time.RFC3339)
		encoded, _ := json.Marshal(cursor)
		return nil, string(encoded), nil
	}
	items := make([]workflow.Item, 0, len(payload.Files))
	latest := cursor.ModifiedTime
	for _, file := range payload.Files {
		stamp := textValue(file[timeField], "")
		if driveTimeAfter(stamp, latest) {
			latest = stamp
		}
		items = append(items, workflow.Item{JSON: file})
	}
	if len(payload.Files) == drivePollBatch {
		// The oldest changes come first, so the rest lie past this cursor.
		claim.LeaveBacklog()
	}
	cursor.ModifiedTime = latest
	encoded, _ := json.Marshal(cursor)
	return items, string(encoded), nil
}
