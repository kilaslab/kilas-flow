package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/toomany"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The chat-ops nodes (FEAT-wzfz3d): Slack, Discord and WhatsApp Business
// Cloud, with the Slack and WhatsApp triggers in chatops_triggers.go.
//
// They are native rather than declarative packs, for three reasons the routing
// interpreter cannot express. Slack's Web API answers 200 to a refused call
// and reports the refusal in the body, so a pack would pass a failed post
// through as a success. Discord authenticates with one of two credential types
// chosen by a parameter, and a pack carries one. And all three keep n8n's own
// parameter shapes (resource locators, nested option collections), so that an
// imported workflow runs unchanged, where a pack places flat parameters.
//
// Each node calls one fixed API root. The path is built from escaped segments
// and never from a whole URL a parameter supplies, so no parameter can move a
// request, or the token on it, to another host.

// chatAPI is one vendor's HTTP API as these nodes call it.
type chatAPI struct {
	// vendor names the service in an error message.
	vendor string
	// root is the API's fixed address, with no trailing slash.
	root   string
	policy safehttp.Policy
	client *http.Client
	// rateLimitWaits bound how often a call refused with a 429 is sent again;
	// nil for a node that waits by rules of its own.
	rateLimitWaits []time.Duration
}

func newChatAPI(vendor, root string, policy safehttp.Policy) *chatAPI {
	return &chatAPI{vendor: vendor, root: root, policy: policy, client: safehttp.NewClient(policy)}
}

// call sends one request under the node's credential of the named type and
// returns the answer's bytes and status.
//
// Every status is returned rather than judged here, because the three services
// disagree about what a failure looks like: Slack's is a 200 with `ok: false`.
func (api *chatAPI) call(
	ctx context.Context, request engine.Request, ir workflow.IRNode,
	credentialType, method, path string, query url.Values, body any,
) ([]byte, *http.Response, error) {
	target, err := url.Parse(api.root + path)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the %s address could not be built", ir.Name, api.vendor)
	}
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	httpRequest, err := api.newRequest(ctx, ir, method, target, body)
	if err != nil {
		return nil, nil, err
	}
	if err := request.AuthenticateAs(ctx, ir, credentialType, httpRequest); err != nil {
		return nil, nil, err
	}
	return api.send(ir, httpRequest)
}

// newRequest builds a request to target after the egress policy has admitted
// it, with a JSON body when one is given.
func (api *chatAPI) newRequest(ctx context.Context, ir workflow.IRNode, method string, target *url.URL, body any) (*http.Request, error) {
	if err := api.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("node %q: the %s request could not be encoded: %w", ir.Name, api.vendor, err)
		}
		payload = bytes.NewReader(encoded)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return nil, fmt.Errorf("node %q: the %s request could not be built", ir.Name, api.vendor)
	}
	if body != nil {
		httpRequest.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	return httpRequest, nil
}

// send performs a built request and reads its answer within the policy's
// size limit.
func (api *chatAPI) send(ir workflow.IRNode, httpRequest *http.Request) ([]byte, *http.Response, error) {
	response, err := toomany.Do(api.client, httpRequest, api.rateLimitWaits)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: %s could not be reached: %w", ir.Name, api.vendor, safehttp.RedactError(err))
	}
	contents, truncated, err := api.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: read the %s answer: %w", ir.Name, api.vendor, err)
	}
	if truncated {
		return nil, response, fmt.Errorf("node %q: the %s answer exceeds the configured size limit", ir.Name, api.vendor)
	}
	return contents, response, nil
}

// statusError describes a refused call: the service, what was asked, the
// status and the service's own explanation, trimmed to something a run record
// can hold. The explanation is scrubbed before the trim: a trim through a
// secret, such as a webhook URL the service echoed, would leave a piece of it
// that the run's exact-match scrubbing no longer finds.
func (api *chatAPI) statusError(ir workflow.IRNode, request engine.Request, action string, response *http.Response, contents []byte) error {
	detail := strings.TrimSpace(request.Scrub(string(contents)))
	if len(detail) > 500 {
		detail = detail[:500] + "…"
	}
	if response.StatusCode == http.StatusTooManyRequests {
		if after := strings.TrimSpace(response.Header.Get("Retry-After")); after != "" {
			return fmt.Errorf("node %q: %s is rate limiting this credential (%s); it asked for %s seconds before a retry", ir.Name, api.vendor, action, after)
		}
	}
	if detail == "" {
		return fmt.Errorf("node %q: %s answered %d to %s", ir.Name, api.vendor, response.StatusCode, action)
	}
	return fmt.Errorf("node %q: %s answered %d to %s: %s", ir.Name, api.vendor, response.StatusCode, action, detail)
}

// decodeObject reads a JSON object answer. An empty body is an empty object:
// Discord answers 204 to some calls.
func (api *chatAPI) decodeObject(ir workflow.IRNode, contents []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(contents)) == 0 {
		return map[string]any{}, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal(contents, &decoded); err != nil {
		return nil, fmt.Errorf("node %q: the %s answer is not a JSON object", ir.Name, api.vendor)
	}
	return decoded, nil
}

// chatItems runs one function per input item with that item's parameters
// resolved, and gathers what each produced on the node's one output.
func chatItems(
	ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request,
	run func(ir workflow.IRNode, item workflow.Item) ([]workflow.Item, error),
) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		// The same single resolution the Google nodes use: an n8n export's
		// nested `={{ }}` values are resolved once, with everything else, and
		// nothing a resolved value contains is evaluated again.
		resolved, err := resolveGoogleIR(ir, item, input, request, index)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		produced, err := run(resolved, item)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		output = append(output, produced...)
	}
	return workflow.NodeOutput{output}, nil
}

// chatOperation reads a node's resource and operation, with the node's own
// defaults for a parameter an export left out.
func chatOperation(ir workflow.IRNode, defaultResource, defaultOperation string) (string, string) {
	resource := strings.TrimSpace(textValue(ir.Parameters["resource"], defaultResource))
	operation := strings.TrimSpace(textValue(ir.Parameters["operation"], defaultOperation))
	return resource, operation
}

// unsupportedChatOperation is the run-time refusal for a resource or operation
// a node does not implement. The importer turns these into placeholders, so
// this is reached only by a document written some other way, and it fails the
// run by name rather than sending something the author did not ask for.
func unsupportedChatOperation(ir workflow.IRNode, vendor, resource, operation string) error {
	return fmt.Errorf("node %q: this server's %s node does not implement %s: %s; the operations it runs are listed in its documentation", ir.Name, vendor, resource, operation)
}

// jsonParameter reads a parameter that holds JSON, either already decoded or
// as the text an editor stores.
func jsonParameter(raw any) (any, error) {
	text, isText := raw.(string)
	if !isText {
		return raw, nil
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

// collectionEntries reads an n8n fixed collection's rows: `{values: [...]}`
// under the name the collection gives its one option.
func collectionEntries(raw any, option string) []map[string]any {
	collection, _ := raw.(map[string]any)
	list, _ := collection[option].([]any)
	entries := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if object, ok := entry.(map[string]any); ok {
			entries = append(entries, object)
		}
	}
	return entries
}
