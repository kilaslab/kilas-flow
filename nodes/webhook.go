package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/conditions"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Executor IDs for the trigger family.
const (
	WebhookExecutorID  = "core.webhook"
	RespondExecutorID  = "core.respondToWebhook"
	ScheduleExecutorID = "core.schedule"
)

// WebhookNodeType and RespondNodeType are needed outside this package to bind
// routes and to find the responding node in an execution result.
const (
	WebhookNodeType     = "kilasflow.webhook"
	RespondNodeType     = "kilasflow.respondToWebhook"
	ScheduleType        = "kilasflow.schedule"
	FormTriggerNodeType = "kilasflow.formTrigger"
)

// Form field kinds, using n8n's own names so an imported form's fields land in
// the same control they had there.
const (
	FormFieldText     = "text"
	FormFieldEmail    = "email"
	FormFieldNumber   = "number"
	FormFieldDate     = "date"
	FormFieldDropdown = "dropdown"
	FormFieldTextarea = "textarea"
	// FormFieldUpload hands its files to the workflow as files. FormFieldFile
	// is the older one, a file inside the item in base64.
	FormFieldUpload = "upload"
	FormFieldFile   = "file"
)

// Webhook authentication modes.
//
// jwtAuth is verified by the inbound boundary from a jwtAuth credential's
// algorithm and key material — the credential names HS/RS/PS/ES and holds the
// secret or public key — so the mode is offered and gated exactly like the
// other two. An n8n endpoint behind a JWT used to arrive here unauthenticated
// and activate, which silently published a protected endpoint; a mode this
// server can verify is what makes refusing that unnecessary.
const (
	WebhookAuthNone   = "none"
	WebhookAuthBasic  = "basicAuth"
	WebhookAuthHeader = "headerAuth"
	WebhookAuthJWT    = "jwtAuth"
	// WebhookAuthHMAC verifies a signature over the request body. Only the
	// API Endpoint node offers it.
	WebhookAuthHMAC = "hmacAuth"
)

// credentialTypesForAuth is the credential each auth mode needs attached.
var credentialTypesForAuth = map[string]string{
	WebhookAuthBasic:  "httpBasicAuth",
	WebhookAuthHeader: "httpHeaderAuth",
	WebhookAuthJWT:    "jwtAuth",
	WebhookAuthHMAC:   "hmacAuth",
}

// authCredentials declares the credential each listed auth mode needs, shown
// only while the node's Authentication parameter names that mode. Without the
// condition the editor offered every type at once, so an endpoint set to None
// or API key still showed a credential picker that did nothing.
func authCredentials(modes ...string) []node.CredentialRequirement {
	requirements := make([]node.CredentialRequirement, 0, len(modes))
	for _, mode := range modes {
		requirements = append(requirements, node.CredentialRequirement{
			Type:        credentialTypesForAuth[mode],
			VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: mode}},
		})
	}
	return requirements
}

// Response modes decide when and with what a webhook request is answered.
const (
	ResponseModeImmediate = "immediate"
	ResponseModeLastNode  = "lastNode"
	ResponseModeNode      = "responseNode"
	// ResponseModeStreaming answers with a server-sent event stream of the
	// text AI nodes generate, then the run's result. API Endpoint only: n8n's
	// Webhook has a mode of the same name with another wire format, and an
	// imported n8n webhook is refused rather than answered in a format its
	// callers do not read.
	ResponseModeStreaming = "streaming"
)

// Response data shapes the body the lastNode mode returns, using n8n's names.
const (
	ResponseDataFirstEntryJSON = "firstEntryJson"
	ResponseDataAllEntries     = "allEntries"
	ResponseDataNone           = "noData"
)

// respondWith values a Respond to Webhook node may take, using n8n's names.
const (
	RespondWithText              = "text"
	RespondWithJSON              = "json"
	RespondWithAllIncomingItems  = "allIncomingItems"
	RespondWithFirstIncomingItem = "firstIncomingItem"
	RespondWithNoData            = "noData"
	RespondWithRedirect          = "redirect"
	RespondWithBinary            = "binary"
	RespondWithJWT               = "jwt"
	// RespondWithEventStream keeps the caller connected to a channel that Send
	// Event nodes publish to. KilasFlow's own; n8n has no such choice.
	RespondWithEventStream = "eventStream"
)

// Where a binary response finds its file, using n8n's names: the item's only
// file, or the binary property the author names.
const (
	ResponseDataSourceAutomatic = "automatic"
	ResponseDataSourceSet       = "set"
)

// defaultResponseFileProperty is the binary property a file response reads
// when the author names none, and the one automatic mode prefers when an item
// carries several: every node that stores a file writes it there by default.
const defaultResponseFileProperty = "data"

func webhookTrigger() node.Definition {
	return withFixedSettings(node.Definition{
		Type: WebhookNodeType,
		// A webhook uses a credential to authenticate callers, not to call out,
		// so only the modes the inbound boundary can verify are offered.
		Credentials: authCredentials(WebhookAuthBasic, WebhookAuthHeader, WebhookAuthJWT),
		Version:     workflow.V(1),
		DisplayName: "Webhook",
		Description: "Starts a workflow when another service sends an HTTP request to its URL.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		// The binding declaration lives with the node rather than at
		// composition, so the extractor never needs to know this type's name.
		Webhook: &node.WebhookDeclaration{
			Name:            "default",
			PathParameter:   "path",
			MethodParameter: "httpMethod",
			Method:          http.MethodPost,
		},
		Icon:      &node.NodeIcon{Light: "builtin:webhook"},
		IconColor: "#8b5cf6",
		Subtitle:  "{{ $parameter.httpMethod }} {{ $parameter.path }}",
		Outputs:   mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "path", Label: "Path", Kind: node.PropertyString, Required: true,
				Description: "A label for this endpoint, for you to recognise it by. The public URL uses an opaque route minted on activation, so several workflows may share a label.",
			},
			{
				// GET is n8n's own default, which is why an n8n export of a GET
				// webhook carries no method at all — and why every such import
				// used to bind POST and answer 404 to its own callers.
				Key: "httpMethod", Label: "HTTP method", Kind: node.PropertyOptions, Required: true, Default: http.MethodGet,
				Options: []node.PropertyOption{
					{Label: "GET", Value: http.MethodGet}, {Label: "POST", Value: http.MethodPost},
					{Label: "PUT", Value: http.MethodPut}, {Label: "PATCH", Value: http.MethodPatch},
					{Label: "DELETE", Value: http.MethodDelete}, {Label: "HEAD", Value: http.MethodHead},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "multipleMethods", Equals: false}},
			},
			{
				Key: "multipleMethods", Label: "Allow multiple HTTP methods", Kind: node.PropertyBoolean, Default: false,
				Description: "Answer several methods on one endpoint.",
			},
			{
				Key: "httpMethods", Label: "HTTP methods", Kind: node.PropertyMultiOptions, Default: []any{http.MethodGet},
				Description: "Every method this endpoint answers. One binding is created per method.",
				Options: []node.PropertyOption{
					{Label: "GET", Value: http.MethodGet}, {Label: "POST", Value: http.MethodPost},
					{Label: "PUT", Value: http.MethodPut}, {Label: "PATCH", Value: http.MethodPatch},
					{Label: "DELETE", Value: http.MethodDelete}, {Label: "HEAD", Value: http.MethodHead},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "multipleMethods", Equals: true}},
			},
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Required: true, Default: WebhookAuthNone,
				Options: []node.PropertyOption{
					{Label: "None", Value: WebhookAuthNone},
					{Label: "Basic auth", Value: WebhookAuthBasic},
					{Label: "Header auth", Value: WebhookAuthHeader},
					{Label: "JWT auth", Value: WebhookAuthJWT},
				},
				Description: "An authenticated endpoint needs a credential of the matching type attached to the node " +
					"before the workflow can be activated.",
			},
			{
				Key: "responseMode", Label: "Respond", Kind: node.PropertyOptions, Required: true, Default: ResponseModeImmediate,
				Options: []node.PropertyOption{
					{Label: "Immediately", Value: ResponseModeImmediate},
					{Label: "When the last node finishes", Value: ResponseModeLastNode},
					{Label: "Using a Respond to Webhook node", Value: ResponseModeNode},
				},
			},
			{
				Key: "responseCode", Label: "Immediate response code", Kind: node.PropertyNumber, Default: 200,
				VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeImmediate}},
			},
			{
				Key: "responseData", Label: "Response data", Kind: node.PropertyOptions, Default: ResponseDataFirstEntryJSON,
				Options: []node.PropertyOption{
					{Label: "First entry (JSON object)", Value: ResponseDataFirstEntryJSON},
					{Label: "All entries (array)", Value: ResponseDataAllEntries},
					{Label: "No data", Value: ResponseDataNone},
				},
				Description: "What the last node's items become in the response body.",
				VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeLastNode}},
			},
			{
				Key: "deliveryIdHeader", Label: "Delivery ID header", Kind: node.PropertyString,
				Description: "Header carrying the sender's own identifier for a delivery, such as X-Webhook-Request-Id. When set, a repeated delivery with the same identifier is answered without running the workflow again. Leave empty to run every request.",
			},
			{
				// n8n's own options collection, key for key, so an imported node's
				// settings land in the same controls and a saved native node
				// means the same thing on both platforms.
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "responseCode", Label: "Response code", Kind: node.PropertyNumber,
						Description: "The status the caller is answered with.",
					},
					{
						Key: "responseData", Label: "Response data", Kind: node.PropertyString,
						Description: "A custom acknowledgement body, sent instead of the default message.",
						VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeImmediate}},
					},
					{
						Key: "responseHeaders", Label: "Response headers", Kind: node.PropertyKeyValue,
						Description: "Headers for the answers of the workflow. A Respond to Webhook node that sets the same header wins.",
						TypeOptions: &node.TypeOptions{RepeatedNames: true},
					},
					{
						Key: "noResponseBody", Label: "No response body", Kind: node.PropertyBoolean, Default: false,
						Description: "Acknowledge with the status and no body at all.",
						VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeImmediate}},
					},
					{
						Key: "allowedOrigins", Label: "Allowed origins (CORS)", Kind: node.PropertyString, Default: "*",
						Description: "Comma-separated origins allowed to call this endpoint from a browser. `*` accepts any.",
					},
					{
						Key: "ipWhitelist", Label: "IP allow-list", Kind: node.PropertyString,
						Description: "Comma-separated addresses or CIDR ranges allowed to call this endpoint. " +
							"Empty accepts every caller. The check uses the connection's own peer address and " +
							"deliberately does not trust X-Forwarded-For, so behind a reverse proxy the list " +
							"should also be enforced there.",
					},
					{
						Key: "ignoreBots", Label: "Ignore bots", Kind: node.PropertyBoolean, Default: false,
						Description: "Deliveries whose User-Agent names a crawler are acknowledged and not run.",
					},
					{
						Key: "rawBody", Label: "Raw body", Kind: node.PropertyBoolean, Default: false,
						Description: "Send the acknowledgement with the body exactly as configured rather than as JSON.",
						VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeImmediate}},
					},
					{
						Key: "receiveFiles", Label: "Receive files", Kind: node.PropertyBoolean, Default: false,
						Description: "Hand a file in the request to the workflow as a file, in the binary property named after its form field, " +
							"or in `data` when the whole body is the file. Off, a file arrives inside the body, in base64.",
					},
					{
						Key: "binaryPropertyName", Label: "File property prefix", Kind: node.PropertyString,
						Description: "With Receive files on: name the files of a form with this prefix and a number, such as `file0` and `file1`, instead of after their form fields.",
					},
				},
			},
			triggerfilter.Property(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     WebhookExecutorID,
		Validate:       validateWebhookConfiguration,
	})
}

func respondToWebhookNode() node.Definition {
	return node.Definition{
		Type:        RespondNodeType,
		Version:     workflow.V(1),
		DisplayName: "Respond to Webhook",
		Description: "Sends the response back to whoever called the Webhook trigger.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:reply"},
		IconColor:   "#8b5cf6",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				// n8n's default is the first incoming item, and an import that
				// omits the parameter (because it holds the default) used to be
				// mapped to an empty text response.
				Key: "respondWith", Label: "Respond with", Kind: node.PropertyOptions, Required: true, Default: RespondWithFirstIncomingItem,
				Options: []node.PropertyOption{
					{Label: "Text", Value: RespondWithText},
					{Label: "JSON", Value: RespondWithJSON},
					{Label: "All incoming items", Value: RespondWithAllIncomingItems},
					{Label: "First incoming item", Value: RespondWithFirstIncomingItem},
					{Label: "No data", Value: RespondWithNoData},
					{Label: "Redirect", Value: RespondWithRedirect},
					{Label: "Binary file", Value: RespondWithBinary},
					{Label: "Event stream", Value: RespondWithEventStream},
				},
			},
			{
				Key: "channel", Label: "Channel", Kind: node.PropertyString,
				Description: "What the caller listens to. The connection stays open, and every event a Send Event node sends to this channel reaches it. " +
					"Whoever gets this answer may listen, so check the caller first and put what is theirs in the name, such as orders- and their id.",
				VisibleWhen: []node.VisibilityCondition{{Key: "respondWith", Equals: RespondWithEventStream}},
			},
			{
				Key: "firstEvent", Label: "First event", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3},
				Description: "Text or JSON sent as soon as the connection is open. Empty sends nothing.",
				VisibleWhen: []node.VisibilityCondition{{Key: "respondWith", Equals: RespondWithEventStream}},
			},
			{Key: "responseCode", Label: "Status code", Kind: node.PropertyNumber, Required: true, Default: 200},
			{
				Key: "responseBody", Label: "Body", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "JSON or text returned to the caller. Supports expressions.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "respondWith", Equals: RespondWithText},
				},
			},
			{
				Key: "responseBodyJSON", Label: "Body", Kind: node.PropertyJSON,
				Description: "The JSON returned to the caller. Supports expressions.",
				VisibleWhen: []node.VisibilityCondition{{Key: "respondWith", Equals: RespondWithJSON}},
			},
			{
				Key: "redirectURL", Label: "Redirect to", Kind: node.PropertyString,
				Description: "Where the caller is sent. With a status code of 200 the answer is a 307, so a " +
					"POST stays a POST. A 302 turns it into a GET in every browser.",
				VisibleWhen: []node.VisibilityCondition{{Key: "respondWith", Equals: RespondWithRedirect}},
			},
			{
				Key: "responseDataSource", Label: "File to send", Kind: node.PropertyOptions, Default: ResponseDataSourceAutomatic,
				Description: "Which of the first item's files is sent. Its type and name become the Content-Type and " +
					"Content-Disposition headers unless you set those headers yourself.",
				Options: []node.PropertyOption{
					{Label: "The item's file (automatic)", Value: ResponseDataSourceAutomatic},
					{Label: "A named binary property", Value: ResponseDataSourceSet},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "respondWith", Equals: RespondWithBinary}},
			},
			{
				Key: "inputFieldName", Label: "Binary property", Kind: node.PropertyString, Default: defaultResponseFileProperty,
				Description: "The binary property of the first item that holds the file to send.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "respondWith", Equals: RespondWithBinary},
					{Key: "responseDataSource", Equals: ResponseDataSourceSet},
				},
			},
			{
				Key: "responseHeaders", Label: "Headers", Kind: node.PropertyKeyValue,
				Description: "Headers of the answer. A name on two rows is sent twice, as two cookies need.",
				TypeOptions: &node.TypeOptions{RepeatedNames: true},
			},
			{
				Key: "responseKey", Label: "Response key", Kind: node.PropertyString,
				Description: "Wrap a JSON response under this key, so the caller receives `{\"key\": …}` rather than " +
					"a bare object or array.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RespondExecutorID,
		Validate:       validateRespondConfiguration,
		ValidateNew:    validateRespondAnswer,
		// The caller is answered once, with the first item or all of them:
		// one item at a time, "all incoming items" would answer with one.
		WholeBatch: true,
	}
}

// formTrigger serves a hosted form and starts the workflow when it is
// submitted.
//
// n8n's own form trigger is a GET that renders a page and a POST that submits
// it, which is why this node binds both methods on one route. It is a trigger
// in its own right rather than a Webhook with a page because the page is the
// point: 9 of the 100 templates in the corpus start from a hosted form, and
// every one of them imported as a blocking placeholder.
//
// Its settings are in the order the person making the form thinks of them:
// what the page says and asks, what happens after, and last who may open it
// and the endpoint underneath, which hardly anybody touches.
func formTrigger() node.Definition {
	fields := formFieldsProperty(nil)
	// A form with no field cannot run, so a new one starts with the field most
	// forms ask first.
	fields.Initial = map[string]any{"values": []any{map[string]any{
		"fieldLabel": "Name", "fieldType": FormFieldText, "requiredField": true,
	}}}
	return withFixedSettings(node.Definition{
		Type:        FormTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Form",
		Description: "Shows a form at the workflow's URL and starts the workflow when someone submits it.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:form"},
		IconColor:   "#8b5cf6",
		Subtitle:    "{{ $parameter.formTitle }}",
		// Both methods on one route: GET renders the page, POST is the
		// submission. The declaration names the parameter so the extractor
		// still holds no node-type knowledge of its own.
		Webhook: &node.WebhookDeclaration{
			Name:            "form",
			PathParameter:   "path",
			MethodParameter: "formMethods",
			Method:          http.MethodPost,
		},
		Credentials: authCredentials(WebhookAuthBasic, WebhookAuthHeader),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "formTitle", Label: "Form title", Kind: node.PropertyString, Required: true, Default: "Form",
			},
			{
				Key: "formDescription", Label: "Form description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2},
				Description: "Shown under the title on the page.",
			},
			fields,
			{
				Key: "responseMode", Label: "Respond", Kind: node.PropertyOptions, Required: true, Default: ResponseModeImmediate,
				Options: []node.PropertyOption{
					{Label: "Immediately", Value: ResponseModeImmediate},
					{Label: "When the last node finishes", Value: ResponseModeLastNode},
					{Label: "Using a Respond to Webhook node", Value: ResponseModeNode},
				},
			},
			{
				Key: "appendAttribution", Label: "Append attribution", Kind: node.PropertyBoolean, Default: true,
				Description: "Add a line naming KilasFlow under the form.",
			},
			typedAnswersProperty(nil),
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				// The thank-you text is there to be filled in from the start.
				// Empty, the visitor reads the usual one in their own language.
				Initial: map[string]any{"responseData": ""},
				Fields: []node.PropertyDefinition{
					{
						Key: "responseData", Label: "Thank-you text", Kind: node.PropertyString,
						TypeOptions: &node.TypeOptions{Rows: 2},
						Description: "What the visitor reads after submitting. Left empty, the page says that the response was recorded. For another page, or to send the visitor to a website, add a Form Page node.",
						VisibleWhen: []node.VisibilityCondition{{Key: "responseMode", Equals: ResponseModeImmediate}},
					},
					{
						Key: "allowedOrigins", Label: "Allowed origins (CORS)", Kind: node.PropertyString, Default: "*",
					},
					{
						Key: "ipWhitelist", Label: "IP allow-list", Kind: node.PropertyString,
						Description: "Comma-separated addresses or CIDR ranges allowed to open and submit this form.",
					},
				},
			},
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Required: true, Default: WebhookAuthNone,
				Options: []node.PropertyOption{
					{Label: "None", Value: WebhookAuthNone},
					{Label: "Basic auth", Value: WebhookAuthBasic},
					{Label: "Header auth", Value: WebhookAuthHeader},
				},
			},
			{
				Key: "path", Label: "Path", Kind: node.PropertyString, Required: true,
				Description: "A label of your own. It is not part of the form's address, which is at the top of this panel.",
			},
			{
				Key: "formMethods", Label: "Methods", Kind: node.PropertyMultiOptions,
				Default: []any{http.MethodGet, http.MethodPost},
				Description: "A form is a GET that renders the page and a POST that submits it. Both are required; " +
					"changing them breaks the form.",
				Options: []node.PropertyOption{
					{Label: "GET", Value: http.MethodGet}, {Label: "POST", Value: http.MethodPost},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     WebhookExecutorID,
		Validate:       validateFormConfiguration,
	})
}

// FormTriggerKind is how the form trigger serves its page and reads the
// submission that page sends back.
//
// The page description is read from the binding on every request rather than
// captured here: a trigger kind is registered once per node type, while a form
// belongs to one workflow, and a captured description would serve the first
// form every workflow activated.
func FormTriggerKind() webhook.TriggerKind {
	return webhook.TriggerKind{
		Shape: webhook.ShapeFormSubmission,
		Files: func(binding repository.WebhookBinding) (webhook.FileNaming, bool) {
			return webhook.FormFiles(webhook.FormFromParameters(binding.Parameters))
		},
		Page: &webhook.HostedPage{
			Form: func(delivery webhook.Delivery) webhook.Form {
				return webhook.FormFromParameters(delivery.Binding.Parameters)
			},
			Submission: func(delivery webhook.Delivery) (map[string]any, error) {
				form := webhook.FormFromParameters(delivery.Binding.Parameters)
				fields := webhook.SubmissionFields(delivery.Body, time.Now())
				if missing := webhook.MissingRequiredFields(form, fields); len(missing) > 0 {
					return nil, fmt.Errorf("these fields are required: %s", strings.Join(missing, ", "))
				}
				webhook.TypedAnswers(form, fields)
				return fields, nil
			},
			Message: func(delivery webhook.Delivery) (string, string) {
				options, _ := delivery.Binding.Parameters["options"].(map[string]any)
				message, _ := options["responseData"].(string)
				if strings.TrimSpace(message) == "" {
					message = "Your response has been recorded."
				}
				return "Form submitted", message
			},
		},
	}
}

func validateFormConfiguration(node workflow.Node) error {
	path := WebhookPath(textParameter(node.Parameters, "path"))
	if path == "" {
		return fmt.Errorf("path is required")
	}
	if strings.TrimSpace(textParameter(node.Parameters, "formTitle")) == "" {
		return fmt.Errorf("a form needs a title; the page renders without one otherwise")
	}
	if len(webhook.FormFromParameters(node.Parameters).Fields) == 0 {
		return fmt.Errorf("a form needs at least one field, or a submission carries nothing")
	}
	methods := map[string]bool{}
	for _, method := range listParameter(node.Parameters["formMethods"]) {
		methods[strings.ToUpper(method)] = true
	}
	if len(methods) == 0 {
		methods[http.MethodGet] = true
		methods[http.MethodPost] = true
	}
	// Both halves are load-bearing: without GET there is no page to fill in,
	// and without POST there is nowhere to submit it.
	if !methods[http.MethodGet] || !methods[http.MethodPost] {
		return fmt.Errorf("a form answers GET (the page) and POST (the submission); both methods are required")
	}
	if err := validateAccessSettings(node.Parameters); err != nil {
		return err
	}
	switch authentication := textParameter(node.Parameters, "authentication"); authentication {
	case "", WebhookAuthNone:
	case WebhookAuthBasic, WebhookAuthHeader:
		required := credentialTypesForAuth[authentication]
		if !hasCredential(node, required) {
			return fmt.Errorf("this form authenticates with %s, so it needs a %s credential attached before it can be activated", authentication, required)
		}
	default:
		return fmt.Errorf("authentication mode is not supported")
	}
	switch textParameter(node.Parameters, "responseMode") {
	case "", ResponseModeImmediate, ResponseModeLastNode, ResponseModeNode:
	default:
		return fmt.Errorf("responseMode is not supported")
	}
	return nil
}

func scheduleTrigger() node.Definition {
	return node.Definition{
		Type:        ScheduleType,
		Version:     workflow.V(1),
		DisplayName: "Schedule",
		Description: "Starts a workflow on a schedule you set, such as every hour or every Monday.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger, node.GroupSchedule},
		Icon:        &node.NodeIcon{Light: "builtin:clock"},
		IconColor:   "#8b5cf6",
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "rule", Label: "Trigger rules", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add interval"},
				// A schedule without a rule can't be switched on, so a new one has the
				// most common, every day, to change. At nine and not at midnight, the
				// hour a rule without one runs at, which is the hour somebody tries.
				Initial: map[string]any{"interval": []any{map[string]any{
					"field": scheduler.FieldDays, "daysInterval": 1, "triggerAtHour": 9, "triggerAtMinute": 0,
				}}},
				Description: "When this workflow runs. Several intervals may be added: \"every weekday at 09:00\" " +
					"and \"the 1st of the month at 06:00\" are two rules on one trigger, not two triggers. " +
					"Times are read in the workflow's timezone, or the server's default when it has none.",
				Groups: []node.PropertyGroup{{
					Key: "interval", Label: "Trigger interval",
					Fields: scheduleIntervalFields(),
				}},
			},
			{
				Key: "cron", Label: "Cron expression (legacy)", Kind: node.PropertyString,
				Description: "Kept for workflows saved before Trigger rules existed. It is used only when no " +
					"rule is set; add a Custom (cron) interval instead.",
				// Shown only where a workflow has one: nothing new is written here.
				DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "cron", Operator: property.OperatorExists}}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ScheduleExecutorID,
		Validate:       validateScheduleConfiguration,
		ValidateNew:    func(n workflow.Node) error { return scheduler.CheckRule(n.Parameters) },
	}
}

// WebhookPath normalizes a configured path to the single form used for routing
// and for the uniqueness constraint.
func WebhookPath(raw string) string {
	return strings.Trim(strings.TrimSpace(raw), "/")
}

func validateWebhookConfiguration(node workflow.Node) error {
	path := WebhookPath(textParameter(node.Parameters, "path"))
	if path == "" {
		return fmt.Errorf("path is required")
	}
	if strings.ContainsAny(path, " ?#") {
		return fmt.Errorf("path must not contain spaces, ?, or #")
	}
	for _, method := range webhookMethods(node.Parameters) {
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
		default:
			return fmt.Errorf("httpMethod %q is not supported", method)
		}
	}
	if err := validateAccessSettings(node.Parameters); err != nil {
		return err
	}
	authentication := textParameter(node.Parameters, "authentication")
	switch authentication {
	case "", WebhookAuthNone:
	case WebhookAuthBasic, WebhookAuthHeader, WebhookAuthJWT:
		// A webhook configured to authenticate but with nothing to check
		// against used to activate and then answer 500 to every caller. Failing
		// at activation names the problem while it can still be fixed.
		required := credentialTypesForAuth[authentication]
		if !hasCredential(node, required) {
			return fmt.Errorf("this webhook authenticates with %s, so it needs a %s credential attached before it can be activated", authentication, required)
		}
	default:
		return fmt.Errorf("authentication mode is not supported")
	}
	switch textParameter(node.Parameters, "responseMode") {
	case "", ResponseModeImmediate, ResponseModeLastNode, ResponseModeNode:
	default:
		return fmt.Errorf("responseMode is not supported")
	}
	return nil
}

// validateAccessSettings refuses a setting that decides who may call an address
// and could not be read as one. The server reads them before any run exists to
// evaluate an expression, and one it cannot read would leave the address open.
func validateAccessSettings(parameters map[string]any) error {
	refuse := func(name string, value any) error {
		if _, isText := value.(string); isText || value == nil {
			return nil
		}
		if expression.IsExpression(value) {
			return fmt.Errorf("%s cannot be an expression: it is read before any run exists to evaluate one", name)
		}
		return fmt.Errorf("%s must be text", name)
	}
	if err := refuse("authentication", parameters["authentication"]); err != nil {
		return err
	}
	options, _ := parameters["options"].(map[string]any)
	if expression.IsExpression(parameters["options"]) {
		return fmt.Errorf("options cannot be an expression: they are read before any run exists to evaluate one")
	}
	for _, key := range []string{"ipWhitelist", "allowedOrigins"} {
		if err := refuse("options."+key, options[key]); err != nil {
			return err
		}
	}
	return nil
}

// withFixedSettings has a trigger refuse the settings that it could only ignore: the
// server answers by them before any run exists, so an expression in one is never
// evaluated. A webhook that answered 200 in place of the status it was given looked like
// one that works. A workflow that was active with such a setting goes on as it was.
func withFixedSettings(definition node.Definition) node.Definition {
	parameters := definition.Parameters
	definition.ValidateNew = func(n workflow.Node) error {
		shown := property.WithDefaults(parameters, n.Parameters)
		if err := fixedSettings(parameters, n.Parameters, shown, ""); err != nil {
			return err
		}
		options, _ := n.Parameters["options"].(map[string]any)
		for _, code := range []struct {
			name  string
			value any
		}{{"options.responseCode", options["responseCode"]}, {"responseCode", n.Parameters["responseCode"]}} {
			if unwritten(code.value) {
				continue
			}
			if _, err := wholeInRange(code.value, code.name, http.StatusOK, 599); err != nil {
				return err
			}
		}
		return checkTriggerFilter(n.Parameters[triggerfilter.ParameterKey])
	}
	return definition
}

// fixedSettings refuses an expression in any of the properties that the form shows.
func fixedSettings(properties []node.PropertyDefinition, values, shown map[string]any, under string) error {
	for _, declared := range properties {
		value, written := values[declared.Key]
		if !written || declared.Key == triggerfilter.ParameterKey || !property.VisibleProperty(declared, shown, "1") {
			continue
		}
		name := under + declared.Key
		if fields, isMap := value.(map[string]any); isMap && declared.Kind == node.PropertyCollection && !expression.IsExpression(value) {
			if err := fixedSettings(declared.Fields, fields, shown, name+"."); err != nil {
				return err
			}
			continue
		}
		if holdsExpression(value) {
			return fmt.Errorf("%s cannot be an expression: it is read before any run exists to evaluate one", name)
		}
	}
	return nil
}

// checkTriggerFilter refuses a filter that no event could be held against: each one was
// answered as filtered out, and the workflow never ran.
func checkTriggerFilter(value any) error {
	declared, isMap := value.(map[string]any)
	if !isMap {
		if value == nil {
			return nil
		}
		return fmt.Errorf("%s must be a conditions object", triggerfilter.ParameterKey)
	}
	filter, err := conditions.Parse(declared)
	if err != nil {
		return fmt.Errorf("%s: %w", triggerfilter.ParameterKey, err)
	}
	for index, condition := range filter.Conditions {
		if !conditions.Supported(condition.Operator) {
			return fmt.Errorf("%s: condition %d has the operator %q for %q, which does not exist", triggerfilter.ParameterKey, index+1, condition.Operator.Operation, condition.Operator.Type)
		}
	}
	return nil
}

// webhookMethods is every method the node answers on, from either the single
// or the multi-method form.
//
// A node with nothing configured is GET, which is n8n's own default.
func webhookMethods(parameters map[string]any) []string {
	if multiple, _ := parameters["multipleMethods"].(bool); multiple {
		methods := make([]string, 0, 2)
		for _, entry := range listParameter(parameters["httpMethods"]) {
			methods = append(methods, strings.ToUpper(entry))
		}
		if len(methods) > 0 {
			return methods
		}
	}
	method := strings.ToUpper(textParameter(parameters, "httpMethod"))
	if method == "" {
		return []string{http.MethodGet}
	}
	return []string{method}
}

// listParameter reads a multi-value parameter as a list of strings.
func listParameter(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		values := make([]string, 0, len(typed))
		for _, entry := range typed {
			if text, ok := entry.(string); ok && strings.TrimSpace(text) != "" {
				values = append(values, strings.TrimSpace(text))
			}
		}
		return values
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return []string{strings.TrimSpace(typed)}
	default:
		return nil
	}
}

// hasCredential reports whether the node references a credential of one type.
func hasCredential(node workflow.Node, credentialType string) bool {
	id, present := node.Credentials[credentialType]
	return present && strings.TrimSpace(id) != ""
}

func validateRespondConfiguration(node workflow.Node) error {
	switch with := textParameter(node.Parameters, "respondWith"); with {
	case "", RespondWithText, RespondWithJSON, RespondWithAllIncomingItems,
		RespondWithFirstIncomingItem, RespondWithNoData:
	case RespondWithRedirect:
		if statementText(node.Parameters, "redirectURL") == "" {
			return fmt.Errorf("a redirect response needs a URL to redirect to")
		}
	case RespondWithEventStream:
		if err := validateChannel(node.Parameters["channel"]); err != nil {
			return err
		}
		if code := int(numberValue(node.Parameters["responseCode"])); !expression.IsExpression(node.Parameters["responseCode"]) && code != 0 && code != http.StatusOK {
			return errEventStreamStatus
		}
	case RespondWithBinary:
		switch source := textParameter(node.Parameters, "responseDataSource"); source {
		case "", ResponseDataSourceAutomatic:
		case ResponseDataSourceSet:
			if !expression.IsExpression(node.Parameters["inputFieldName"]) && strings.TrimSpace(textParameter(node.Parameters, "inputFieldName")) == "" {
				return fmt.Errorf("a binary response from a named property needs the property's name")
			}
		default:
			return fmt.Errorf("responseDataSource %q is not supported; use %q or %q",
				source, ResponseDataSourceAutomatic, ResponseDataSourceSet)
		}
	case RespondWithJWT:
		return fmt.Errorf("this node cannot answer with a signed JWT; sign the token in a JWT node and respond with text")
	default:
		return fmt.Errorf("respondWith %q is not supported", with)
	}
	// A status built from an expression is only knowable at run time; the
	// executor re-checks the resolved value.
	if expression.IsExpression(node.Parameters["responseCode"]) {
		return nil
	}
	code := int(numberValue(node.Parameters["responseCode"]))
	if code == 0 {
		return nil
	}
	if code < 100 || code > 599 {
		return fmt.Errorf("responseCode must be a valid HTTP status")
	}
	return nil
}

// validateRespondAnswer refuses an answer that could only go out as another one.
func validateRespondAnswer(n workflow.Node) error {
	if code := n.Parameters["responseCode"]; !unwritten(code) && code != 0.0 {
		if _, err := wholeInRange(code, "responseCode", http.StatusOK, 599); err != nil {
			return err
		}
	}
	body, isText := n.Parameters["responseBodyJSON"].(string)
	if isText && textParameter(n.Parameters, "respondWith") == RespondWithJSON && strings.TrimSpace(body) != "" && !json.Valid([]byte(body)) {
		return fmt.Errorf("responseBodyJSON is not valid JSON; to send it as it is, set Respond with to Text")
	}
	return nil
}

// respondStatus is the status of an answer. One that an expression was to give and did
// not fails: a 200 in its place tells the caller that all is well.
func respondStatus(authored, resolved any, redirects bool) (int, error) {
	code := int(numberValue(resolved))
	if expression.IsExpression(authored) {
		if strings.TrimSpace(textValue(resolved, "")) == "" {
			return 0, fmt.Errorf("responseCode is an expression that came out empty; check the field it reads")
		}
		var err error
		if code, err = wholeInRange(resolved, "responseCode", http.StatusOK, 599); err != nil {
			return 0, err
		}
	}
	if redirects && (code == 0 || code == http.StatusOK) {
		// A redirect with a 200 is not a redirect, and 200 is what the form starts
		// with. n8n defaults this one too rather than leaving a browser on a blank
		// page, and its default code is 307: a 302 rewrites a POST into a GET.
		return http.StatusTemporaryRedirect, nil
	}
	if code == 0 {
		return http.StatusOK, nil
	}
	if code < 100 || code > 599 {
		return 0, fmt.Errorf("responseCode %d is not a valid HTTP status", code)
	}
	return code, nil
}

// scheduleIntervalFields is n8n's interval form, field for field.
//
// Each unit's own "every N" field is shown only for that unit, and the
// trigger-at fields are shared across the units that use them, which is how
// n8n's own form behaves — so an imported node's stored parameters land in
// controls with the same names and the user sees what they saw there.
func scheduleIntervalFields() []node.PropertyDefinition {
	shownFor := func(fields ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(fields))
		for _, field := range fields {
			conditions = append(conditions, node.VisibilityCondition{Key: "field", Equals: field})
		}
		return conditions
	}
	return []node.PropertyDefinition{
		{
			Key: "field", Label: "Trigger interval", Kind: node.PropertyOptions, Default: scheduler.FieldDays,
			Options: []node.PropertyOption{
				{Label: "Seconds", Value: scheduler.FieldSeconds},
				{Label: "Minutes", Value: scheduler.FieldMinutes},
				{Label: "Hours", Value: scheduler.FieldHours},
				{Label: "Days", Value: scheduler.FieldDays},
				{Label: "Weeks", Value: scheduler.FieldWeeks},
				{Label: "Months", Value: scheduler.FieldMonths},
				{Label: "Custom (cron)", Value: scheduler.FieldCronExpression},
			},
		},
		{
			Key: "secondsInterval", Label: "Seconds between triggers", Kind: node.PropertyNumber, Default: 30,
			Description: "This server looks for due schedules every " + scheduler.TickResolution.String() +
				", so an interval shorter than that fires once per check rather than more often.",
			VisibleWhen: shownFor(scheduler.FieldSeconds),
		},
		{
			Key: "minutesInterval", Label: "Minutes between triggers", Kind: node.PropertyNumber, Default: 5,
			Description: "Numbers that fit into an hour, such as 5, 15 and 30, are counted from each full hour. Others, such as 45, are counted from the last run.",
			VisibleWhen: shownFor(scheduler.FieldMinutes),
		},
		{
			Key: "hoursInterval", Label: "Hours between triggers", Kind: node.PropertyNumber, Default: 1,
			Description: "2, 3, 4, 6, 8 and 12 are counted from midnight. Other numbers don't fit into a day and are counted from the last run.",
			VisibleWhen: shownFor(scheduler.FieldHours),
		},
		{
			Key: "daysInterval", Label: "Days between triggers", Kind: node.PropertyNumber, Default: 1,
			Description: "Counted from the first run, which is at the next of these times after you publish.",
			VisibleWhen: shownFor(scheduler.FieldDays),
		},
		{
			Key: "weeksInterval", Label: "Weeks between triggers", Kind: node.PropertyNumber, Default: 1,
			Description: "Counted from the week of the first run, which is on the next of these days after you publish. Weeks begin on Sunday.",
			VisibleWhen: shownFor(scheduler.FieldWeeks),
		},
		{
			Key: "monthsInterval", Label: "Months between triggers", Kind: node.PropertyNumber, Default: 1,
			Description: "2, 3, 4, 6 and 12 are counted from January: 3 is January, April, July and October. Other numbers don't fit into a year and are counted from the last run.",
			VisibleWhen: shownFor(scheduler.FieldMonths),
		},
		{
			Key: "triggerAtDayOfMonth", Label: "Trigger at day of month", Kind: node.PropertyNumber, Default: 1,
			Description: "1 to 31. A month without that day is skipped rather than moved.",
			VisibleWhen: shownFor(scheduler.FieldMonths),
		},
		{
			Key: "triggerAtDay", Label: "Trigger on weekdays", Kind: node.PropertyMultiOptions, Default: []any{float64(0)},
			Options: []node.PropertyOption{
				{Label: "Sunday", Value: "0"}, {Label: "Monday", Value: "1"}, {Label: "Tuesday", Value: "2"},
				{Label: "Wednesday", Value: "3"}, {Label: "Thursday", Value: "4"}, {Label: "Friday", Value: "5"},
				{Label: "Saturday", Value: "6"},
			},
			VisibleWhen: shownFor(scheduler.FieldWeeks),
		},
		{
			Key: "triggerAtHour", Label: "Trigger at hour", Kind: node.PropertyNumber, Default: 0,
			Description: "0 to 23, in the workflow's timezone.",
			VisibleWhen: shownFor(scheduler.FieldDays, scheduler.FieldWeeks, scheduler.FieldMonths),
		},
		{
			Key: "triggerAtMinute", Label: "Trigger at minute", Kind: node.PropertyNumber, Default: 0,
			Description: "0 to 59.",
			VisibleWhen: shownFor(scheduler.FieldHours, scheduler.FieldDays, scheduler.FieldWeeks, scheduler.FieldMonths),
		},
		{
			Key: "expression", Label: "Expression", Kind: node.PropertyString, Default: "0 * * * *",
			Description: "Five-field cron, or six with a leading seconds field.",
			VisibleWhen: shownFor(scheduler.FieldCronExpression),
		},
	}
}

func validateScheduleConfiguration(n workflow.Node) error {
	intervals := scheduler.NodeIntervals(n.Parameters)
	if len(intervals) == 0 {
		return fmt.Errorf("a schedule needs at least one trigger rule")
	}
	for index, interval := range intervals {
		if err := interval.Validate(); err != nil {
			// Numbered from one and named by unit, because a rule with four
			// intervals gives "interval 3" nothing to match against otherwise.
			return fmt.Errorf("trigger rule %d (%s): %w", index+1, interval.Field, err)
		}
	}
	return nil
}

// textParameter reads a fixed string parameter, treating an expression marker
// as absent because a trigger's routing configuration must be knowable before
// any execution exists to evaluate against.
func textParameter(parameters map[string]any, key string) string {
	value, _ := parameters[key].(string)
	return value
}

// executeWebhook emits the inbound request as the trigger item. The payload was
// already assembled and redacted at the HTTP boundary.
func executeWebhook(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	item, err := requestItem(ir, request)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return workflow.NodeOutput{{item}}, nil
}

// webhookFiles is whether a webhook's author asked for files as files, and the
// prefix they are named with. n8n's Webhook always does; one saved here before
// the option existed reads them from the body, in base64.
func webhookFiles(binding repository.WebhookBinding) (webhook.FileNaming, bool) {
	options, _ := binding.Parameters["options"].(map[string]any)
	receives, _ := options["receiveFiles"].(bool)
	prefix, _ := options["binaryPropertyName"].(string)
	return webhook.FileNaming{Prefix: strings.TrimSpace(prefix)}, receives
}

// requestItem puts the files a request brought on its item, when it brought any.
// The boundary stored them under this execution before it queued it and the
// input names them, as for a chat message (see chatTriggerItem). Only a run the
// boundary queued, or a retry of one, names files this way.
func requestItem(ir workflow.IRNode, request engine.Request) (workflow.Item, error) {
	raw, present := request.Input.JSON[chatfiles.RequestKey]
	if !present || (ir.Type != WebhookNodeType && ir.Type != APIEndpointNodeType && ir.Type != FormTriggerNodeType) ||
		request.Execution.Mode != string(execution.TriggerWebhook) {
		return request.Input, nil
	}
	entries, isList := raw.([]any)
	if !isList {
		return workflow.Item{}, fmt.Errorf("the request's files arrived in a shape this trigger cannot read")
	}
	if request.Binaries == nil {
		return workflow.Item{}, fmt.Errorf("this server has no binary storage (binary.root), so the files sent with this request cannot be read")
	}
	fields := maps.Clone(request.Input.JSON)
	delete(fields, chatfiles.RequestKey)
	binaries := make(map[string]workflow.BinaryRef, len(entries))
	for index, entry := range entries {
		file, ok := chatfiles.Read(entry)
		if !ok || file.ID == "" || file.Property == "" {
			return workflow.Item{}, fmt.Errorf("file %d of the request could not be read", index+1)
		}
		reference, err := chatFileReference(request.Binaries, file)
		if err != nil {
			return workflow.Item{}, fmt.Errorf("file %d of the request: %w", index+1, err)
		}
		binaries[file.Property] = reference
	}
	return workflow.Item{JSON: fields, Binary: binaries}, nil
}

// executeSchedule emits the scheduled fire time as the trigger item.
func executeSchedule(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{request.Input}}, nil
}

// executeRespond shapes the HTTP response and passes items through unchanged.
//
// The response is data on the item, not a side effect: the node cannot write
// to a connection it does not own, and the HTTP boundary decides whether a
// response is still wanted once the run completes.
func executeRespond(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}

	out := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		// Resolved per item, like every other node: a response body that reads
		// `{{ $json.id }}` must see the item that reached this node, not the
		// unevaluated template.
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		with := textValue(parameters["respondWith"], RespondWithFirstIncomingItem)
		code := 0
		if index == 0 {
			if code, err = respondStatus(ir.Parameters["responseCode"], parameters["responseCode"], with == RespondWithRedirect); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		headers, repeated := respondHeaders(mapValue(ir.Parameters["responseHeaders"]), mapValue(parameters["responseHeaders"]))

		var body, channel string
		var file *workflow.BinaryRef
		if with == RespondWithEventStream {
			// The first event is the answer's body, so that whoever reads the
			// answer without staying connected still gets it.
			if index == 0 {
				if channel, body, err = respondStream(parameters, code); err != nil {
					return nil, fmt.Errorf("node %q: %w", ir.Name, err)
				}
			}
		} else if with == RespondWithBinary {
			// Only the first item answers, so only its file is looked for: a
			// later item without one must not fail a response it takes no
			// part in.
			if index == 0 {
				reference, err := respondFile(parameters, item, request.Binaries)
				if err != nil {
					return nil, fmt.Errorf("node %q: %w", ir.Name, err)
				}
				fileHeaders(headers, reference)
				file = &reference
			}
		} else if index == 0 {
			// Built for the item that answers and no other: "all incoming
			// items" is the whole stream, and encoding it once per item made
			// the node's cost the square of its input.
			if body, err = respondBody(with, parameters, chainParameterSet(ir.Parameters["responseBodyJSON"]), items, item); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			if with == RespondWithRedirect {
				address := strings.TrimSpace(textValue(parameters["redirectURL"], ""))
				if address == "" {
					return nil, fmt.Errorf("node %q: redirectURL is an expression that came out empty; check the field it reads", ir.Name)
				}
				// Under any spelling: the redirect's own address is the answer,
				// not one the header list names in lower case.
				for name := range headers {
					if strings.EqualFold(name, "Location") {
						delete(headers, name)
					}
				}
				headers["Location"] = address
			}
			if body, err = wrapResponseKey(body, textValue(parameters["responseKey"], "")); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}

		// The items pass through unchanged. The response is *not* written onto
		// them: n8n's Respond node hands its input on as it received it, and a
		// `$response` field leaked into every downstream node's `$json` and into
		// the stored execution output.
		out = append(out, passItem(item))

		// The first item's response is the one the caller receives, which is
		// what n8n does with several items, so only it is published.
		if index == 0 {
			if err := holdAnswer(ctx, len(body)); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			response := map[string]any{"statusCode": float64(code), "headers": headers, "body": body}
			if len(repeated) > 0 {
				response[webhook.RepeatedHeadersKey] = repeated
			}
			if file != nil {
				// The reference, never the bytes: this detail is persisted with
				// the node's trace row and relayed as an event, and the HTTP
				// boundary streams the contents from the binary store itself.
				response["binary"] = file
			}
			if channel != "" {
				response["channel"] = channel
			}
			detail, err := json.Marshal(response)
			if err != nil {
				return nil, fmt.Errorf("node %q: encode the response: %w", ir.Name, err)
			}
			// An event rather than item data, so the HTTP boundary can answer
			// the caller the moment this node runs while the rest of the graph
			// keeps going. The runner also captures this event and writes it
			// with the node's own trace row, which is how a boundary in another
			// process — one that never sees the event, because the relay
			// carries identifiers rather than data — still answers correctly.
			request.Events.Emit(engine.NodeEvent{NodeID: ir.ID, Name: engine.ResponseEventName, Detail: detail})
		}
	}
	return workflow.NodeOutput{out}, nil
}

// largeAnswer is from how much text on an answer is asked for.
const largeAnswer = 256 << 10

// holdAnswer asks for the memory of a large answer: the run has it as its
// response until it is written, beside the one the caller is sent.
func holdAnswer(ctx context.Context, size int) error {
	if size < largeAnswer {
		return nil
	}
	account, bytes := runmemory.From(ctx), int64(size)
	return account.Need(ctx, runmemory.Ask{Data: 2 * bytes, Save: account.Saving(0, bytes)})
}

// respondHeaders reads the node's header list: one value of every name, and
// all the values of each name that is sent several times.
//
// A name is given twice as a list under it, which is how the editor and the n8n
// importer store it, or under two spellings. Whether a value is such a list is
// read from what the author saved, texts and expressions: an expression that
// comes out as a list, and a list of numbers or objects, have always been sent as
// their JSON text, and still are. Set-Cookie is the exception, because JSON text
// is no cookie: there a list is one cookie each, and an empty value none.
func respondHeaders(saved, resolved map[string]any) (headers map[string]any, repeated map[string][]string) {
	headers = map[string]any{}
	values, spelled := map[string][]string{}, map[string]string{}
	names := make([]string, 0, len(resolved))
	for name := range resolved {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		canonical := http.CanonicalHeaderKey(name)
		if _, seen := spelled[canonical]; !seen {
			spelled[canonical] = name
		}
		list, isList := resolved[name].([]any)
		if canonical == "Set-Cookie" {
			values[canonical] = append(values[canonical], cookieTexts(resolved[name])...)
			continue
		}
		if !isList || !listsValues(saved[name]) {
			list = []any{resolved[name]}
		}
		for _, value := range list {
			values[canonical] = append(values[canonical], textValue(value, ""))
		}
	}
	for canonical, list := range values {
		if len(list) == 0 {
			continue
		}
		name := spelled[canonical]
		headers[name] = list[len(list)-1]
		if len(list) > 1 && !webhook.SentOnce(name) {
			if repeated == nil {
				repeated = map[string][]string{}
			}
			repeated[name] = list
		}
	}
	return headers, repeated
}

// listsValues reports whether a saved header value is several values: a list of
// texts and expressions, which is what a name on several rows is stored as.
func listsValues(saved any) bool {
	list, _ := saved.([]any)
	for _, value := range list {
		if _, text := value.(string); !text && !expression.IsExpression(value) {
			return false
		}
	}
	return len(list) > 0
}

// cookieTexts are the cookies in a Set-Cookie value: one, or a list, where a row
// may itself come out as a list.
func cookieTexts(value any) []string {
	if list, isList := value.([]any); isList {
		var cookies []string
		for _, item := range list {
			cookies = append(cookies, cookieTexts(item)...)
		}
		return cookies
	}
	if text := textValue(value, ""); strings.TrimSpace(text) != "" {
		return []string{text}
	}
	return nil
}

// wrapResponseKey wraps a JSON response under the key the node names.
//
// n8n's `responseKey` option exists so a caller receives `{"data": […]}` rather
// than a bare array, which several frontends require. A body that is not JSON is
// left alone: wrapping text in a JSON envelope is not what the option means.
func wrapResponseKey(body, key string) (string, error) {
	if strings.TrimSpace(key) == "" || strings.TrimSpace(body) == "" || !json.Valid([]byte(body)) {
		return body, nil
	}
	wrapped, err := json.Marshal(map[string]json.RawMessage{key: json.RawMessage(body)})
	if err != nil {
		return "", fmt.Errorf("wrap the response under %q: %w", key, err)
	}
	return string(wrapped), nil
}

// respondFile picks the file a binary response sends and checks that this run
// holds its contents.
//
// Automatic mode takes the item's only file. An item with several sends the
// one under "data" when there is one, the property every file-producing node
// writes by default; otherwise it is refused rather than guessed at, because
// an item's properties have no order and the wrong file would answer 200.
func respondFile(parameters map[string]any, item workflow.Item, store engine.BinaryStore) (workflow.BinaryRef, error) {
	property := ""
	switch source := textValue(parameters["responseDataSource"], ResponseDataSourceAutomatic); source {
	case "", ResponseDataSourceAutomatic:
		switch names := sortedBinaryNames(item); {
		case len(names) == 0:
			return workflow.BinaryRef{}, fmt.Errorf("the first item carries no file to respond with; " +
				"put one on it (an HTTP Request set to return a file, or Convert to File) before this node")
		case len(names) == 1:
			property = names[0]
		default:
			if _, found := item.Binary[defaultResponseFileProperty]; !found {
				return workflow.BinaryRef{}, fmt.Errorf("the first item carries several files (%s); "+
					"set File to send to a named binary property", strings.Join(names, ", "))
			}
			property = defaultResponseFileProperty
		}
	case ResponseDataSourceSet:
		var err error
		if property, err = fileField(parameters, "inputFieldName"); err != nil {
			return workflow.BinaryRef{}, err
		}
		if _, found := item.Binary[property]; !found {
			names := sortedBinaryNames(item)
			if len(names) == 0 {
				return workflow.BinaryRef{}, fmt.Errorf("the first item has no binary property %q: it carries no file at all", property)
			}
			return workflow.BinaryRef{}, fmt.Errorf("the first item has no binary property %q; it carries %s",
				property, strings.Join(names, ", "))
		}
	default:
		return workflow.BinaryRef{}, fmt.Errorf("responseDataSource %q is not supported", source)
	}
	reference := item.Binary[property]
	if store == nil {
		return workflow.BinaryRef{}, binary.ErrNotConfigured
	}
	// Opened here, not only at the boundary, so a file this run does not hold
	// fails the run with a reason instead of surfacing as a bare 500 to a
	// caller who cannot see why.
	contents, stored, err := store.Get(reference.ID)
	if errors.Is(err, binary.ErrNotFound) {
		return workflow.BinaryRef{}, fmt.Errorf("the file in binary property %q is not held by this run "+
			"(it came from pinned data or another execution), so it cannot be sent", property)
	}
	if err != nil {
		return workflow.BinaryRef{}, fmt.Errorf("read the file in binary property %q: %w", property, err)
	}
	_ = contents.Close()
	// The item's name and type win: a node that renamed or retyped the file
	// changed the reference on the item, not the stored copy. The size is the
	// store's, because it is what the boundary will actually send.
	if reference.FileName == "" {
		reference.FileName = stored.FileName
	}
	if reference.MediaType == "" {
		reference.MediaType = stored.MediaType
	}
	reference.Size = stored.Size
	return reference, nil
}

// sortedBinaryNames lists an item's binary properties in a stable order.
func sortedBinaryNames(item workflow.Item) []string {
	names := make([]string, 0, len(item.Binary))
	for name := range item.Binary {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// fileHeaders describes the file in the response's headers, leaving alone any
// the author set: a header named in the node's own list is the author's choice.
func fileHeaders(headers map[string]any, reference workflow.BinaryRef) {
	if !hasHeader(headers, "Content-Type") {
		contentType := "application/octet-stream"
		if _, _, err := mime.ParseMediaType(reference.MediaType); err == nil {
			contentType = reference.MediaType
		}
		headers["Content-Type"] = contentType
	}
	if !hasHeader(headers, "Content-Disposition") {
		// Always an attachment: the sandbox stops a browser rendering the
		// file inline anyway, and a download is what the caller gets either
		// way. The name rides along only when the file has one;
		// FormatMediaType encodes a name outside ASCII as RFC 2231 asks and
		// answers empty for one it cannot carry, which leaves the name off.
		disposition := "attachment"
		if name := strings.TrimSpace(reference.FileName); name != "" {
			if named := mime.FormatMediaType("attachment", map[string]string{"filename": reference.FileName}); named != "" {
				disposition = named
			}
		}
		headers["Content-Disposition"] = disposition
	}
}

// hasHeader reports whether the author's headers name one, in any case.
func hasHeader(headers map[string]any, name string) bool {
	for key := range headers {
		if strings.EqualFold(strings.TrimSpace(key), name) {
			return true
		}
	}
	return false
}

// respondBody renders the response body for one respondWith choice.
//
// The whole item stream is available, not only the item being written, because
// two of n8n's choices are about the stream rather than the item: "all incoming
// items" is the array and "first incoming item" is the first of it regardless
// of which item this iteration is on. written is whether the node has a JSON body.
func respondBody(with string, parameters map[string]any, written bool, items []workflow.Item, item workflow.Item) (string, error) {
	switch with {
	case "":
		// n8n's default, and what an import of a node holding the default
		// arrives as.
		return respondBody(RespondWithFirstIncomingItem, parameters, written, items, item)
	case RespondWithText:
		return textValue(parameters["responseBody"], ""), nil
	case RespondWithJSON:
		// The text field is for a node saved before respondWith existed, which
		// put its JSON there. Beside a JSON field it is a text from before the
		// choice was changed, and no answer to an expression that found nothing.
		if written {
			return textValue(parameters["responseBodyJSON"], ""), nil
		}
		return textValue(parameters["responseBody"], ""), nil
	case RespondWithAllIncomingItems:
		payload := make([]map[string]any, 0, len(items))
		for _, incoming := range items {
			payload = append(payload, jsonOf(incoming))
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return "", fmt.Errorf("encode the incoming items: %w", err)
		}
		return string(encoded), nil
	case RespondWithFirstIncomingItem:
		first := item
		if len(items) > 0 {
			first = items[0]
		}
		encoded, err := json.Marshal(jsonOf(first))
		if err != nil {
			return "", fmt.Errorf("encode the first incoming item: %w", err)
		}
		return string(encoded), nil
	case RespondWithNoData, RespondWithRedirect:
		// A redirect's meaning is in its Location header; a body would be
		// dead weight the caller never sees.
		return "", nil
	default:
		return "", fmt.Errorf("respondWith %q is not supported", with)
	}
}

func jsonOf(item workflow.Item) map[string]any {
	if item.JSON == nil {
		return map[string]any{}
	}
	return item.JSON
}
