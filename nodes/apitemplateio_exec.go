package nodes

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// apiTemplateIoMaxRetryAfter caps a Retry-After the node will wait out.
const apiTemplateIoMaxRetryAfter = 30 * time.Second

// APITemplateIoExecutor runs the APITemplate.io node. Each item makes one
// POST to /create-image or /create-pdf under the fixed API root, signed with
// the attached apiTemplateIoApi credential (its X-API-KEY header) once the
// credential's host scope has admitted the address. A request APITemplate.io
// rate limits (429) is sent again a bounded number of times. When Download is
// on, the file the answer links to is fetched through the egress policy,
// without the credential, into the item's binary data.
type APITemplateIoExecutor struct {
	api *chatAPI
	// sleep is a seam so a test does not wait out a rate limit.
	sleep func(context.Context, time.Duration) error
	// retryWaits are the waits before each retry of a rate-limited request
	// whose answer named none; their count bounds the retries.
	retryWaits []time.Duration
}

// NewAPITemplateIoExecutor builds the APITemplate.io node over the egress
// policy.
func NewAPITemplateIoExecutor(policy safehttp.Policy) *APITemplateIoExecutor {
	return newAPITemplateIoExecutor(policy, apiTemplateIoAPIRoot)
}

func newAPITemplateIoExecutor(policy safehttp.Policy, root string) *APITemplateIoExecutor {
	return &APITemplateIoExecutor{
		api:        newChatAPI("APITemplate.io", strings.TrimRight(root, "/"), policy),
		sleep:      awaiting.Pause,
		retryWaits: []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second},
	}
}

// apiTemplateIoSupports reports whether the node runs resource: operation.
func apiTemplateIoSupports(resource, operation string) error {
	if operation != APITemplateIoOperationCreate {
		return fmt.Errorf("the APITemplate.io node runs only the create operation, not %q", operation)
	}
	switch resource {
	case APITemplateIoResourceImage, APITemplateIoResourcePDF:
		return nil
	default:
		return fmt.Errorf("the APITemplate.io node creates an image or a PDF; resource %q is not one it runs", resource)
	}
}

// Execute creates one image or PDF for each item, with that item's
// parameters resolved.
func (executor *APITemplateIoExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		produced, err := executor.item(ctx, resolved, request)
		if err != nil {
			return nil, err
		}
		produced.Paired = item.Paired
		return []workflow.Item{produced}, nil
	})
}

func (executor *APITemplateIoExecutor) item(ctx context.Context, ir workflow.IRNode, request engine.Request) (workflow.Item, error) {
	if err := ctx.Err(); err != nil {
		return workflow.Item{}, err
	}
	resource, operation := chatOperation(ir, APITemplateIoDefaultResource, APITemplateIoOperationCreate)
	if apiTemplateIoSupports(resource, operation) != nil {
		return workflow.Item{}, unsupportedChatOperation(ir, "APITemplate.io", resource, operation)
	}
	templateKey, endpoint := "imageTemplateId", "/create-image"
	if resource == APITemplateIoResourcePDF {
		templateKey, endpoint = "pdfTemplateId", "/create-pdf"
	}
	templateID := strings.TrimSpace(textValue(ir.Parameters[templateKey], ""))
	if templateID == "" {
		return workflow.Item{}, fmt.Errorf("node %q: a template ID is required (%s)", ir.Name, templateKey)
	}
	var body any
	var err error
	if resource == APITemplateIoResourcePDF {
		body, err = apiTemplateIoProperties(ir)
	} else {
		body, err = apiTemplateIoOverrides(ir)
	}
	if err != nil {
		return workflow.Item{}, err
	}
	download := outlookTruthy(ir.Parameters["download"])
	binaryProperty := APITemplateIoDefaultBinaryProperty
	if download {
		binaryProperty = strings.TrimSpace(textValue(ir.Parameters["binaryProperty"], APITemplateIoDefaultBinaryProperty))
		if binaryProperty == "" {
			return workflow.Item{}, fmt.Errorf("node %q: Put output file in field is empty", ir.Name)
		}
		if request.Binaries == nil {
			return workflow.Item{}, fmt.Errorf("node %q: downloads the file it creates, but this run has no binary store", ir.Name)
		}
	}
	action := "creating the " + resource
	answer, err := executor.create(ctx, ir, request, endpoint, templateID, body, action)
	if err != nil {
		return workflow.Item{}, err
	}
	produced := workflow.Item{JSON: answer}
	if !download {
		return produced, nil
	}
	reference, err := executor.download(ctx, ir, request, answer)
	if err != nil {
		return workflow.Item{}, err
	}
	produced.Binary = map[string]workflow.BinaryRef{binaryProperty: reference}
	return produced, nil
}

// apiTemplateIoOverrides builds an image request's body: {"overrides": [...]},
// one object per override, from the JSON parameter or the rows.
func apiTemplateIoOverrides(ir workflow.IRNode) (map[string]any, error) {
	if outlookTruthy(ir.Parameters["jsonParameters"]) {
		decoded, err := jsonParameter(ir.Parameters["overridesJson"])
		if err != nil {
			return nil, fmt.Errorf("node %q: Overrides (JSON) is not valid JSON: %w", ir.Name, err)
		}
		if decoded == nil {
			decoded = []any{}
		}
		if _, isList := decoded.([]any); !isList {
			return nil, fmt.Errorf("node %q: Overrides (JSON) must be a list of objects", ir.Name)
		}
		return map[string]any{"overrides": decoded}, nil
	}
	overrides := []any{}
	for _, override := range collectionEntries(ir.Parameters["overridesUi"], "overrideValues") {
		properties := apiTemplateIoKeyValues(override["propertiesUi"])
		if len(properties) > 0 {
			overrides = append(overrides, properties)
		}
	}
	return map[string]any{"overrides": overrides}, nil
}

// apiTemplateIoProperties builds a PDF request's body: the object of data the
// template renders. APITemplate.io refuses an empty one, so the node does too.
func apiTemplateIoProperties(ir workflow.IRNode) (map[string]any, error) {
	if outlookTruthy(ir.Parameters["jsonParameters"]) {
		decoded, err := jsonParameter(ir.Parameters["propertiesJson"])
		if err != nil {
			return nil, fmt.Errorf("node %q: Properties (JSON) is not valid JSON: %w", ir.Name, err)
		}
		object, isObject := decoded.(map[string]any)
		if !isObject {
			return nil, fmt.Errorf("node %q: Properties (JSON) must be a JSON object", ir.Name)
		}
		return object, nil
	}
	properties := apiTemplateIoKeyValues(ir.Parameters["propertiesUi"])
	if len(properties) == 0 {
		return nil, fmt.Errorf("node %q: a PDF needs at least one property", ir.Name)
	}
	return properties, nil
}

// apiTemplateIoKeyValues reads {propertyValues: [{key, value}]} into an
// object. A row with no key is skipped.
func apiTemplateIoKeyValues(raw any) map[string]any {
	properties := map[string]any{}
	for _, row := range collectionEntries(raw, "propertyValues") {
		key := strings.TrimSpace(textValue(row["key"], ""))
		if key == "" {
			continue
		}
		properties[key] = row["value"]
	}
	return properties
}

// create sends the request, retrying a rate limit, and returns the answer.
// APITemplate.io reports some failures as a 200 whose status is "error".
func (executor *APITemplateIoExecutor) create(
	ctx context.Context, ir workflow.IRNode, request engine.Request, endpoint, templateID string, body any, action string,
) (map[string]any, error) {
	query := url.Values{"template_id": {templateID}}
	for attempt := 0; ; attempt++ {
		contents, response, err := executor.api.call(ctx, request, ir, APITemplateIoCredentialType, http.MethodPost, endpoint, query, body)
		if err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusTooManyRequests && attempt < len(executor.retryWaits) {
			wait := apiTemplateIoRetryAfter(response.Header.Get("Retry-After"), executor.retryWaits[attempt])
			if err := executor.sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			return nil, executor.api.statusError(ir, request, action, response, contents)
		}
		answer, err := executor.api.decodeObject(ir, contents)
		if err != nil {
			return nil, err
		}
		if status := textValue(answer["status"], ""); strings.EqualFold(status, "error") {
			message := strings.TrimSpace(request.Scrub(textValue(answer["message"], "")))
			if message == "" {
				message = "no reason given"
			}
			return nil, fmt.Errorf("node %q: APITemplate.io refused %s: %s", ir.Name, action, truncateUTF8(message, 500))
		}
		return answer, nil
	}
}

// apiTemplateIoRetryAfter reads a Retry-After in seconds, capped, or falls
// back to the node's own wait.
func apiTemplateIoRetryAfter(header string, fallback time.Duration) time.Duration {
	wait := notionRetryAfter(header, fallback)
	if wait > apiTemplateIoMaxRetryAfter {
		return apiTemplateIoMaxRetryAfter
	}
	return wait
}

// download fetches the file the answer links to into the binary store. The
// link points at APITemplate.io's storage, not its API, so the request carries
// no credential; it still goes through the egress policy, which refuses a
// private or otherwise disallowed address.
func (executor *APITemplateIoExecutor) download(ctx context.Context, ir workflow.IRNode, request engine.Request, answer map[string]any) (workflow.BinaryRef, error) {
	link := strings.TrimSpace(textValue(answer["download_url"], ""))
	if link == "" {
		return workflow.BinaryRef{}, fmt.Errorf("node %q: APITemplate.io's answer has no download_url to download", ir.Name)
	}
	target, err := url.Parse(link)
	if err != nil || (target.Scheme != "https" && target.Scheme != "http") || target.Host == "" || target.User != nil {
		return workflow.BinaryRef{}, fmt.Errorf("node %q: APITemplate.io's download_url is not a web address the node downloads", ir.Name)
	}
	httpRequest, err := executor.api.newRequest(ctx, ir, http.MethodGet, target, nil)
	if err != nil {
		return workflow.BinaryRef{}, err
	}
	response, err := awaiting.Do(executor.api.client, httpRequest)
	if err != nil {
		return workflow.BinaryRef{}, fmt.Errorf("node %q: the created file could not be downloaded: %w", ir.Name, safehttp.RedactError(err))
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return workflow.BinaryRef{}, fmt.Errorf("node %q: downloading the created file answered %d", ir.Name, response.StatusCode)
	}
	name := apiTemplateIoFileName(ir, target)
	media := strings.TrimSpace(response.Header.Get("Content-Type"))
	if parsed, _, err := mime.ParseMediaType(media); err != nil || parsed == "" {
		media = ""
	} else {
		media = parsed
	}
	media, body := binary.Identify(media, name, response.Body)
	reference, err := request.Binaries.Put(name, media, body)
	if errors.Is(err, binary.ErrTooLarge) {
		return workflow.BinaryRef{}, fmt.Errorf("node %q: the created file is larger than one stored file may be (binary.max_bytes, KILASFLOW_BINARY_MAX_BYTES)", ir.Name)
	}
	if err != nil {
		return workflow.BinaryRef{}, fmt.Errorf("node %q: store the created file: %w", ir.Name, safehttp.RedactError(err))
	}
	awaiting.Got(ctx, -reference.Size)
	return reference, nil
}

// apiTemplateIoFileName is Options > File Name, or the link's last path
// segment.
func apiTemplateIoFileName(ir workflow.IRNode, target *url.URL) string {
	options, _ := ir.Parameters["options"].(map[string]any)
	if name := strings.TrimSpace(textValue(options["fileName"], "")); name != "" {
		return name
	}
	name := path.Base(target.Path)
	if name == "." || name == "/" || name == "" {
		return "apitemplate-file"
	}
	return name
}
