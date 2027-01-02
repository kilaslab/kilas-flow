package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The LinkedIn node publishes a post as a member or as an organization
// through LinkedIn's versioned Posts API: text alone, a link to an article
// with an optional thumbnail, or one image from the item. Its parameter names
// and defaults are n8n's at version 1, so an imported node runs as written.
//
// An image is uploaded the way the Images API asks: LinkedIn is asked for an
// upload address owned by the post's author, the bytes are put there, and the
// post names the image LinkedIn returned. The token goes to api.linkedin.com
// and, for the upload alone, to the address LinkedIn handed out, and only
// when that address is https on linkedin.com or licdn.com.
const (
	LinkedInExecutorID = "core.linkedIn"
	LinkedInNodeType   = "kilasflow.linkedIn"
	// LinkedInCredentialType is n8n's credential name.
	LinkedInCredentialType = credentials.LinkedInOAuthType
	// LinkedInAPIVersion is the LinkedIn-Version header sent when the node
	// names none. LinkedIn retires a version about a year after it ships, and
	// answers 426 to a retired one; apiVersion moves a node to a newer one
	// without waiting for a release.
	LinkedInAPIVersion = "202611"
	linkedInAPIRoot    = "https://api.linkedin.com"
	// linkedInMaxUpload bounds the file one item uploads.
	linkedInMaxUpload = 32 << 20
	// linkedInCopies is how often an upload has its picture.
	linkedInCopies = 1
)

// The selectors' values and defaults, n8n's.
const (
	linkedInAuthStandard            = "standard"
	linkedInAuthCommunityManagement = "communityManagement"
	linkedInDefaultResource         = "post"
	linkedInDefaultOperation        = "create"
	linkedInPostAsPerson            = "person"
	linkedInPostAsOrganization      = "organization"
	linkedInMediaNone               = "NONE"
	linkedInMediaArticle            = "ARTICLE"
	linkedInMediaImage              = "IMAGE"
)

// LinkedInSelectorValues is what the node runs for each selector, the one
// table the definition, the validator, the executor and the importer read.
var LinkedInSelectorValues = map[string][]string{
	"authentication":     {linkedInAuthStandard, linkedInAuthCommunityManagement},
	"resource":           {linkedInDefaultResource},
	"operation":          {linkedInDefaultOperation},
	"postAs":             {linkedInPostAsPerson, linkedInPostAsOrganization},
	"shareMediaCategory": {linkedInMediaNone, linkedInMediaArticle, linkedInMediaImage},
}

// LinkedInSelectorDefaults are n8n's defaults for those selectors.
var LinkedInSelectorDefaults = map[string]string{
	"authentication": linkedInAuthStandard, "resource": linkedInDefaultResource, "operation": linkedInDefaultOperation,
	"postAs": linkedInPostAsPerson, "shareMediaCategory": linkedInMediaNone,
}

// LinkedInAdditionalFields are the additional fields the node sends.
var LinkedInAdditionalFields = []string{"description", "originalUrl", "thumbnailBinaryPropertyName", "title", "visibility"}

var (
	// A version is YYYYMM with a real month, optionally with LinkedIn's .NN
	// patch suffix.
	linkedInVersionPattern = regexp.MustCompile(`^[0-9]{4}(0[1-9]|1[0-2])(\.[0-9]{2})?$`)
	// A member ID is LinkedIn's opaque token (letters, digits, - and _); an
	// organization ID is a number.
	linkedInMemberID       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
	linkedInOrganizationID = regexp.MustCompile(`^[0-9]{1,20}$`)
)

func linkedInShown(conditions ...node.Condition) node.Visibility {
	return node.Visibility{Show: conditions}
}

func linkedInIs(key string, values ...string) node.Condition {
	list := make([]any, 0, len(values))
	for _, value := range values {
		list = append(list, value)
	}
	return node.Condition{Key: key, Values: list}
}

func linkedInNode() node.Definition {
	return node.Definition{
		Type:        LinkedInNodeType,
		Version:     workflow.V(1),
		DisplayName: "LinkedIn",
		Description: "Publishes a LinkedIn post as a member or an organization: text, a link to an article, or an image from the item.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:briefcase-business"},
		IconColor:   "#0a66c2",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: LinkedInCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: linkedInAuthStandard,
				Options: []node.PropertyOption{
					{Label: "Standard", Value: linkedInAuthStandard},
					{Label: "Community management", Value: linkedInAuthCommunityManagement},
				},
				Description: "Kept from n8n, where it picks the kind of LinkedIn app. Both sign in with the access token of a LinkedIn OAuth2 credential.",
			},
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: linkedInDefaultResource,
				Options: []node.PropertyOption{{Label: "Post", Value: linkedInDefaultResource}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: linkedInDefaultOperation,
				Options: []node.PropertyOption{{Label: "Create", Value: linkedInDefaultOperation}},
			},
			{
				Key: "postAs", Label: "Post as", Kind: node.PropertyOptions, Default: linkedInPostAsPerson,
				Options: []node.PropertyOption{
					{Label: "Person", Value: linkedInPostAsPerson},
					{Label: "Organization", Value: linkedInPostAsOrganization},
				},
			},
			{
				Key: "person", Label: "Person ID", Kind: node.PropertyString, Default: "",
				Description: "The member ID to post as (the sub of LinkedIn's userinfo), or a urn:li:person: URN. " +
					"Empty posts as the member the token belongs to, which needs the openid and profile scopes.",
				DisplayOptions: linkedInShown(linkedInIs("postAs", linkedInPostAsPerson)),
			},
			{
				Key: "organization", Label: "Organization ID", Kind: node.PropertyString, Default: "",
				Description:    "The organization's number, such as 1234567, or its urn:li:organization: URN. The token's member must administer it.",
				DisplayOptions: linkedInShown(linkedInIs("postAs", linkedInPostAsOrganization)),
			},
			{
				Key: "text", Label: "Text", Kind: node.PropertyString, Default: "",
				TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "The post's text. LinkedIn's markup characters are escaped so they show as typed; a # before a word still starts a hashtag.",
			},
			{
				Key: "shareMediaCategory", Label: "Media category", Kind: node.PropertyOptions, Default: linkedInMediaNone,
				Options: []node.PropertyOption{
					{Label: "None", Value: linkedInMediaNone},
					{Label: "Article", Value: linkedInMediaArticle},
					{Label: "Image", Value: linkedInMediaImage},
				},
			},
			{
				Key: "binaryPropertyName", Label: "Input binary field", Kind: node.PropertyString, Default: "data", Required: true,
				Description:    "The item's binary field holding the image.",
				DisplayOptions: linkedInShown(linkedInIs("shareMediaCategory", linkedInMediaImage)),
			},
			{
				Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "description", Label: "Description", Kind: node.PropertyString, Default: "",
						Description: "The article's description. Sent for an article only.",
					},
					{
						Key: "originalUrl", Label: "Original URL", Kind: node.PropertyString, Default: "",
						Description: "The http or https address of the article. Required for an article.",
					},
					{
						Key: "thumbnailBinaryPropertyName", Label: "Thumbnail binary field", Kind: node.PropertyString, Default: "data",
						Description: "The item's binary field holding an image to upload as the article's thumbnail. Sent for an article only.",
					},
					{
						Key: "title", Label: "Title", Kind: node.PropertyString, Default: "",
						Description: "The article's or image's title.",
					},
					{
						Key: "visibility", Label: "Visibility", Kind: node.PropertyOptions, Default: "PUBLIC",
						Options:     []node.PropertyOption{{Label: "Connections", Value: "CONNECTIONS"}, {Label: "Public", Value: "PUBLIC"}},
						Description: "Who sees a member's post. An organization's post is always public.",
					},
				},
			},
			{
				Key: "apiVersion", Label: "LinkedIn API version", Kind: node.PropertyString, Default: "",
				Description: "The LinkedIn-Version header, as YYYYMM. Empty sends " + LinkedInAPIVersion + "; set a newer one when LinkedIn answers that the version is not active.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     LinkedInExecutorID,
		Validate:       validateLinkedIn,
	}
}

// linkedInSelector reads a selector with n8n's default for an absent or empty
// one; literal is false for an expression.
func linkedInSelector(parameters map[string]any, key string) (string, bool) {
	return wordPressLiteral(parameters, key, LinkedInSelectorDefaults[key])
}

func linkedInRuns(key, value string) bool {
	for _, known := range LinkedInSelectorValues[key] {
		if known == value {
			return true
		}
	}
	return false
}

// validateLinkedIn refuses a fixed selector, visibility or API version the
// node does not run. Expressions are judged per item.
func validateLinkedIn(n workflow.Node) error {
	for _, key := range []string{"authentication", "resource", "operation", "postAs", "shareMediaCategory"} {
		if value, literal := linkedInSelector(n.Parameters, key); literal && !linkedInRuns(key, value) {
			return fmt.Errorf("%s %q is not supported: use %s", key, value, strings.Join(LinkedInSelectorValues[key], " or "))
		}
	}
	if version, literal := wordPressLiteral(n.Parameters, "apiVersion", ""); literal && version != "" && !linkedInVersionPattern.MatchString(version) {
		return fmt.Errorf("apiVersion %q is not a LinkedIn version: write it as YYYYMM, such as %s", version, LinkedInAPIVersion)
	}
	if fields, isMap := n.Parameters["additionalFields"].(map[string]any); isMap {
		if visibility, literal := wordPressLiteral(fields, "visibility", "PUBLIC"); literal && visibility != "PUBLIC" && visibility != "CONNECTIONS" {
			return fmt.Errorf("visibility %q is not supported: use PUBLIC or CONNECTIONS", visibility)
		}
	}
	if postAs, literal := linkedInSelector(n.Parameters, "postAs"); literal && postAs == linkedInPostAsOrganization && wordPressBlank(n.Parameters["organization"]) {
		return fmt.Errorf("organization is required to post as an organization")
	}
	return nil
}

// LinkedInExecutor runs the LinkedIn node.
type LinkedInExecutor struct {
	root   string
	policy safehttp.Policy
	// client never follows a redirect: Go would repeat a redirected POST as a
	// GET, reporting a post as made when nothing was, and a redirected upload
	// would carry the token wherever it pointed.
	client *http.Client
	// uploadOrigin is one more scheme://host an upload address may name. It
	// is set by tests alone, to aim uploads at a stand-in.
	uploadOrigin string
}

// NewLinkedInExecutor builds the node over the egress policy.
func NewLinkedInExecutor(policy safehttp.Policy) *LinkedInExecutor {
	client := *safehttp.NewClient(policy)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &LinkedInExecutor{root: linkedInAPIRoot, policy: policy, client: &client}
}

// Execute publishes one post per item, with that item's parameters resolved.
func (executor *LinkedInExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		answer, err := executor.post(ctx, resolved, item, request)
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
	})
}

// linkedInCall is one call to LinkedIn's API for one item.
type linkedInCall struct {
	executor *LinkedInExecutor
	ctx      context.Context
	ir       workflow.IRNode
	request  engine.Request
	version  string
}

func (executor *LinkedInExecutor) post(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) (map[string]any, error) {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("node %q: "+format, append([]any{ir.Name}, args...)...)
	}
	parameters := ir.Parameters
	selected := map[string]string{}
	for key := range LinkedInSelectorValues {
		value := strings.TrimSpace(textValue(parameters[key], ""))
		if value == "" {
			value = LinkedInSelectorDefaults[key]
		}
		if !linkedInRuns(key, value) {
			return nil, fail("%s %q is not supported: use %s", key, value, strings.Join(LinkedInSelectorValues[key], " or "))
		}
		selected[key] = value
	}
	version := strings.TrimSpace(textValue(parameters["apiVersion"], ""))
	if version == "" {
		version = LinkedInAPIVersion
	}
	if !linkedInVersionPattern.MatchString(version) {
		return nil, fail("apiVersion %q is not a LinkedIn version: write it as YYYYMM, such as %s", version, LinkedInAPIVersion)
	}
	fields, _ := parameters["additionalFields"].(map[string]any)
	field := func(key string) string {
		return strings.TrimSpace(textValue(fields[key], ""))
	}
	text := textValue(parameters["text"], "")
	if strings.TrimSpace(text) == "" {
		return nil, fail("the post's text is empty")
	}
	call := linkedInCall{executor: executor, ctx: ctx, ir: ir, request: request, version: version}

	var author string
	visibility := "PUBLIC"
	switch selected["postAs"] {
	case linkedInPostAsOrganization:
		id := strings.TrimPrefix(strings.TrimSpace(textValue(parameters["organization"], "")), "urn:li:organization:")
		if id == "" {
			return nil, fail("the organization to post as is empty")
		}
		if !linkedInOrganizationID.MatchString(id) {
			return nil, fail("the organization %q is not an organization ID: give its number, such as 1234567, or urn:li:organization:1234567", id)
		}
		author = "urn:li:organization:" + id
		// An organization's post is public, as in n8n; visibility is a
		// member's choice.
	default:
		if chosen := field("visibility"); chosen != "" {
			if chosen != "PUBLIC" && chosen != "CONNECTIONS" {
				return nil, fail("visibility %q is not supported: use PUBLIC or CONNECTIONS", chosen)
			}
			visibility = chosen
		}
		id := strings.TrimPrefix(strings.TrimSpace(textValue(parameters["person"], "")), "urn:li:person:")
		if id == "" {
			resolved, err := call.member()
			if err != nil {
				return nil, err
			}
			id = resolved
		}
		if !linkedInMemberID.MatchString(id) {
			return nil, fail("the person %q is not a LinkedIn member ID", truncateUTF8(id, 100))
		}
		author = "urn:li:person:" + id
	}

	body := map[string]any{
		"author":         author,
		"commentary":     LinkedInLittleText(text),
		"visibility":     visibility,
		"lifecycleState": "PUBLISHED",
		"distribution": map[string]any{
			"feedDistribution":               "MAIN_FEED",
			"targetEntities":                 []any{},
			"thirdPartyDistributionChannels": []any{},
		},
	}
	switch selected["shareMediaCategory"] {
	case linkedInMediaImage:
		property, err := fileField(parameters, "binaryPropertyName")
		if err != nil {
			return nil, fail("%w", err)
		}
		image, err := call.upload(item, author, property)
		if err != nil {
			return nil, err
		}
		media := map[string]any{"id": image}
		if title := field("title"); title != "" {
			media["title"] = title
		}
		body["content"] = map[string]any{"media": media}
	case linkedInMediaArticle:
		source := field("originalUrl")
		if source == "" {
			return nil, fail("an article post needs its Original URL")
		}
		parsed, err := url.Parse(source)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fail("the Original URL %q is not an http or https address", truncateUTF8(source, 200))
		}
		article := map[string]any{"source": source}
		if title := field("title"); title != "" {
			article["title"] = title
		}
		if description := field("description"); description != "" {
			article["description"] = description
		}
		if property := field("thumbnailBinaryPropertyName"); property != "" {
			image, err := call.upload(item, author, property)
			if err != nil {
				return nil, err
			}
			article["thumbnail"] = image
		}
		body["content"] = map[string]any{"article": article}
	}

	response, contents, err := call.send(http.MethodPost, "/rest/posts", nil, body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, call.refusal("creating the post", response, contents)
	}
	// LinkedIn names the new post in a header and sends no body.
	urn := strings.TrimSpace(firstNonEmpty(response.Header.Get("X-Restli-Id"), response.Header.Get("X-LinkedIn-Id")))
	if urn == "" {
		return nil, fail("LinkedIn answered %d to the new post without naming it; check the profile or page before running again, as the post may exist", response.StatusCode)
	}
	return map[string]any{"urn": urn}, nil
}

// LinkedInLittleText escapes the characters LinkedIn's little text format
// reserves (| { } @ [ ] ( ) < > # \ * _ ~) with a backslash, so the text
// shows as written. A # that opens a word (at the start or after a character
// that is not a letter or digit, and before a letter or digit) is left alone
// so a hashtag stays a hashtag, as in n8n; every other # is escaped.
func LinkedInLittleText(text string) string {
	runes := []rune(text)
	var escaped strings.Builder
	for index, char := range runes {
		switch char {
		case '\\', '(', ')', '[', ']', '{', '}', '<', '>', '@', '|', '~', '_', '*':
			escaped.WriteByte('\\')
		case '#':
			if !linkedInOpensHashtag(runes, index) {
				escaped.WriteByte('\\')
			}
		}
		escaped.WriteRune(char)
	}
	return escaped.String()
}

// linkedInOpensHashtag reports whether the # at index starts a hashtag.
func linkedInOpensHashtag(runes []rune, index int) bool {
	if index+1 >= len(runes) || !linkedInWordRune(runes[index+1]) {
		return false
	}
	return index == 0 || !linkedInWordRune(runes[index-1])
}

func linkedInWordRune(char rune) bool {
	return unicode.IsLetter(char) || unicode.IsDigit(char)
}

// member asks LinkedIn which member the token belongs to.
func (call linkedInCall) member() (string, error) {
	response, contents, err := call.send(http.MethodGet, "/v2/userinfo", nil, nil)
	if err != nil {
		return "", err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", call.refusal("reading the member the token belongs to (set Person ID to skip this)", response, contents)
	}
	var answer struct {
		Sub string `json:"sub"`
	}
	if json.Unmarshal(contents, &answer) != nil || strings.TrimSpace(answer.Sub) == "" {
		return "", fmt.Errorf("node %q: LinkedIn's userinfo named no member; set Person ID", call.ir.Name)
	}
	return strings.TrimSpace(answer.Sub), nil
}

// upload puts one binary field of the item on LinkedIn as an image owned by
// author, and returns the image's URN.
func (call linkedInCall) upload(item workflow.Item, author, property string) (string, error) {
	name := call.ir.Name
	if property == "" {
		property = "data"
	}
	reference, found := item.Binary[property]
	if !found {
		return "", fmt.Errorf("node %q: the item has no binary field %q to upload; name the field that holds the image", name, property)
	}
	if call.request.Binaries == nil {
		return "", fmt.Errorf("node %q: uploads binary field %q, but this run has no binary store", name, property)
	}
	if reference.Size > linkedInMaxUpload {
		return "", fmt.Errorf("node %q: binary field %q is %d bytes, more than the %d MiB this node uploads", name, property, reference.Size, linkedInMaxUpload>>20)
	}
	var files engine.HeldFiles
	defer files.Release(call.ctx)
	if err := files.Hold(call.ctx, call.request.Binaries, linkedInCopies, linkedInMaxUpload, reference); err != nil {
		return "", fmt.Errorf("node %q: read binary field %q: %w", name, property, err)
	}
	stored, resolved, err := call.request.Binaries.Get(reference.ID)
	if err != nil {
		return "", fmt.Errorf("node %q: read binary field %q: %w", name, property, err)
	}
	contents, err := readWhole(stored, resolved.Size, linkedInMaxUpload)
	_ = stored.Close()
	if err != nil {
		return "", fmt.Errorf("node %q: read binary field %q: %w", name, property, err)
	}
	if len(contents) > linkedInMaxUpload {
		return "", fmt.Errorf("node %q: binary field %q is more than the %d MiB this node uploads", name, property, linkedInMaxUpload>>20)
	}
	if len(contents) == 0 {
		return "", fmt.Errorf("node %q: binary field %q is empty", name, property)
	}
	mediaType := firstNonEmpty(reference.MediaType, resolved.MediaType, "application/octet-stream")

	response, answer, err := call.send(http.MethodPost, "/rest/images", url.Values{"action": {"initializeUpload"}},
		map[string]any{"initializeUploadRequest": map[string]any{"owner": author}})
	if err != nil {
		return "", err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", call.refusal("starting the image upload", response, answer)
	}
	var started struct {
		Value struct {
			UploadURL string `json:"uploadUrl"`
			Image     string `json:"image"`
		} `json:"value"`
	}
	if json.Unmarshal(answer, &started) != nil || started.Value.UploadURL == "" || !strings.HasPrefix(started.Value.Image, "urn:li:image:") {
		return "", fmt.Errorf("node %q: LinkedIn's answer to the image upload named no upload address and image", name)
	}
	target, err := call.executor.uploadTarget(started.Value.UploadURL)
	if err != nil {
		return "", fmt.Errorf("node %q: %w", name, err)
	}
	if err := call.executor.policy.CheckURL(target); err != nil {
		return "", fmt.Errorf("node %q: %w", name, safehttp.RedactError(err))
	}
	httpRequest, err := http.NewRequestWithContext(call.ctx, http.MethodPut, target.String(), bytes.NewReader(contents))
	if err != nil {
		return "", fmt.Errorf("node %q: the image upload could not be built", name)
	}
	httpRequest.Header.Set("Content-Type", mediaType)
	if err := call.request.AuthenticateAs(call.ctx, call.ir, LinkedInCredentialType, httpRequest); err != nil {
		return "", err
	}
	uploaded, err := awaiting.Do(call.executor.client, httpRequest)
	if err != nil {
		return "", fmt.Errorf("node %q: the image upload failed: %s", name, call.request.Scrub(safehttp.RedactError(err).Error()))
	}
	uploadedBody, _, _ := call.executor.policy.ReadResponse(uploaded)
	_ = uploaded.Body.Close()
	if uploaded.StatusCode < 200 || uploaded.StatusCode >= 300 {
		return "", call.refusal("uploading the image", uploaded, uploadedBody)
	}
	return started.Value.Image, nil
}

// uploadTarget checks the upload address LinkedIn handed out before the token
// goes to it: https, no user name, on linkedin.com or licdn.com.
func (executor *LinkedInExecutor) uploadTarget(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" {
		return nil, fmt.Errorf("LinkedIn handed out an upload address that is not a URL")
	}
	if executor.uploadOrigin != "" && strings.EqualFold(target.Scheme+"://"+target.Host, executor.uploadOrigin) && target.User == nil {
		return target, nil
	}
	host := strings.ToLower(strings.TrimSuffix(target.Hostname(), "."))
	onLinkedIn := host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com") ||
		host == "licdn.com" || strings.HasSuffix(host, ".licdn.com")
	port := target.Port()
	if target.Scheme != "https" || target.User != nil || !onLinkedIn || (port != "" && port != "443") {
		return nil, fmt.Errorf("LinkedIn handed out the upload address %s://%s, which is not https on linkedin.com or licdn.com; "+
			"the token is not sent there", target.Scheme, truncateUTF8(target.Host, 100))
	}
	return target, nil
}

// send makes one call to LinkedIn's API, with the version headers the Posts
// and Images APIs need, and returns the answer read under the size limit.
func (call linkedInCall) send(method, path string, query url.Values, body any) (*http.Response, []byte, error) {
	name := call.ir.Name
	target, err := url.Parse(call.executor.root + path)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the LinkedIn address could not be built", name)
	}
	if query != nil {
		target.RawQuery = query.Encode()
	}
	if err := call.executor.policy.CheckURL(target); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", name, safehttp.RedactError(err))
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: the request to LinkedIn could not be encoded", name)
		}
		reader = bytes.NewReader(encoded)
	}
	httpRequest, err := http.NewRequestWithContext(call.ctx, method, target.String(), reader)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the LinkedIn request could not be built", name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	httpRequest.Header.Set("LinkedIn-Version", call.version)
	if body != nil {
		httpRequest.Header.Set("Content-Type", "application/json")
	}
	if err := call.request.AuthenticateAs(call.ctx, call.ir, LinkedInCredentialType, httpRequest); err != nil {
		return nil, nil, err
	}
	response, err := awaiting.Do(call.executor.client, httpRequest)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: LinkedIn could not be reached: %s", name, call.request.Scrub(safehttp.RedactError(err).Error()))
	}
	contents, truncated, err := call.executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: read LinkedIn's answer: %w", name, err)
	}
	if truncated {
		return nil, nil, fmt.Errorf("node %q: LinkedIn's answer exceeds the configured size limit", name)
	}
	return response, contents, nil
}

// refusal describes a refused call by its status and LinkedIn's own message,
// with a hint for the refusals a workflow author can act on.
func (call linkedInCall) refusal(action string, response *http.Response, contents []byte) error {
	detail := ""
	var answer map[string]any
	if json.Unmarshal(contents, &answer) == nil {
		detail = strings.TrimSpace(textValue(answer["message"], ""))
		if code := strings.TrimSpace(textValue(answer["code"], "")); code != "" && detail != "" {
			detail = code + ": " + detail
		}
	} else if !strings.Contains(response.Header.Get("Content-Type"), "html") {
		detail = strings.TrimSpace(string(contents))
	}
	detail = strings.TrimSpace(call.request.Scrub(detail))
	if len(detail) > 300 {
		detail = truncateUTF8(detail, 300) + "…"
	}
	var hint string
	switch status := response.StatusCode; {
	case status >= 300 && status < 400:
		hint = "; LinkedIn redirected the call, which this node does not follow"
	case status == http.StatusUnauthorized:
		hint = "; the access token is expired or revoked (LinkedIn's member tokens last 60 days): paste a new one in the LinkedIn credential"
	case status == http.StatusForbidden:
		hint = "; the token lacks the scope this needs (w_member_social to post as a member, w_organization_social and an admin role to post as an organization)"
	case status == http.StatusUpgradeRequired:
		hint = "; LinkedIn no longer serves API version " + call.version + ": set a newer one in LinkedIn API version"
	case status == http.StatusTooManyRequests:
		hint = "; LinkedIn's rate limit was reached, try again later"
	}
	if detail == "" {
		return fmt.Errorf("node %q: LinkedIn answered %d when %s%s", call.ir.Name, response.StatusCode, action, hint)
	}
	return fmt.Errorf("node %q: LinkedIn answered %d when %s: %s%s", call.ir.Name, response.StatusCode, action, detail, hint)
}
