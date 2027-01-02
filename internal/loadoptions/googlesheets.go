package loadoptions

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sheetsa1"
)

// The loaders the Google Sheets node's pickers are built from. The node
// names them as data, and this package decides what they mean.
const (
	// GoogleSheetsDocumentsLoader lists the spreadsheets the credential can see.
	GoogleSheetsDocumentsLoader = "googleSheets.documents"
	// GoogleSheetsSheetsLoader lists the tabs of one spreadsheet, valued by gid.
	GoogleSheetsSheetsLoader = "googleSheets.sheets"
	// GoogleSheetsColumnsLoader is the schema loader behind the columns mapper.
	GoogleSheetsColumnsLoader = "googleSheets.columns"
	// GoogleSheetsHeadingsLoader lists the column names of a tab, for a setting
	// that picks among them, such as the trigger's Columns to Watch.
	GoogleSheetsHeadingsLoader = "googleSheets.headings"
)

// The dependency keys these loaders read.
const (
	googleSheetsDocumentDependency  = "documentId"
	googleSheetsSheetDependency     = "sheetName"
	googleSheetsOperationDependency = "operation"
	// googleSheetsOptionsDependency is the node's Options collection as JSON,
	// which says which row the column names are on.
	googleSheetsOptionsDependency = "options"
)

// The API roots, variables only so a test can aim them at a stub.
var (
	googleDriveBase  = "https://www.googleapis.com/drive/v3"
	googleSheetsBase = "https://sheets.googleapis.com/v4"
	// GoogleCalendarsLoader reads here.
	googleCalendarBase = "https://www.googleapis.com/calendar/v3"
)

var (
	spreadsheetLink = regexp.MustCompile(`/spreadsheets/(?:u/[0-9]+/)?d/([A-Za-z0-9_-]+)`)
	spreadsheetID   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	gidInText       = regexp.MustCompile(`(?:^|[#?&])gid=([0-9]+)`)
)

// RegisterGoogleSheets installs the Sheets pickers' loaders.
//
// They read Google on behalf of whoever holds the editor, outside a run, so each
// call carries the checks a run's request would: the egress policy, the
// credential's allowed hosts, the redirect scope and the credential's own
// authentication. An internal loader is given none of that for free.
func RegisterGoogleSheets(resolver *Resolver) error {
	if resolver == nil {
		return fmt.Errorf("an options resolver is required")
	}
	google := newGoogleReader(resolver)
	for name, loader := range map[string]InternalLoader{
		GoogleSheetsDocumentsLoader: googleSheetsDocuments(google),
		GoogleSheetsSheetsLoader:    googleSheetsSheets(google),
		GoogleSheetsHeadingsLoader:  googleSheetsHeadings(google),
	} {
		if err := resolver.RegisterInternal(name, loader); err != nil {
			return err
		}
	}
	return resolver.RegisterSchema(GoogleSheetsColumnsLoader, googleSheetsColumns(google))
}

func newGoogleReader(resolver *Resolver) googleReader {
	return googleReader{
		policy: resolver.policy,
		tokens: credentials.NewServiceAccountTokens(safehttp.NewClient(resolver.policy), googleServiceAccountTokenURL),
	}
}

// googleReader is what the Google loaders read Google with: the egress
// policy, and the service-account tokens a googleApi credential signs with.
type googleReader struct {
	policy safehttp.Policy
	tokens *credentials.ServiceAccountTokens
}

// googleServiceAccountTokenURL is empty in production, which is Google's
// fixed token endpoint; it is a variable only so a test can aim the
// service-account exchange at a stub.
var googleServiceAccountTokenURL = ""

// credentialAlternates are the credential types a picker accepts beside the
// OAuth2 type its loader names: the node signs in with either, so its pickers
// must too.
var credentialAlternates = map[string][]string{
	credentials.GoogleCalendarOAuthType:      {credentials.GoogleServiceAccountType},
	credentials.GoogleSheetsOAuthType:        {credentials.GoogleServiceAccountType},
	credentials.GoogleSheetsTriggerOAuthType: {credentials.GoogleServiceAccountType},
}

// googleGet reads one Google API URL as the scope's credential. It answers the
// status as well as the body, because a refusal for a missing scope is an
// answer the picker explains, not a failure.
func googleGet(ctx context.Context, google googleReader, scope Scope, rawURL string, query url.Values) ([]byte, int, error) {
	if scope.Credential == nil {
		return nil, 0, fmt.Errorf("this field needs a Google credential before it can be filled in")
	}
	record := scope.Credential.Record
	if !credentials.IsGoogleOAuth(record.Type) && record.Type != credentials.GoogleServiceAccountType {
		return nil, 0, fmt.Errorf("%q is not a Google credential", record.Name)
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, 0, fmt.Errorf("this field's request is not a valid URL")
	}
	if query != nil {
		target.RawQuery = query.Encode()
	}
	if err := google.policy.CheckURL(target); err != nil {
		return nil, 0, err
	}
	if !record.AllowsHost(target.Hostname()) {
		return nil, 0, fmt.Errorf("request target is not allowed: this credential cannot reach that host")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, 0, fmt.Errorf("this field's request could not be built")
	}
	// The scope has to survive a redirect: without it a 30x from Google's host
	// would carry the credential to a host its allowed domains never named.
	request = request.WithContext(safehttp.WithCredentialScope(request.Context(), record.RedirectScope()))
	if record.Type == credentials.GoogleServiceAccountType {
		token, err := google.tokens.Token(ctx, scope.Credential.Fields, serviceAccountReadScope(target, scope.Credential.For))
		if err != nil {
			return nil, 0, err
		}
		request.Header.Set("Authorization", "Bearer "+token)
	} else {
		credentialType, known := credentials.Default().Get(record.Type)
		if !known {
			return nil, 0, fmt.Errorf("this credential's type is not registered on this server")
		}
		if err := credentials.ApplyAuthentication(request, credentialType, scope.Credential.Fields); err != nil {
			return nil, 0, err
		}
	}
	response, err := safehttp.NewClient(google.policy).Do(request)
	if err != nil {
		return nil, 0, safehttp.RedactError(err)
	}
	defer response.Body.Close()
	body, _, err := google.policy.ReadResponse(response)
	if err != nil {
		return nil, 0, fmt.Errorf("Google's answer could not be read")
	}
	return body, response.StatusCode, nil
}

// serviceAccountReadScope is the scope a service account's token is minted
// with for one picker read, and the one a refusal names: listing spreadsheets
// reads Drive's metadata, and every other list asks for the scope the node
// itself runs with, so a Workspace admin who delegated the node's scopes has
// delegated the pickers' too.
func serviceAccountReadScope(target *url.URL, forType string) string {
	switch {
	case strings.HasPrefix(target.String(), googleDriveBase+"/"):
		return credentials.GoogleDriveMetadataScope
	case strings.HasPrefix(target.String(), googleCalendarBase+"/"):
		return credentials.GoogleCalendarScope
	case forType == credentials.GoogleSheetsTriggerOAuthType:
		return credentials.GoogleSheetsReadonlyScope
	default:
		return credentials.GoogleSheetsScope
	}
}

// googleRefused words a refused read of a list. What the person can put right is
// a reason to show beside the empty list, and anything else an error.
//
// Google's own message is left out: whoever fills in a form may not be who owns
// the credential, and the message can name the owner's Cloud project.
func googleRefused(scope Scope, service, action, rawURL string, status int, body []byte) (reason string, err error) {
	if status < http.StatusBadRequest {
		return "", nil
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("this field's request is not a valid URL")
	}
	call := googleerr.Call{Service: service, API: service + " API", Action: action, Scope: serviceAccountReadScope(target, scope.Credential.For)}
	if scope.Credential.Record.Type == credentials.GoogleServiceAccountType {
		if key, err := credentials.ParseServiceAccount(scope.Credential.Fields); err == nil {
			call.Account = &googleerr.Account{Email: key.Email(), Subject: key.Subject()}
		}
	}
	failure := call.Refused(status, body)
	failure.Message = ""
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return failure.Error(), nil
	}
	return "", failure
}

func googleSheetsDocuments(google googleReader) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		query := url.Values{}
		query.Set("q", "mimeType='application/vnd.google-apps.spreadsheet' and trashed=false")
		query.Set("fields", "nextPageToken,files(id,name)")
		query.Set("orderBy", "modifiedTime desc")
		query.Set("pageSize", "100")
		// Without these Drive leaves out what is in a shared drive.
		query.Set("includeItemsFromAllDrives", "true")
		query.Set("supportsAllDrives", "true")
		body, status, err := googleGet(ctx, google, scope, googleDriveBase+"/files", query)
		if err != nil {
			return Result{}, err
		}
		serviceAccount := scope.Credential.Record.Type == credentials.GoogleServiceAccountType
		if reason, err := googleRefused(scope, "Google Drive", "the list of spreadsheets", googleDriveBase+"/files", status, body); err != nil || reason != "" {
			return Result{Options: []Option{}, Reason: reason + ". Or choose By URL or By ID."}, err
		}
		var payload struct {
			NextPageToken string `json:"nextPageToken"`
			Files         []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"files"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return Result{}, fmt.Errorf("Google's list of spreadsheets was not JSON")
		}
		options := make([]Option, 0, len(payload.Files))
		for _, file := range payload.Files {
			options = append(options, Option{Label: file.Name, Value: file.ID})
		}
		result := Result{Options: options}
		if serviceAccount && len(options) == 0 {
			result.Reason = "A service account sees only the spreadsheets shared with its address. " +
				"Share one with it, or choose By URL or By ID."
		}
		if payload.NextPageToken != "" {
			result.Reason = "Showing the 100 most recently changed spreadsheets. For another one, choose By URL or By ID."
		}
		return result, nil
	}
}

// spreadsheetIDOf reads the spreadsheet a document dependency names. The value
// arrives as the locator's value alone, so it is an ID or a link; the mode that
// said which is not sent.
func spreadsheetIDOf(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if match := spreadsheetLink.FindStringSubmatch(value); match != nil {
		return match[1], nil
	}
	if !spreadsheetID.MatchString(value) {
		return "", fmt.Errorf("that document is neither a spreadsheet ID nor a spreadsheet link")
	}
	return value, nil
}

type spreadsheetTab struct {
	gid   int64
	title string
}

// spreadsheetTabs reads a spreadsheet's tab list. ok is false, with a reason
// the picker can show, when Google would not say.
func spreadsheetTabs(ctx context.Context, google googleReader, scope Scope, documentID string) (tabs []spreadsheetTab, reason string, err error) {
	query := url.Values{"fields": []string{"sheets.properties(sheetId,title,sheetType)"}}
	body, status, err := googleGet(ctx, google, scope, googleSheetsBase+"/spreadsheets/"+url.PathEscape(documentID), query)
	if err != nil {
		return nil, "", err
	}
	if reason, err := googleRefused(scope, "Google Sheets", "that spreadsheet", googleSheetsBase+"/spreadsheets", status, body); err != nil || reason != "" {
		return nil, reason + ".", err
	}
	var payload struct {
		Sheets []struct {
			Properties struct {
				SheetID int64  `json:"sheetId"`
				Title   string `json:"title"`
				Type    string `json:"sheetType"`
			} `json:"properties"`
		} `json:"sheets"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, "", fmt.Errorf("Google's list of tabs was not JSON")
	}
	for _, sheet := range payload.Sheets {
		if sheet.Properties.Type == "OBJECT" {
			// A chart on a tab of its own has no cells to read or write.
			continue
		}
		tabs = append(tabs, spreadsheetTab{gid: sheet.Properties.SheetID, title: sheet.Properties.Title})
	}
	return tabs, "", nil
}

func googleSheetsSheets(google googleReader) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		documentID, err := spreadsheetIDOf(scope.Dependencies[googleSheetsDocumentDependency])
		if err != nil {
			return Result{}, err
		}
		if documentID == "" {
			return Result{Options: []Option{}, Reason: "choose a document first"}, nil
		}
		tabs, reason, err := spreadsheetTabs(ctx, google, scope, documentID)
		if err != nil {
			return Result{}, err
		}
		options := make([]Option, 0, len(tabs))
		for _, tab := range tabs {
			options = append(options, Option{Label: tab.title, Value: strconv.FormatInt(tab.gid, 10)})
		}
		return Result{Options: options, Reason: reason}, nil
	}
}

// tabNamed finds the tab a sheet dependency names. The dependency is the
// locator's value alone: a gid from the list mode, which reaches here as text
// and, for a large gid, in exponent form after a float64 round trip; or a
// title. A number that is no tab's gid is tried as a title.
func tabNamed(tabs []spreadsheetTab, value string) (spreadsheetTab, bool) {
	value = strings.TrimSpace(value)
	// A link names its tab by the gid after # or ?; "gid=7" alone does too.
	if match := gidInText.FindStringSubmatch(value); match != nil {
		value = match[1]
	}
	if number, err := strconv.ParseFloat(value, 64); err == nil && number == math.Trunc(number) && number >= 0 && number < 1<<53 {
		for _, tab := range tabs {
			if tab.gid == int64(number) {
				return tab, true
			}
		}
	}
	for _, tab := range tabs {
		if tab.title == value {
			return tab, true
		}
	}
	return spreadsheetTab{}, false
}

// headingText is a header cell as the text the node uses for it. The node keys a
// mapped value, a read row and a filter by a heading exactly as written, so the
// pickers offer it exactly as written too: no trimming, and a number as the text
// a cell shows.
func headingText(cell any) string {
	switch typed := cell.(type) {
	case nil:
		return ""
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return fmt.Sprint(typed)
	}
}

// headerRowOf reads which row the column names are on from the node's Options
// collection, sent as JSON: Data Location on Sheet for the writing operations,
// and for the trigger its rows or the start of its A1 range. Anything it cannot
// read is row 1. A setting that is an expression cannot be known while editing,
// and is answered with a reason rather than guessed as row 1.
func headerRowOf(optionsJSON string) (row int, reason string) {
	var options map[string]any
	if strings.TrimSpace(optionsJSON) == "" || json.Unmarshal([]byte(optionsJSON), &options) != nil {
		return 1, ""
	}
	group := func(name string) map[string]any {
		holder, _ := options[name].(map[string]any)
		values, _ := holder["values"].(map[string]any)
		return values
	}
	whole := func(value any) int {
		switch typed := value.(type) {
		case float64:
			return int(typed)
		case string:
			number, _ := strconv.Atoi(strings.TrimSpace(typed))
			return number
		}
		return 0
	}
	const expressionReason = "the header row depends on an expression, which cannot be resolved while editing."
	locate := group("locationDefine")
	if property.ExpressionMarker(locate["headerRow"]) {
		return 1, expressionReason
	}
	if row := whole(locate["headerRow"]); row >= 1 {
		return row, ""
	}
	location := group("dataLocationOnSheet")
	switch location["rangeDefinition"] {
	case "specifyRange":
		if property.ExpressionMarker(location["headerRow"]) {
			return 1, expressionReason
		}
		if row := whole(location["headerRow"]); row >= 1 {
			return row, ""
		}
	case "specifyRangeA1":
		if property.ExpressionMarker(location["range"]) {
			return 1, expressionReason
		}
		if requested, _ := location["range"].(string); strings.TrimSpace(requested) != "" {
			return sheetsa1.StartRow(sheetsa1.Region(requested)), ""
		}
	}
	return 1, ""
}

// headings is what reading a tab's header row came to. Reason, when set, says
// what to choose first or what Google refused; RowEmpty says the row was read
// and holds no names, which is a different thing from not having been able to
// read it.
type headings struct {
	Names    []string
	Reason   string
	RowEmpty bool
}

// sheetHeadings reads the column names of the tab a scope names. A reason, with
// no error, is something the user can act on.
func sheetHeadings(ctx context.Context, google googleReader, scope Scope) (headings, error) {
	documentID, err := spreadsheetIDOf(scope.Dependencies[googleSheetsDocumentDependency])
	if err != nil {
		return headings{}, err
	}
	sheet := strings.TrimSpace(scope.Dependencies[googleSheetsSheetDependency])
	if documentID == "" || sheet == "" {
		return headings{Reason: "choose a document and a sheet first"}, nil
	}
	row, reason := headerRowOf(scope.Dependencies[googleSheetsOptionsDependency])
	if reason != "" {
		return headings{Reason: reason}, nil
	}
	tabs, reason, err := spreadsheetTabs(ctx, google, scope, documentID)
	if err != nil {
		return headings{}, err
	}
	if reason != "" {
		return headings{Reason: reason}, nil
	}
	tab, found := tabNamed(tabs, sheet)
	if !found {
		return headings{Reason: "that sheet is not in the document"}, nil
	}

	query := url.Values{"valueRenderOption": []string{"FORMATTED_VALUE"}}
	rangeA1 := sheetsa1.Quote(tab.title) + "!" + strconv.Itoa(row) + ":" + strconv.Itoa(row)
	body, status, err := googleGet(ctx, google, scope,
		googleSheetsBase+"/spreadsheets/"+url.PathEscape(documentID)+"/values/"+url.PathEscape(rangeA1), query)
	if err != nil {
		return headings{}, err
	}
	if reason, err := googleRefused(scope, "Google Sheets", "that sheet", googleSheetsBase+"/spreadsheets", status, body); err != nil || reason != "" {
		return headings{Reason: reason + "."}, err
	}
	var payload struct {
		Values [][]any `json:"values"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return headings{}, fmt.Errorf("Google's header row was not JSON")
	}
	result := headings{}
	seen := map[string]bool{}
	if len(payload.Values) > 0 {
		for _, cell := range payload.Values[0] {
			name := headingText(cell)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			result.Names = append(result.Names, name)
		}
	}
	if len(result.Names) == 0 {
		result.RowEmpty = true
		result.Reason = fmt.Sprintf("row %d of this sheet is empty, so there are no column names yet.", row)
	}
	return result, nil
}

// googleSheetsColumns answers the columns mapper: the header row becomes the
// column list, and Update also offers the row number as a column to match on.
func googleSheetsColumns(google googleReader) SchemaLoader {
	return func(ctx context.Context, scope Scope) (property.MapperSchema, error) {
		read, err := sheetHeadings(ctx, google, scope)
		if err != nil {
			return property.MapperSchema{}, err
		}
		schema := property.MapperSchema{Reason: read.Reason}
		seen := map[string]bool{}
		for _, name := range read.Names {
			seen[name] = true
			schema.Fields = append(schema.Fields, property.MapperField{
				ID: name, DisplayName: name, Type: "string", CanBeUsedToMatch: true,
			})
		}
		if read.RowEmpty {
			schema.Reason += " Map the columns automatically and the first rows written will create them."
		}
		if strings.TrimSpace(scope.Dependencies[googleSheetsOperationDependency]) == "update" && !seen["row_number"] {
			schema.Fields = append(schema.Fields, property.MapperField{
				ID: "row_number", DisplayName: "row_number", Type: "number", ReadOnly: true, CanBeUsedToMatch: true,
			})
		}
		return schema, nil
	}
}

// googleSheetsHeadings answers a setting that picks among the column names, such
// as the trigger's Columns to Watch.
func googleSheetsHeadings(google googleReader) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		read, err := sheetHeadings(ctx, google, scope)
		if err != nil {
			return Result{}, err
		}
		options := make([]Option, 0, len(read.Names))
		for _, name := range read.Names {
			options = append(options, Option{Label: name, Value: name})
		}
		return Result{Options: options, Reason: read.Reason}, nil
	}
}
