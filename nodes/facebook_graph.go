package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Facebook Graph API node: one generic Graph request per item, under
// n8n's own parameter names so that an imported workflow runs unchanged.
//
// The request goes to one of the two hosts Meta serves the Graph API from and
// nowhere else. The node and the edge become escaped path segments, never a
// URL, so no parameter can move the request, or the token on it, to another
// host; and a `.` or `..` segment is refused rather than sent, because a
// dot-segment would address a path other than the one the parameters name.

const (
	FacebookGraphAPIExecutorID = "core.facebookGraphApi"
	FacebookGraphAPINodeType   = "kilasflow.facebookGraphApi"
	// FacebookGraphAPICredentialType is n8n's own name for the access token
	// credential, so an imported node asks for the credential it was written
	// against.
	FacebookGraphAPICredentialType = "facebookGraphApi"

	facebookGraphDefaultHost = "graph.facebook.com"
	facebookGraphVideoHost   = "graph-video.facebook.com"
	// facebookGraphTokenParameter is the query parameter the Graph API reads a
	// token from, and the one the credential is placed in.
	facebookGraphTokenParameter = "access_token"
	// facebookGraphMaxUpload bounds a file sent from an item's binary data.
	// The upload is built in memory, and a non-resumable Graph upload larger
	// than this would not finish inside the egress policy's timeout anyway.
	facebookGraphMaxUpload = 100 << 20
	// facebookGraphDefaultFormField is the multipart field a file goes in when
	// the binary property names no field of its own, as n8n sends it.
	facebookGraphDefaultFormField = "file"
)

// FacebookGraphHosts are the hosts the node calls: the Graph API, and the host
// Meta serves video uploads from.
var FacebookGraphHosts = []string{facebookGraphDefaultHost, facebookGraphVideoHost}

// FacebookGraphMethods are the HTTP methods the node sends.
var FacebookGraphMethods = []string{http.MethodGet, http.MethodPost, http.MethodDelete}

// facebookGraphVersion is the shape of a Graph API version: v22.0.
var facebookGraphVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+$`)

func facebookGraphAPINode() node.Definition {
	post := []node.VisibilityCondition{{Key: "httpRequestMethod", Equals: http.MethodPost}}
	return node.Definition{
		Type:        FacebookGraphAPINodeType,
		Version:     workflow.V(1),
		DisplayName: "Facebook Graph API",
		Description: "Calls Meta's Graph API for each item: reads or deletes a node or one of its edges, or posts to it with query parameters and, optionally, a file from the item's binary data. Answers with the API's JSON.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "facebookGraph"},
		IconLight:   facebookGraphArtwork(),
		IconColor:   "#1877f2",
		Subtitle:    "{{ $parameter.httpRequestMethod }} {{ $parameter.node }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: FacebookGraphAPICredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "hostUrl", Label: "Host URL", Kind: node.PropertyOptions, Default: facebookGraphDefaultHost, Required: true,
				Options: []node.PropertyOption{
					{Label: "Default", Value: facebookGraphDefaultHost},
					{Label: "Video Uploads", Value: facebookGraphVideoHost},
				},
				Description: "Every request goes to graph.facebook.com except a video upload, which goes to graph-video.facebook.com.",
			},
			{
				Key: "httpRequestMethod", Label: "HTTP Request Method", Kind: node.PropertyOptions, Default: http.MethodGet, Required: true,
				Options: []node.PropertyOption{
					{Label: "GET", Value: http.MethodGet},
					{Label: "POST", Value: http.MethodPost},
					{Label: "DELETE", Value: http.MethodDelete},
				},
			},
			{
				Key: "graphApiVersion", Label: "Graph API Version", Kind: node.PropertyString, Default: "",
				Description: "A version such as v22.0. Empty sends no version, and Meta answers with the oldest version the app may still call.",
			},
			{
				Key: "node", Label: "Node", Kind: node.PropertyString, Required: true,
				Description: "What to call, by ID or by path: me, a page or post ID, or 1234/comments. Each part between slashes is sent as one escaped path segment.",
			},
			{
				Key: "edge", Label: "Edge", Kind: node.PropertyString,
				Description: "One collection of the node, such as photos, comments or feed. Sent as a single path segment after the node.",
			},
			{
				Key: "sendBinaryData", Label: "Send Binary File", Kind: node.PropertyBoolean, Default: false, VisibleWhen: post,
				Description: "Upload a file from the item's binary data as multipart form data. A page's photos and videos edges take uploads; Instagram's media edge takes image_url or video_url as a query parameter instead.",
			},
			{
				Key: "binaryPropertyName", Label: "Input Binary Field", Kind: node.PropertyString, Default: "data",
				VisibleWhen: []node.VisibilityCondition{{Key: "sendBinaryData", Equals: true}},
				Description: "The item's binary field holding the file. It is sent as the form field file; write source:data to send the data field under the form field source.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "fields", Label: "Fields", Kind: node.PropertyFixedCollection,
						TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add field"},
						Description: "The fields to return, sent as the comma-separated fields query parameter.",
						Groups: []node.PropertyGroup{{
							Key: "field", Label: "Field",
							Fields: []node.PropertyDefinition{{Key: "name", Label: "Name", Kind: node.PropertyString}},
						}},
					},
					{
						Key: "queryParameters", Label: "Query Parameters", Kind: node.PropertyFixedCollection,
						TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add parameter"},
						Description: "Sent in the query string, after the fields; a parameter of the same name replaces one set before it.",
						Groups: []node.PropertyGroup{{
							Key: "parameter", Label: "Parameter",
							Fields: []node.PropertyDefinition{
								{Key: "name", Label: "Name", Kind: node.PropertyString},
								{Key: "value", Label: "Value", Kind: node.PropertyString},
							},
						}},
					},
					{
						Key: "queryParametersJson", Label: "Query Parameters JSON", Kind: node.PropertyJSON, Default: "{}",
						Description: "More query parameters as one JSON object, applied last. A value that is an object or a list is sent as its JSON text.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     FacebookGraphAPIExecutorID,
		Validate:       validateFacebookGraphAPI,
	}
}

// facebookGraphArtwork is the node's own mark, in the stroke idiom of the
// editor's glyphs: three objects joined by edges, which is what the Graph API
// models. Served by the icon route, as the email nodes' marks are, because
// the shipped network glyph is the API endpoint node's.
func facebookGraphArtwork() *node.IconAsset {
	return &node.IconAsset{
		MediaType: node.IconSVG,
		Bytes: []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="6" cy="6" r="3"/><circle cx="18" cy="6" r="3"/><circle cx="12" cy="18" r="3"/>` +
			`<path d="M9 6h6"/><path d="m7.4 8.7 3.2 6.6"/><path d="m16.6 8.7-3.2 6.6"/></svg>`),
	}
}

// FacebookGraphSendsHost reports whether the node calls a host.
func FacebookGraphSendsHost(host string) bool {
	for _, known := range FacebookGraphHosts {
		if host == known {
			return true
		}
	}
	return false
}

// FacebookGraphSendsMethod reports whether the node sends an HTTP method.
func FacebookGraphSendsMethod(method string) bool {
	for _, known := range FacebookGraphMethods {
		if method == known {
			return true
		}
	}
	return false
}

// validateFacebookGraphAPI refuses a literal host or method the node does not
// send. An expression is judged per item when the node runs.
func validateFacebookGraphAPI(n workflow.Node) error {
	if host, literal := n.Parameters["hostUrl"].(string); literal && host != "" && !FacebookGraphSendsHost(host) {
		return fmt.Errorf("the Facebook Graph API node calls graph.facebook.com or graph-video.facebook.com, not %q", host)
	}
	if method, literal := n.Parameters["httpRequestMethod"].(string); literal && method != "" && !FacebookGraphSendsMethod(method) {
		return fmt.Errorf("the Facebook Graph API node sends GET, POST or DELETE, not %q", method)
	}
	if version, literal := n.Parameters["graphApiVersion"].(string); literal && version != "" && !facebookGraphVersion.MatchString(version) {
		return fmt.Errorf("the Facebook Graph API version %q is not a version such as v22.0", version)
	}
	return nil
}

// FacebookGraphAPIExecutor runs the Facebook Graph API node.
type FacebookGraphAPIExecutor struct {
	policy safehttp.Policy
	client *http.Client
	// roots maps each Graph host to the address requests for it go to. It is
	// https://<host> outside tests.
	roots map[string]string
}

// NewFacebookGraphAPIExecutor builds the node's executor over the egress
// policy.
func NewFacebookGraphAPIExecutor(policy safehttp.Policy) *FacebookGraphAPIExecutor {
	roots := make(map[string]string, len(FacebookGraphHosts))
	for _, host := range FacebookGraphHosts {
		roots[host] = "https://" + host
	}
	return NewFacebookGraphAPIExecutorAt(policy, roots)
}

// NewFacebookGraphAPIExecutorAt builds the executor with each Graph host
// answered at another address: a test's stand-ins. A host the map leaves out
// cannot be called.
func NewFacebookGraphAPIExecutorAt(policy safehttp.Policy, roots map[string]string) *FacebookGraphAPIExecutor {
	copied := make(map[string]string, len(roots))
	for host, root := range roots {
		copied[host] = strings.TrimSuffix(root, "/")
	}
	return &FacebookGraphAPIExecutor{policy: policy, client: safehttp.NewClient(policy), roots: copied}
}

func (executor *FacebookGraphAPIExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		answer, err := executor.call(ctx, resolved, item, request)
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: answer}}, nil
	})
}

// facebookGraphCall is one item's request, read from its resolved parameters.
type facebookGraphCall struct {
	host, method, path string
	query              url.Values
	upload             *facebookGraphUpload
}

// facebookGraphUpload is a file sent from the item's binary data.
type facebookGraphUpload struct {
	field, property string
}

func (executor *FacebookGraphAPIExecutor) call(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) (map[string]any, error) {
	call, err := readFacebookGraphCall(ir)
	if err != nil {
		return nil, err
	}
	root, known := executor.roots[call.host]
	if !known {
		return nil, fmt.Errorf("node %q: the Facebook Graph API node calls graph.facebook.com or graph-video.facebook.com, not %q", ir.Name, call.host)
	}
	target, err := url.Parse(root + call.path)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Graph API address could not be built from the node and edge", ir.Name)
	}
	target.RawQuery = call.query.Encode()
	if err := executor.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}

	var body io.Reader
	contentType := ""
	if call.upload != nil {
		payload, formType, err := facebookGraphMultipart(ir, item, request, *call.upload)
		if err != nil {
			return nil, err
		}
		body, contentType = bytes.NewReader(payload), formType
	}
	httpRequest, err := http.NewRequestWithContext(ctx, call.method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Graph API request could not be built", ir.Name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	if contentType != "" {
		httpRequest.Header.Set("Content-Type", contentType)
	}
	if err := request.AuthenticateAs(ctx, ir, FacebookGraphAPICredentialType, httpRequest); err != nil {
		return nil, err
	}
	// A token the workflow sets itself, as a query parameter, is sent in
	// place of the credential's, as n8n sends it: it is how a workflow posts
	// as a page with the page token an earlier call returned.
	tokens := []string{httpRequest.URL.Query().Get(facebookGraphTokenParameter)}
	if own := call.query.Get(facebookGraphTokenParameter); own != "" {
		query := httpRequest.URL.Query()
		query.Set(facebookGraphTokenParameter, own)
		httpRequest.URL.RawQuery = query.Encode()
		tokens = append(tokens, own)
	}
	failure := facebookGraphFailure{ir: ir, request: request, method: call.method, path: call.path, tokens: tokens}

	response, err := executor.client.Do(httpRequest)
	if err != nil {
		return nil, failure.wrap(fmt.Errorf("node %q: the Graph API could not be reached: %w", ir.Name, safehttp.RedactError(err)))
	}
	contents, truncated, err := executor.policy.ReadBody(response.Body)
	_ = response.Body.Close()
	if err != nil {
		return nil, failure.wrap(fmt.Errorf("node %q: read the Graph API answer: %w", ir.Name, err))
	}
	if truncated {
		return nil, fmt.Errorf("node %q: the Graph API answer exceeds the configured size limit", ir.Name)
	}
	return failure.answer(response.StatusCode, contents)
}

// readFacebookGraphCall reads the request an item's resolved parameters
// describe, refusing what the node does not send before anything is sent.
func readFacebookGraphCall(ir workflow.IRNode) (facebookGraphCall, error) {
	parameters := ir.Parameters
	call := facebookGraphCall{
		host:   strings.TrimSpace(textValue(parameters["hostUrl"], facebookGraphDefaultHost)),
		method: strings.ToUpper(strings.TrimSpace(textValue(parameters["httpRequestMethod"], http.MethodGet))),
	}
	if !FacebookGraphSendsHost(call.host) {
		return call, fmt.Errorf("node %q: the Facebook Graph API node calls graph.facebook.com or graph-video.facebook.com, not %q", ir.Name, call.host)
	}
	if !FacebookGraphSendsMethod(call.method) {
		return call, fmt.Errorf("node %q: the Facebook Graph API node sends GET, POST or DELETE, not %q", ir.Name, call.method)
	}
	path, err := facebookGraphPath(ir, parameters)
	if err != nil {
		return call, err
	}
	call.path = path
	if call.query, err = facebookGraphQuery(ir, mapValue(parameters["options"])); err != nil {
		return call, err
	}
	if call.method == http.MethodPost && boolValue(parameters["sendBinaryData"]) {
		upload := facebookGraphUpload{field: facebookGraphDefaultFormField, property: "data"}
		spec := strings.TrimSpace(textValue(parameters["binaryPropertyName"], "data"))
		if field, property, named := strings.Cut(spec, ":"); named {
			upload.field, upload.property = strings.TrimSpace(field), strings.TrimSpace(property)
		} else {
			upload.property = spec
		}
		if upload.field == "" || upload.property == "" {
			return call, fmt.Errorf("node %q: the input binary field %q names no form field or no binary field; write data, or field:data", ir.Name, spec)
		}
		call.upload = &upload
	}
	return call, nil
}

// facebookGraphPath builds /<version>/<node...>/<edge>.
//
// The node is split at its slashes, so 1234/comments is two segments, and
// each part is sent escaped. A part already written with percent escapes is
// read as written first, as version 1 of n8n's node does, so it is not
// escaped twice. The edge is one segment.
func facebookGraphPath(ir workflow.IRNode, parameters map[string]any) (string, error) {
	var builder strings.Builder
	version := strings.TrimSpace(textValue(parameters["graphApiVersion"], ""))
	if version != "" {
		if !facebookGraphVersion.MatchString(version) {
			return "", fmt.Errorf("node %q: the Graph API version %q is not a version such as v22.0", ir.Name, version)
		}
		builder.WriteString("/" + version)
	}
	graphNode := strings.TrimSpace(textValue(parameters["node"], ""))
	if graphNode == "" {
		return "", fmt.Errorf("node %q: the step names no Graph API node; set Node to an ID or to me", ir.Name)
	}
	for _, part := range strings.Split(graphNode, "/") {
		segment, err := facebookGraphSegment(ir, "node", part)
		if err != nil {
			return "", err
		}
		builder.WriteString("/" + segment)
	}
	if edge := strings.TrimSpace(textValue(parameters["edge"], "")); edge != "" {
		segment, err := facebookGraphSegment(ir, "edge", edge)
		if err != nil {
			return "", err
		}
		builder.WriteString("/" + segment)
	}
	return builder.String(), nil
}

// facebookGraphSegment escapes one path segment, refusing a dot-segment.
func facebookGraphSegment(ir workflow.IRNode, what, part string) (string, error) {
	decoded, err := url.PathUnescape(part)
	if err != nil {
		// Not an escape sequence after all: a literal percent sign.
		decoded = part
	}
	if decoded == "." || decoded == ".." {
		return "", fmt.Errorf("node %q: the %s %q holds a %q path segment, which would address another path than the one written", ir.Name, what, part, decoded)
	}
	return url.PathEscape(decoded), nil
}

// facebookGraphQuery gathers the query parameters: the fields, then each
// listed parameter, then the JSON object, a later one replacing an earlier one
// of the same name.
func facebookGraphQuery(ir workflow.IRNode, options map[string]any) (url.Values, error) {
	query := url.Values{}
	fields := make([]string, 0)
	for _, entry := range collectionEntries(options["fields"], "field") {
		if name := strings.TrimSpace(textValue(entry["name"], "")); name != "" {
			fields = append(fields, name)
		}
	}
	if len(fields) > 0 {
		query.Set("fields", strings.Join(fields, ","))
	}
	for _, entry := range collectionEntries(options["queryParameters"], "parameter") {
		name := strings.TrimSpace(textValue(entry["name"], ""))
		if name == "" {
			continue
		}
		query.Set(name, textValue(entry["value"], ""))
	}
	raw, present := options["queryParametersJson"]
	if !present {
		return query, nil
	}
	decoded, err := jsonParameter(raw)
	if err != nil {
		return nil, fmt.Errorf("node %q: Query Parameters JSON is not valid JSON: %w", ir.Name, err)
	}
	if decoded == nil {
		return query, nil
	}
	object, isObject := decoded.(map[string]any)
	if !isObject {
		return nil, fmt.Errorf("node %q: Query Parameters JSON must be one JSON object of names and values", ir.Name)
	}
	names := make([]string, 0, len(object))
	for name := range object {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		query.Set(name, facebookGraphQueryValue(object[name]))
	}
	return query, nil
}

// facebookGraphQueryValue writes a JSON value as a query parameter: text as
// it is, a number or a boolean as JSON writes it, and an object or a list as
// its JSON text, which is how the Graph API reads a structured parameter.
func facebookGraphQueryValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	}
}

// facebookGraphMultipart encodes the item's file as multipart form data, under
// its own file name and media type.
func facebookGraphMultipart(ir workflow.IRNode, item workflow.Item, request engine.Request, upload facebookGraphUpload) ([]byte, string, error) {
	reference, found := item.Binary[upload.property]
	if !found {
		return nil, "", fmt.Errorf("node %q: the item has no binary field %q to send; name the field that holds the file in Input Binary Field", ir.Name, upload.property)
	}
	if request.Binaries == nil {
		return nil, "", fmt.Errorf("node %q: sends binary field %q, but this run has no binary store", ir.Name, upload.property)
	}
	stored, resolved, err := request.Binaries.Get(reference.ID)
	if err != nil {
		return nil, "", fmt.Errorf("node %q: read binary field %q: %w", ir.Name, upload.property, err)
	}
	contents, err := io.ReadAll(io.LimitReader(stored, facebookGraphMaxUpload+1))
	_ = stored.Close()
	if err != nil {
		return nil, "", fmt.Errorf("node %q: read binary field %q: %w", ir.Name, upload.property, err)
	}
	if len(contents) > facebookGraphMaxUpload {
		return nil, "", fmt.Errorf("node %q: binary field %q is larger than the %d MiB this node uploads", ir.Name, upload.property, facebookGraphMaxUpload>>20)
	}
	fileName := firstNonEmpty(reference.FileName, resolved.FileName, upload.property)
	mediaType := firstNonEmpty(reference.MediaType, resolved.MediaType, "application/octet-stream")

	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
		facebookGraphQuoted(upload.field), facebookGraphQuoted(fileName)))
	header.Set("Content-Type", mediaType)
	part, err := writer.CreatePart(header)
	if err == nil {
		_, err = part.Write(contents)
	}
	if err == nil {
		err = writer.Close()
	}
	if err != nil {
		return nil, "", fmt.Errorf("node %q: build the upload of binary field %q: %w", ir.Name, upload.property, err)
	}
	return payload.Bytes(), writer.FormDataContentType(), nil
}

// facebookGraphQuoted escapes a value for a quoted Content-Disposition
// parameter.
var facebookGraphQuoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "").Replace

// facebookGraphFailure turns a Graph answer into the item's JSON or its
// failure, keeping every token the request carried out of the text.
type facebookGraphFailure struct {
	ir           workflow.IRNode
	request      engine.Request
	method, path string
	tokens       []string
}

// clean scrubs a text of the node's secrets and of the tokens sent.
func (failure facebookGraphFailure) clean(text string) string {
	text = failure.request.Scrub(text)
	for _, token := range failure.tokens {
		if token != "" {
			text = strings.ReplaceAll(text, token, "**hidden**")
		}
	}
	return text
}

// wrap keeps a transport failure's cause, for errors.Is, with its text
// scrubbed.
func (failure facebookGraphFailure) wrap(err error) error {
	return &facebookGraphScrubbed{text: failure.clean(err.Error()), cause: err}
}

type facebookGraphScrubbed struct {
	text  string
	cause error
}

func (err *facebookGraphScrubbed) Error() string { return err.text }
func (err *facebookGraphScrubbed) Unwrap() error { return err.cause }

func (failure facebookGraphFailure) answer(status int, contents []byte) (map[string]any, error) {
	trimmed := bytes.TrimSpace(contents)
	var decoded any
	parsed := len(trimmed) > 0 && json.Unmarshal(trimmed, &decoded) == nil
	object, isObject := decoded.(map[string]any)
	graphError, hasError := object["error"].(map[string]any)
	if status < 200 || status >= 300 || hasError {
		return nil, failure.graphError(status, graphError, trimmed, parsed)
	}
	switch {
	case len(trimmed) == 0:
		return map[string]any{}, nil
	case !parsed:
		return nil, fmt.Errorf("node %q: the Graph API answered %d with a body that is not JSON", failure.ir.Name, status)
	case isObject:
		return object, nil
	default:
		// An answer that is not an object, such as a bare true, is kept
		// under data so the item is still an object.
		return map[string]any{"data": decoded}, nil
	}
}

// graphError describes a refused call with the Graph API's own explanation.
func (failure facebookGraphFailure) graphError(status int, graphError map[string]any, raw []byte, parsed bool) error {
	text := fmt.Sprintf("node %q: the Graph API answered %d to %s %s", failure.ir.Name, status, failure.method, failure.clean(failure.path))
	fields := map[string]any{"httpCode": strconv.Itoa(status)}
	if graphError != nil {
		message := strings.TrimSpace(failure.clean(textValue(graphError["message"], "")))
		if message != "" {
			text += ": " + message
		}
		details := make([]string, 0, 4)
		for _, key := range []string{"type", "code", "error_subcode", "fbtrace_id"} {
			value, present := graphError[key]
			if !present || value == nil {
				continue
			}
			cleaned := failure.clean(textValue(value, ""))
			details = append(details, key+" "+cleaned)
			fields[key] = cleaned
		}
		for _, key := range []string{"error_user_title", "error_user_msg"} {
			if value := strings.TrimSpace(failure.clean(textValue(graphError[key], ""))); value != "" {
				fields[key] = value
			}
		}
		if len(details) > 0 {
			text += " (" + strings.Join(details, ", ") + ")"
		}
	} else if len(raw) > 0 {
		detail := failure.clean(string(raw))
		if len(detail) > 300 {
			detail = detail[:300] + "…"
		}
		if !parsed {
			detail = strings.Join(strings.Fields(detail), " ")
		}
		text += ": " + detail
	}
	return &FacebookGraphError{text: text, fields: fields}
}

// FacebookGraphError is a call the Graph API refused. Its item fields carry
// the status as httpCode, as the HTTP Request node's do, and Graph's error
// type, code, subcode and trace ID, so a flow under Continue on fail can
// branch on them.
type FacebookGraphError struct {
	text   string
	fields map[string]any
}

func (err *FacebookGraphError) Error() string { return err.text }

// ItemErrorFields is what an error item carries beside the message.
func (err *FacebookGraphError) ItemErrorFields() map[string]any {
	copied := make(map[string]any, len(err.fields))
	for key, value := range err.fields {
		copied[key] = value
	}
	return copied
}
