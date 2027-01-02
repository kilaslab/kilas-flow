package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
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
	// facebookGraphMaxUpload bounds a file sent from an item's binary data in
	// one request. The file is streamed from the binary store, not held in
	// memory, so the bound is about time: the whole request has to finish
	// inside the egress policy's timeout, 30 seconds by default, and 25 MiB
	// in 30 seconds already asks for an uplink of about 7 Mbit/s. It is well
	// above what Graph takes as a photo, and a video larger than this is what
	// Meta's resumable upload is for, which n8n's node does not send either.
	facebookGraphMaxUpload = 25 << 20
	// facebookGraphDefaultFormField is the multipart field a file goes in when
	// the binary property names no field of its own, as n8n sends it.
	facebookGraphDefaultFormField = "file"
	// FacebookGraphLiteralPercentParameter is a parameter the editor never
	// shows: whether a % in the node or the edge is a literal percent sign,
	// sent as %25, as version 1.1 of n8n's node sends it, or the start of a
	// %XX escape that is decoded first, as version 1 does. Absent means
	// literal, n8n's current behaviour, which is what a node made here gets;
	// the importer writes false for a node from n8n's version 1, so a
	// migrated path keeps addressing what it did there.
	FacebookGraphLiteralPercentParameter = "literalPercent"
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
					{Label: "Video uploads", Value: facebookGraphVideoHost},
				},
				Description: "Every request goes to graph.facebook.com except a video upload, which goes to graph-video.facebook.com.",
			},
			{
				Key: "httpRequestMethod", Label: "HTTP Request method", Kind: node.PropertyOptions, Default: http.MethodGet, Required: true,
				Options: []node.PropertyOption{
					{Label: "GET", Value: http.MethodGet},
					{Label: "POST", Value: http.MethodPost},
					{Label: "DELETE", Value: http.MethodDelete},
				},
			},
			{
				Key: "graphApiVersion", Label: "Graph API version", Kind: node.PropertyString, Default: "",
				Description: "A version such as v22.0. Empty sends no version, and Meta answers with the app's default API version, the one set in its App Dashboard.",
			},
			{
				Key: "node", Label: "Node", Kind: node.PropertyString, Default: "",
				Description: "What to call, by ID or by path: me, a page or post ID, or 1234/comments. Each part between slashes is sent as one escaped path segment, a % included. Empty calls the API's root, as a batch request does.",
			},
			{
				Key: "edge", Label: "Edge", Kind: node.PropertyString,
				Description: "One collection of the node, such as photos, comments or feed. Sent as a single path segment after the node.",
			},
			{
				Key: "sendBinaryData", Label: "Send binary file", Kind: node.PropertyBoolean, Default: false, VisibleWhen: post,
				Description: "Upload a file from the item's binary data as multipart form data. A page's photos and videos edges take uploads; Instagram's media edge takes image_url or video_url as a query parameter instead.",
			},
			{
				Key: "binaryPropertyName", Label: "Input binary field", Kind: node.PropertyString, Default: "data",
				VisibleWhen: []node.VisibilityCondition{{Key: "sendBinaryData", Equals: true}},
				Description: "The item's binary field holding the file. It is sent as the form field file; write source:data to send the data field under the form field source.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "fields", Label: "Fields", Kind: node.PropertyFixedCollection,
						TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add field"},
						VisibleWhen: []node.VisibilityCondition{{Key: "httpRequestMethod", Equals: http.MethodGet}},
						Description: "The fields to return, sent as the comma-separated fields query parameter. GET only; a POST or DELETE sends none.",
						Groups: []node.PropertyGroup{{
							Key: "field", Label: "Field",
							Fields: []node.PropertyDefinition{{Key: "name", Label: "Name", Kind: node.PropertyString}},
						}},
					},
					{
						Key: "queryParameters", Label: "Query parameters", Kind: node.PropertyFixedCollection,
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
						Key: "queryParametersJson", Label: "Query parameters JSON", Kind: node.PropertyJSON, Default: "{}",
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
//
// The WhatsApp node uploads media through the same streamed form, so the
// parts a Graph upload needs beyond the file are named here rather than in
// either node.
type facebookGraphUpload struct {
	field, property string
	// fileName names the file in the form when set; otherwise the binary
	// reference's own name is used.
	fileName string
	// fields are text parts written before the file, given the media type
	// the file is sent as. Nil writes none.
	fields func(mediaType string) [][2]string
	// tooLargeHint ends the refusal of a file over the upload limit.
	tooLargeHint string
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

	var upload facebookGraphUploadBody
	if call.upload != nil {
		upload, err = facebookGraphMultipart(ir, item, request, *call.upload)
		if err != nil {
			return nil, err
		}
		defer func() { _ = upload.source.Close() }()
	}
	httpRequest, err := http.NewRequestWithContext(ctx, call.method, target.String(), upload.body)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Graph API request could not be built", ir.Name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	if upload.body != nil {
		// The length is known before anything is read, so the upload goes with
		// a Content-Length rather than chunked, which is what Graph expects of
		// a form post.
		httpRequest.ContentLength = upload.length
		httpRequest.Header.Set("Content-Type", upload.contentType)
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

	response, err := awaiting.Do(executor.client, httpRequest)
	if err != nil {
		return nil, failure.wrap(fmt.Errorf("node %q: the Graph API could not be reached: %w", ir.Name, safehttp.RedactError(err)))
	}
	contents, truncated, err := executor.policy.ReadResponse(response)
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
	if call.query, err = facebookGraphQuery(ir, mapValue(parameters["options"]), call.method == http.MethodGet); err != nil {
		return call, err
	}
	if call.method == http.MethodPost && boolValue(parameters["sendBinaryData"]) {
		upload := facebookGraphUpload{field: facebookGraphDefaultFormField, property: "data", tooLargeHint: "a larger video needs Meta's resumable upload"}
		spec, err := fileField(parameters, "binaryPropertyName")
		if err != nil {
			return call, fmt.Errorf("node %q: %w", ir.Name, err)
		}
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
// each part is sent escaped. A % is a literal percent sign, sent as %25, as
// version 1.1 of n8n's node sends it; a node imported from version 1 carries
// literalPercent false, and a part written with %XX escapes is then read as
// written first, as that version does, so it is not escaped twice. The edge
// is one segment.
//
// An empty node is the API's root, / or /v22.0/, as n8n builds it: what a
// batch request posts to.
func facebookGraphPath(ir workflow.IRNode, parameters map[string]any) (string, error) {
	var builder strings.Builder
	version := strings.TrimSpace(textValue(parameters["graphApiVersion"], ""))
	if version != "" {
		if !facebookGraphVersion.MatchString(version) {
			return "", fmt.Errorf("node %q: the Graph API version %q is not a version such as v22.0", ir.Name, version)
		}
		builder.WriteString("/" + version)
	}
	// Only a stored false decodes, as only a stored false exports as
	// version 1.
	literal := true
	if value, isBool := parameters[FacebookGraphLiteralPercentParameter].(bool); isBool {
		literal = value
	}
	graphNode := strings.TrimSpace(textValue(parameters["node"], ""))
	for _, part := range strings.Split(graphNode, "/") {
		segment, err := facebookGraphSegment(ir, "node", part, literal)
		if err != nil {
			return "", err
		}
		builder.WriteString("/" + segment)
	}
	if edge := strings.TrimSpace(textValue(parameters["edge"], "")); edge != "" {
		segment, err := facebookGraphSegment(ir, "edge", edge, literal)
		if err != nil {
			return "", err
		}
		builder.WriteString("/" + segment)
	}
	return builder.String(), nil
}

// facebookGraphSegment escapes one path segment, refusing a dot-segment.
// With literal false a %XX escape in it is decoded first.
func facebookGraphSegment(ir workflow.IRNode, what, part string, literal bool) (string, error) {
	decoded := part
	if !literal {
		if unescaped, err := url.PathUnescape(part); err == nil {
			decoded = unescaped
		}
		// Otherwise not an escape sequence after all: a literal percent sign.
	}
	if decoded == "." || decoded == ".." {
		return "", fmt.Errorf("node %q: the %s %q holds a %q path segment, which would address another path than the one written", ir.Name, what, part, decoded)
	}
	return url.PathEscape(decoded), nil
}

// facebookGraphQuery gathers the query parameters: the fields, for a GET,
// then each listed parameter, then the JSON object, a later one replacing an
// earlier one of the same name.
//
// The fields option is n8n's for GET alone, where its editor shows it; a
// POST or DELETE that still holds one sends none, so a node whose method was
// changed does not carry a stale list along.
func facebookGraphQuery(ir workflow.IRNode, options map[string]any, get bool) (url.Values, error) {
	query := url.Values{}
	fields := make([]string, 0)
	if get {
		for _, entry := range collectionEntries(options["fields"], "field") {
			if name := strings.TrimSpace(textValue(entry["name"], "")); name != "" {
				fields = append(fields, name)
			}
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
		return nil, fmt.Errorf("node %q: Query parameters JSON is not valid JSON: %w", ir.Name, err)
	}
	if decoded == nil {
		return query, nil
	}
	object, isObject := decoded.(map[string]any)
	if !isObject {
		return nil, fmt.Errorf("node %q: Query parameters JSON must be one JSON object of names and values", ir.Name)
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
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at)
		}
		encoded, err := jsonText(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return encoded
	}
}

// facebookGraphUploadBody is a multipart form streamed from the binary store:
// the part's header, the file and the closing boundary, read in turn.
type facebookGraphUploadBody struct {
	body        io.Reader
	length      int64
	contentType string
	source      io.Closer
}

// facebookGraphMultipart encodes the item's file as multipart form data, under
// its own file name and media type.
//
// Its size is checked before a byte is read, and the file is streamed rather
// than held in memory: the form's head and tail are built here, and the file
// is read from the store between them as the request is sent. Only a store
// that knows no size for it has the file read first, and then only up to the
// limit.
func facebookGraphMultipart(ir workflow.IRNode, item workflow.Item, request engine.Request, upload facebookGraphUpload) (facebookGraphUploadBody, error) {
	reference, found := item.Binary[upload.property]
	if !found {
		return facebookGraphUploadBody{}, fmt.Errorf("node %q: the item has no binary field %q to send; name the field that holds the file in Input binary field", ir.Name, upload.property)
	}
	if request.Binaries == nil {
		return facebookGraphUploadBody{}, fmt.Errorf("node %q: sends binary field %q, but this run has no binary store", ir.Name, upload.property)
	}
	tooLarge := func(size int64) error {
		text := fmt.Sprintf("node %q: binary field %q is %d bytes, more than the %d MiB this node uploads in one request",
			ir.Name, upload.property, size, facebookGraphMaxUpload>>20)
		if upload.tooLargeHint != "" {
			text += "; " + upload.tooLargeHint
		}
		return errors.New(text)
	}
	if reference.Size > facebookGraphMaxUpload {
		return facebookGraphUploadBody{}, tooLarge(reference.Size)
	}
	stored, resolved, err := request.Binaries.Get(reference.ID)
	if err != nil {
		return facebookGraphUploadBody{}, fmt.Errorf("node %q: read binary field %q: %w", ir.Name, upload.property, err)
	}
	// The store's own size is the file's; the reference's is what an earlier
	// step said about it.
	size := resolved.Size
	if size <= 0 {
		size = reference.Size
	}
	if size > facebookGraphMaxUpload {
		_ = stored.Close()
		return facebookGraphUploadBody{}, tooLarge(size)
	}
	var file io.Reader
	if size > 0 {
		file = io.LimitReader(stored, size)
	} else {
		contents, err := io.ReadAll(io.LimitReader(stored, facebookGraphMaxUpload+1))
		if err != nil {
			_ = stored.Close()
			return facebookGraphUploadBody{}, fmt.Errorf("node %q: read binary field %q: %w", ir.Name, upload.property, err)
		}
		if len(contents) > facebookGraphMaxUpload {
			_ = stored.Close()
			return facebookGraphUploadBody{}, tooLarge(int64(len(contents)))
		}
		size, file = int64(len(contents)), bytes.NewReader(contents)
	}
	fileName := firstNonEmpty(strings.TrimSpace(upload.fileName), reference.FileName, resolved.FileName, upload.property)
	mediaType := firstNonEmpty(reference.MediaType, resolved.MediaType, "application/octet-stream")

	var frame bytes.Buffer
	writer := multipart.NewWriter(&frame)
	if upload.fields != nil {
		for _, field := range upload.fields(mediaType) {
			if err := writer.WriteField(field[0], field[1]); err != nil {
				_ = stored.Close()
				return facebookGraphUploadBody{}, fmt.Errorf("node %q: build the upload of binary field %q: %w", ir.Name, upload.property, err)
			}
		}
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
		facebookGraphQuoted(upload.field), facebookGraphQuoted(fileName)))
	header.Set("Content-Type", mediaType)
	if _, err := writer.CreatePart(header); err != nil {
		_ = stored.Close()
		return facebookGraphUploadBody{}, fmt.Errorf("node %q: build the upload of binary field %q: %w", ir.Name, upload.property, err)
	}
	head := append([]byte(nil), frame.Bytes()...)
	frame.Reset()
	if err := writer.Close(); err != nil {
		_ = stored.Close()
		return facebookGraphUploadBody{}, fmt.Errorf("node %q: build the upload of binary field %q: %w", ir.Name, upload.property, err)
	}
	tail := append([]byte(nil), frame.Bytes()...)
	return facebookGraphUploadBody{
		body:        io.MultiReader(bytes.NewReader(head), file, bytes.NewReader(tail)),
		length:      int64(len(head)) + size + int64(len(tail)),
		contentType: writer.FormDataContentType(),
		source:      stored,
	}, nil
}

// facebookGraphQuoted escapes a value for a quoted Content-Disposition
// parameter.
var facebookGraphQuoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "").Replace

// facebookGraphFailure turns a Graph answer into the item's JSON or its
// failure, keeping every token the request carried out of both.
type facebookGraphFailure struct {
	ir           workflow.IRNode
	request      engine.Request
	method, path string
	tokens       []string
	// action, when set, names the call in a refusal in place of its method
	// and path: the WhatsApp node's "sending a message".
	action string
}

// clean scrubs a text of the node's secrets and of the tokens sent, as
// written and as a query string escapes them.
func (failure facebookGraphFailure) clean(text string) string {
	text = failure.request.Scrub(text)
	for _, token := range failure.tokens {
		if token == "" {
			continue
		}
		text = strings.ReplaceAll(text, token, "**hidden**")
		if escaped := url.QueryEscape(token); escaped != token {
			text = strings.ReplaceAll(text, escaped, "**hidden**")
		}
	}
	return text
}

// cleanAnswer keeps the tokens out of a successful answer, which a workflow
// reads. A list's paging links are Graph's own URLs for the next and the
// previous page, and Graph writes the access_token the request carried into
// them: that parameter is taken out and the cursors are kept. Any token left
// anywhere else in a text is replaced, as in an error.
func (failure facebookGraphFailure) cleanAnswer(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cleaned := make(map[string]any, len(typed))
		for key, member := range typed {
			if paging, isObject := member.(map[string]any); isObject && key == "paging" {
				member = facebookGraphUntokenedPaging(paging)
			}
			cleaned[key] = failure.cleanAnswer(member)
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(typed))
		for index, member := range typed {
			cleaned[index] = failure.cleanAnswer(member)
		}
		return cleaned
	case string:
		return failure.clean(typed)
	default:
		return value
	}
}

// facebookGraphUntokenedPaging is a paging object with the access_token taken
// out of its next and previous links.
func facebookGraphUntokenedPaging(paging map[string]any) map[string]any {
	cleaned := make(map[string]any, len(paging))
	for key, value := range paging {
		if link, isText := value.(string); isText && (key == "next" || key == "previous") {
			value = facebookGraphWithoutToken(link)
		}
		cleaned[key] = value
	}
	return cleaned
}

// facebookGraphWithoutToken removes the access_token parameter from a link,
// keeping every other parameter as written and in its order.
func facebookGraphWithoutToken(link string) string {
	parsed, err := url.Parse(link)
	if err != nil || parsed.RawQuery == "" {
		return link
	}
	kept := make([]string, 0, strings.Count(parsed.RawQuery, "&")+1)
	for _, pair := range strings.Split(parsed.RawQuery, "&") {
		name, _, _ := strings.Cut(pair, "=")
		if unescaped, err := url.QueryUnescape(name); err == nil {
			name = unescaped
		}
		if name == facebookGraphTokenParameter {
			continue
		}
		kept = append(kept, pair)
	}
	parsed.RawQuery = strings.Join(kept, "&")
	return parsed.String()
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

// answer is the item a Graph answer makes, or the failure it is.
//
// A status outside 2xx fails the item. A 2xx is data whatever it holds, an
// error object included, as n8n returns it: a batch answer reports each
// call's own error inside a 200, and a flow reads it there.
func (failure facebookGraphFailure) answer(status int, contents []byte) (map[string]any, error) {
	trimmed := bytes.TrimSpace(contents)
	var decoded any
	parsed := len(trimmed) > 0 && json.Unmarshal(trimmed, &decoded) == nil
	object, isObject := decoded.(map[string]any)
	if status < 200 || status >= 300 {
		graphError, _ := object["error"].(map[string]any)
		return nil, failure.graphError(status, graphError, trimmed, parsed)
	}
	switch {
	case len(trimmed) == 0:
		return map[string]any{}, nil
	case !parsed:
		return nil, fmt.Errorf("node %q: the Graph API answered %d with a body that is not JSON", failure.ir.Name, status)
	case isObject:
		cleaned, _ := failure.cleanAnswer(object).(map[string]any)
		return cleaned, nil
	default:
		// An answer that is not an object, such as a bare true, is kept
		// under data so the item is still an object.
		return map[string]any{"data": failure.cleanAnswer(decoded)}, nil
	}
}

// graphError describes a refused call with the Graph API's own explanation.
func (failure facebookGraphFailure) graphError(status int, graphError map[string]any, raw []byte, parsed bool) error {
	text := fmt.Sprintf("node %q: the Graph API answered %d to %s %s", failure.ir.Name, status, failure.method, failure.clean(failure.path))
	if failure.action != "" {
		text = fmt.Sprintf("node %q: the Graph API answered %d to %s", failure.ir.Name, status, failure.action)
	}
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
			// A number stays a number, as Graph writes code and
			// error_subcode, so a flow compares it with a number.
			if number, isNumber := value.(float64); isNumber {
				fields[key] = number
			} else {
				fields[key] = cleaned
			}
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
		if cut := truncateUTF8(detail, 300); cut != detail {
			detail = cut + "…"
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
// branch on them: code and error_subcode as the numbers Graph wrote.
//
// They sit under the error item's error object beside the message, where the
// runner puts every node's details. n8n's node puts statusCode and Graph's
// fields at the top of the item's JSON instead; the importer says so for a
// node that continues on fail.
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
