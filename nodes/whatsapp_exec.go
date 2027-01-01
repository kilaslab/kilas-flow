package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// WhatsAppExecutor runs the WhatsApp Business Cloud node.
//
// Every Graph call goes to the pinned API root through the instance's egress
// policy and is signed with the attached whatsAppApi credential only after the
// credential's host scope has admitted the address. A call Meta rate limits
// with a 429 is sent again after the Retry-After it gives, a bounded number of
// times: a 429 is a refusal, so a message is never sent twice by it.
//
// A media download goes to the one address the Graph API returned for the
// media ID, and only when that address is HTTPS on Meta's media host, so no
// parameter and no answer can aim the token anywhere else.
type WhatsAppExecutor struct {
	api *chatAPI
	// mediaScheme and mediaHosts are what a media URL Meta returns must
	// name for the node to download it: https and lookaside.fbsbx.com
	// outside tests.
	mediaScheme string
	mediaHosts  []string
	// sleep is a seam so a test does not wait out a rate limit.
	sleep func(context.Context, time.Duration) error
	// retryWaits are the waits before each retry of a rate-limited call
	// that came without a Retry-After; their count bounds the retries.
	retryWaits []time.Duration
}

// NewWhatsAppExecutor builds the WhatsApp action node over the egress policy.
func NewWhatsAppExecutor(policy safehttp.Policy) *WhatsAppExecutor {
	return &WhatsAppExecutor{
		api:         newChatAPI("WhatsApp", whatsAppAPIRoot, policy),
		mediaScheme: "https",
		mediaHosts:  []string{credentials.WhatsAppMediaHost},
		sleep:       awaiting.Pause,
		retryWaits:  []time.Duration{1 * time.Second, 2 * time.Second, 5 * time.Second},
	}
}

func (executor *WhatsAppExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		run := whatsAppRun{executor: executor, ctx: ctx, request: request, ir: resolved, item: item}
		resource, operation := whatsAppSelection(resolved.Parameters)
		if !WhatsAppSupports(resource, operation) {
			return nil, unsupportedChatOperation(resolved, "WhatsApp", resource, operation)
		}
		var (
			answer map[string]any
			files  map[string]workflow.BinaryRef
			err    error
		)
		switch operation {
		case WhatsAppOperationSend, WhatsAppOperationSendTemplate:
			answer, err = run.sendMessage(operation)
		case WhatsAppOperationMediaUpload:
			answer, err = run.uploadMedia()
		case WhatsAppOperationMediaURLGet:
			answer, err = run.mediaURL()
		case WhatsAppOperationMediaDownload:
			answer, files, err = run.downloadMedia()
		case WhatsAppOperationMediaDelete:
			answer, err = run.deleteMedia()
		}
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: answer, Binary: files, Paired: item.Paired}}, nil
	})
}

// whatsAppRun is one item's call: the executor, the run's request, and the
// node with the item's parameters resolved.
type whatsAppRun struct {
	executor *WhatsAppExecutor
	ctx      context.Context
	request  engine.Request
	ir       workflow.IRNode
	item     workflow.Item
}

// whatsAppCall is one request to Meta.
type whatsAppCall struct {
	// action names the call in an error: "sending a message".
	action string
	method string
	target *url.URL
	// json is the request's JSON body; nil sends none.
	json any
	// upload is a file from the item's binary data, sent as a form.
	upload *facebookGraphUpload
}

// --- Messages -----------------------------------------------------------------

func (run whatsAppRun) sendMessage(operation string) (map[string]any, error) {
	ir := run.ir
	sender, err := whatsAppSegment(ir, "the sender phone number ID", textValue(ir.Parameters["phoneNumberId"], ""))
	if err != nil {
		return nil, err
	}
	recipient := whatsAppRecipient(textValue(ir.Parameters["recipientPhoneNumber"], ""))
	if recipient == "" {
		return nil, fmt.Errorf("node %q: the recipient's phone number is empty. Someone who hides it behind a WhatsApp username "+
			"is written to by user ID: {{ $json.messages[0].from ?? $json.messages[0].from_user_id }}", ir.Name)
	}
	message := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": recipient}
	if whatsAppUserID.MatchString(recipient) {
		delete(message, "to")
		message["recipient"] = recipient
	}
	if operation == WhatsAppOperationSendTemplate {
		err = whatsAppTemplate(ir, message)
	} else {
		err = run.whatsAppContent(sender, message)
	}
	if err != nil {
		return nil, err
	}
	return run.callJSON(whatsAppCall{action: "sending a message", method: http.MethodPost, target: run.graphURL(sender, "messages"), json: message})
}

// whatsAppUserID is the ID Meta gives someone for one business, a country code
// and letters or digits: US.13491208655302741918, or US.ENT.… for a group of
// businesses. Since November 2026 a message from someone with a username can
// come with this ID and no number.
var whatsAppUserID = regexp.MustCompile(`^[A-Z]{2}\.(ENT\.)?[A-Za-z0-9]{1,128}$`)

// whatsAppRecipient strips what people type around a phone number and the
// Cloud API does not take.
func whatsAppRecipient(raw string) string {
	return strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "+", "").Replace(strings.TrimSpace(raw))
}

// whatsAppContent writes a free-form message of the node's message type. A
// media message whose file is the item's binary data uploads it first and
// sends the media ID Meta returns.
func (run whatsAppRun) whatsAppContent(sender string, message map[string]any) error {
	ir := run.ir
	messageType := strings.TrimSpace(textValue(ir.Parameters["messageType"], "text"))
	additional := mapValue(ir.Parameters["additionalFields"])
	message["type"] = messageType
	switch {
	case messageType == "text":
		body := textValue(ir.Parameters["textBody"], "")
		if strings.TrimSpace(body) == "" {
			return fmt.Errorf("node %q: the text body is empty", ir.Name)
		}
		message["text"] = map[string]any{"body": body, "preview_url": boolValue(additional["previewUrl"])}
	case whatsAppMediaTypes[messageType]:
		media := map[string]any{}
		switch source := strings.TrimSpace(textValue(ir.Parameters["mediaPath"], "useMediaLink")); source {
		case "useMediaLink":
			link := strings.TrimSpace(textValue(ir.Parameters["mediaLink"], ""))
			if link == "" {
				return fmt.Errorf("node %q: the media link is required", ir.Name)
			}
			media["link"] = link
		case "useMediaId":
			id := strings.TrimSpace(textValue(ir.Parameters["mediaId"], ""))
			if id == "" {
				return fmt.Errorf("node %q: the media ID is required", ir.Name)
			}
			media["id"] = id
		case "useMedian8n":
			uploaded, err := run.upload(sender, strings.TrimSpace(textValue(additional["mediaFilename"], "")))
			if err != nil {
				return err
			}
			media["id"] = uploaded
		default:
			return fmt.Errorf("node %q: this server's WhatsApp node sends media by link, by media ID or from binary data, not from %q", ir.Name, source)
		}
		// Audio takes neither; a caption on a document or a filename on an
		// image is refused by the API, so each goes only where it is read.
		if caption := textValue(additional["mediaCaption"], ""); caption != "" && messageType != "audio" {
			media["caption"] = caption
		}
		if name := strings.TrimSpace(textValue(additional["mediaFilename"], "")); name != "" && messageType == "document" {
			media["filename"] = name
		}
		message[messageType] = media
	case messageType == "location":
		latitude, err := whatsAppDegrees(ir.Parameters["latitude"], "Latitude")
		if err != nil {
			return fmt.Errorf("node %q: %w", ir.Name, err)
		}
		longitude, err := whatsAppDegrees(ir.Parameters["longitude"], "Longitude")
		if err != nil {
			return fmt.Errorf("node %q: %w", ir.Name, err)
		}
		location := map[string]any{"latitude": latitude, "longitude": longitude}
		place := mapValue(additional["nameAndAddress"])
		for _, key := range []string{"name", "address"} {
			if value := strings.TrimSpace(textValue(place[key], "")); value != "" {
				location[key] = value
			}
		}
		message["location"] = location
	default:
		return fmt.Errorf("node %q: this server's WhatsApp node does not send %q messages", ir.Name, messageType)
	}
	return nil
}

// whatsAppTemplate writes a template message from n8n's `name|language` value.
func whatsAppTemplate(ir workflow.IRNode, message map[string]any) error {
	name, language, _ := strings.Cut(strings.TrimSpace(textValue(ir.Parameters["template"], "")), "|")
	name, language = strings.TrimSpace(name), strings.TrimSpace(language)
	if name == "" || language == "" {
		return fmt.Errorf("node %q: the template must be an approved template's name and language code, as name|language", ir.Name)
	}
	template := map[string]any{"name": name, "language": map[string]any{"code": language}}
	components, err := whatsAppComponents(ir)
	if err != nil {
		return err
	}
	if len(components) > 0 {
		template["components"] = components
	}
	message["type"] = "template"
	message["template"] = template
	return nil
}

// whatsAppComponents builds the Cloud API's template components from n8n's
// `components.component` rows.
func whatsAppComponents(ir workflow.IRNode) ([]any, error) {
	raw, err := jsonParameter(ir.Parameters["components"])
	if err != nil {
		return nil, fmt.Errorf("node %q: the template components are not valid JSON: %w", ir.Name, err)
	}
	components := make([]any, 0)
	for _, component := range collectionEntries(raw, "component") {
		if refusal := WhatsAppComponentRefusal(component); refusal != "" {
			return nil, fmt.Errorf("node %q: this server's WhatsApp node does not send %s", ir.Name, refusal)
		}
		kind := strings.TrimSpace(textValue(component["type"], "body"))
		parameters := make([]any, 0)
		for _, parameter := range collectionEntries(component[kind+"Parameters"], "parameter") {
			if strings.TrimSpace(textValue(parameter["type"], "text")) == "image" {
				link := strings.TrimSpace(textValue(parameter["imageLink"], ""))
				if link == "" {
					return nil, fmt.Errorf("node %q: a header image parameter needs its image link", ir.Name)
				}
				parameters = append(parameters, map[string]any{"type": "image", "image": map[string]any{"link": link}})
				continue
			}
			parameters = append(parameters, map[string]any{"type": "text", "text": textValue(parameter["text"], "")})
		}
		if len(parameters) > 0 {
			components = append(components, map[string]any{"type": kind, "parameters": parameters})
		}
	}
	return components, nil
}

// --- Media --------------------------------------------------------------------

// uploadMedia is Upload Media: the item's file, as Meta's answer ({"id"}).
func (run whatsAppRun) uploadMedia() (map[string]any, error) {
	sender, err := whatsAppSegment(run.ir, "the sender phone number ID", textValue(run.ir.Parameters["phoneNumberId"], ""))
	if err != nil {
		return nil, err
	}
	additional := mapValue(run.ir.Parameters["additionalFields"])
	// n8n's Upload names its file field mediaFileName; Send's is
	// mediaFilename. Either is read, the upload's own first.
	name := firstNonEmpty(strings.TrimSpace(textValue(additional["mediaFileName"], "")), strings.TrimSpace(textValue(additional["mediaFilename"], "")))
	return run.callJSON(run.uploadCall(sender, name))
}

// upload sends the item's file to the sender's media and returns its ID.
func (run whatsAppRun) upload(sender, fileName string) (string, error) {
	answer, err := run.callJSON(run.uploadCall(sender, fileName))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(textValue(answer["id"], ""))
	if id == "" {
		return "", fmt.Errorf("node %q: WhatsApp accepted the upload but returned no media ID", run.ir.Name)
	}
	return id, nil
}

func (run whatsAppRun) uploadCall(sender, fileName string) whatsAppCall {
	property := strings.TrimSpace(textValue(run.ir.Parameters["mediaPropertyName"], whatsAppDefaultBinaryField))
	return whatsAppCall{
		action: "uploading media", method: http.MethodPost, target: run.graphURL(sender, "media"),
		upload: &facebookGraphUpload{
			field: "file", property: property, fileName: fileName,
			fields: func(mediaType string) [][2]string {
				return [][2]string{{"messaging_product", "whatsapp"}, {"type", mediaType}}
			},
			tooLargeHint: "WhatsApp takes a larger document only from a link",
		},
	}
}

// mediaURL is Get Media URL: Meta's answer for a media ID, with its
// short-lived download URL, MIME type, SHA-256 and size, as n8n returns it.
func (run whatsAppRun) mediaURL() (map[string]any, error) {
	id, err := whatsAppSegment(run.ir, "the media ID", textValue(run.ir.Parameters["mediaGetId"], ""))
	if err != nil {
		return nil, err
	}
	return run.callJSON(whatsAppCall{action: "getting the media URL", method: http.MethodGet, target: run.graphURL(id)})
}

func (run whatsAppRun) deleteMedia() (map[string]any, error) {
	id, err := whatsAppSegment(run.ir, "the media ID", textValue(run.ir.Parameters["mediaDeleteId"], ""))
	if err != nil {
		return nil, err
	}
	return run.callJSON(whatsAppCall{action: "deleting media", method: http.MethodDelete, target: run.graphURL(id)})
}

// downloadMedia is Download Media: Get Media URL, then the file at the URL
// Meta returned, fetched with the same token and stored under Property Name.
func (run whatsAppRun) downloadMedia() (map[string]any, map[string]workflow.BinaryRef, error) {
	ir := run.ir
	property := strings.TrimSpace(textValue(ir.Parameters["mediaPropertyName"], whatsAppDefaultBinaryField))
	if run.request.Binaries == nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, binary.ErrNotConfigured)
	}
	answer, err := run.mediaURL()
	if err != nil {
		return nil, nil, err
	}
	target, err := run.executor.mediaTarget(ir, textValue(answer["url"], ""))
	if err != nil {
		return nil, nil, err
	}
	response, err := run.open(whatsAppCall{action: "downloading the media file", method: http.MethodGet, target: target})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = response.Body.Close() }()

	mediaType := whatsAppMediaType(textValue(answer["mime_type"], ""), response.Header.Get("Content-Type"))
	// Meta's media host answers a request it will not serve with a web page
	// and a 200; stored, that page would pass for the voice note or picture.
	if served := whatsAppMediaType("", response.Header.Get("Content-Type")); served == "text/html" && mediaType != "text/html" {
		return nil, nil, fmt.Errorf("node %q: Meta's media host answered with a web page instead of the %s file; the media URL may have expired, so run the step again", ir.Name, mediaType)
	}
	mediaType, body := binary.Identify(mediaType, "", response.Body)
	name := "whatsapp-" + strings.TrimSpace(textValue(answer["id"], textValue(ir.Parameters["mediaGetId"], "media"))) + whatsAppExtension(mediaType)
	reference, err := run.request.Binaries.Put(name, mediaType, body)
	if errors.Is(err, binary.ErrTooLarge) {
		return nil, nil, fmt.Errorf("node %q: the media file is larger than one stored file may be (binary.max_bytes, KILASFLOW_BINARY_MAX_BYTES)", ir.Name)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: store the media file: %w", ir.Name, safehttp.RedactError(err))
	}
	awaiting.Got(run.ctx, -reference.Size)
	return answer, map[string]workflow.BinaryRef{property: reference}, nil
}

// mediaTarget is the download URL Meta returned, admitted only when it is on
// Meta's media host over HTTPS. The credential's own scope is checked again
// when the token is placed; this check holds even for a credential whose
// author allowed more hosts.
func (executor *WhatsAppExecutor) mediaTarget(ir workflow.IRNode, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("node %q: WhatsApp returned no download URL for the media ID", ir.Name)
	}
	target, err := url.Parse(raw)
	if err != nil || target.User != nil || !strings.EqualFold(target.Scheme, executor.mediaScheme) {
		return nil, fmt.Errorf("node %q: WhatsApp returned a download URL this node does not fetch; it fetches media only over %s from %s",
			ir.Name, executor.mediaScheme, strings.Join(executor.mediaHosts, ", "))
	}
	for _, host := range executor.mediaHosts {
		if strings.EqualFold(target.Host, host) {
			return target, nil
		}
	}
	return nil, fmt.Errorf("node %q: WhatsApp returned a download URL on %q; this node fetches media only from %s",
		ir.Name, target.Hostname(), strings.Join(executor.mediaHosts, ", "))
}

// whatsAppMediaType is the file's media type: the one Meta recorded for the
// media ID, else the download's own, without parameters.
func whatsAppMediaType(recorded, served string) string {
	for _, candidate := range []string{recorded, served} {
		if parsed, _, err := mime.ParseMediaType(strings.TrimSpace(candidate)); err == nil && parsed != "" {
			return parsed
		}
	}
	return "application/octet-stream"
}

// whatsAppExtensions are the file name endings of the media types WhatsApp
// carries, chosen here because the system's own table lists several for some
// and in no fixed order.
var whatsAppExtensions = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp",
	"audio/aac": ".aac", "audio/amr": ".amr", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/ogg": ".ogg",
	"video/mp4": ".mp4", "video/3gpp": ".3gp",
	"text/plain": ".txt", "application/pdf": ".pdf",
	"application/msword": ".doc", "application/vnd.ms-excel": ".xls", "application/vnd.ms-powerpoint": ".ppt",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
}

func whatsAppExtension(mediaType string) string {
	return whatsAppExtensions[mediaType]
}

// --- Requests -----------------------------------------------------------------

// graphURL is the API root with escaped path segments after it.
func (run whatsAppRun) graphURL(segments ...string) *url.URL {
	escaped := make([]string, len(segments))
	for index, segment := range segments {
		escaped[index] = url.PathEscape(segment)
	}
	target, err := url.Parse(run.executor.api.root + "/" + strings.Join(escaped, "/"))
	if err != nil {
		// The root is a constant and every segment escaped; a test root
		// that does not parse is a test's mistake.
		return &url.URL{}
	}
	return target
}

// whatsAppSegment reads an ID that becomes one path segment, refusing an
// empty one and the dot segments a path would resolve.
func whatsAppSegment(ir workflow.IRNode, what, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("node %q: %s is required", ir.Name, what)
	}
	if value == "." || value == ".." {
		return "", fmt.Errorf("node %q: %s %q is not an ID", ir.Name, what, value)
	}
	return value, nil
}

// callJSON sends a call and decodes Meta's JSON answer.
func (run whatsAppRun) callJSON(call whatsAppCall) (map[string]any, error) {
	response, err := run.open(call)
	if err != nil {
		return nil, err
	}
	contents, truncated, err := run.executor.api.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("node %q: read the WhatsApp answer: %w", run.ir.Name, safehttp.RedactError(err))
	}
	if truncated {
		return nil, fmt.Errorf("node %q: the WhatsApp answer exceeds the configured size limit", run.ir.Name)
	}
	return run.failure(call).answer(response.StatusCode, contents)
}

func (run whatsAppRun) failure(call whatsAppCall) facebookGraphFailure {
	return facebookGraphFailure{ir: run.ir, request: run.request, method: call.method, path: call.target.Path, action: call.action}
}

// open sends a call, waiting out a 429 a bounded number of times, and returns
// a 2xx answer with its body still to be read. Any other status is the
// failure Meta's error object describes.
func (run whatsAppRun) open(call whatsAppCall) (*http.Response, error) {
	executor := run.executor
	for attempt := 0; ; attempt++ {
		if err := run.ctx.Err(); err != nil {
			return nil, err
		}
		httpRequest, source, err := run.build(call)
		if err != nil {
			return nil, err
		}
		response, err := awaiting.Do(executor.api.client, httpRequest)
		if source != nil {
			_ = source.Close()
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: WhatsApp could not be reached (%s): %w", run.ir.Name, call.action, safehttp.RedactError(err))
		}
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			return response, nil
		}
		contents, _, _ := executor.api.policy.ReadResponse(response)
		_ = response.Body.Close()
		if response.StatusCode == http.StatusTooManyRequests && attempt < len(executor.retryWaits) {
			if err := executor.sleep(run.ctx, notionRetryAfter(response.Header.Get("Retry-After"), executor.retryWaits[attempt])); err != nil {
				return nil, err
			}
			continue
		}
		_, failure := run.failure(call).answer(response.StatusCode, contents)
		var graphError *FacebookGraphError
		if response.StatusCode == http.StatusTooManyRequests && errors.As(failure, &graphError) {
			graphError.text += fmt.Sprintf(" (still rate limited after %d retries)", attempt)
		}
		return nil, failure
	}
}

// build makes one attempt's request, signed with the node's credential after
// the egress policy and the credential's scope have admitted the address. An
// upload's file is read anew from the binary store for every attempt; the
// closer returned releases it.
func (run whatsAppRun) build(call whatsAppCall) (*http.Request, io.Closer, error) {
	ir := run.ir
	policy := run.executor.api.policy
	if err := policy.CheckURL(call.target); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	var (
		body        io.Reader
		length      int64 = -1
		contentType string
		source      io.Closer
	)
	switch {
	case call.upload != nil:
		upload, err := facebookGraphMultipart(ir, run.item, run.request, *call.upload)
		if err != nil {
			return nil, nil, err
		}
		body, length, contentType, source = upload.body, upload.length, upload.contentType, upload.source
	case call.json != nil:
		encoded, err := json.Marshal(call.json)
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: the WhatsApp request could not be encoded: %w", ir.Name, err)
		}
		body, length, contentType = bytes.NewReader(encoded), int64(len(encoded)), "application/json; charset=utf-8"
	}
	httpRequest, err := http.NewRequestWithContext(run.ctx, call.method, call.target.String(), body)
	if err != nil {
		closeQuietly(source)
		return nil, nil, fmt.Errorf("node %q: the WhatsApp request could not be built", ir.Name)
	}
	if body != nil {
		httpRequest.ContentLength = length
		httpRequest.Header.Set("Content-Type", contentType)
	}
	if err := run.request.AuthenticateAs(run.ctx, ir, WhatsAppCredentialType, httpRequest); err != nil {
		closeQuietly(source)
		return nil, nil, err
	}
	return httpRequest, source, nil
}

func closeQuietly(closer io.Closer) {
	if closer != nil {
		_ = closer.Close()
	}
}

// whatsAppDegrees is one coordinate of a place. A point is always one of decimals here,
// and what is no number is refused: read as zero it sent a place in the ocean.
func whatsAppDegrees(value any, label string) (float64, error) {
	if text, isText := value.(string); isText {
		value = json.Number(strings.TrimSpace(text))
	}
	degrees, ok := numberIn(value)
	if !ok || math.IsNaN(degrees) || math.IsInf(degrees, 0) {
		return 0, fmt.Errorf("%q must be a number, not %s", label, shownValue(value))
	}
	return degrees, nil
}
