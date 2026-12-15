package nodes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	WhatsAppExecutorID = "core.whatsApp"
	WhatsAppNodeType   = "kilasflow.whatsApp"
	// WhatsAppCredentialType is n8n's own name for the Cloud API credential.
	WhatsAppCredentialType = "whatsAppApi"
	// whatsAppAPIRoot is the only address the WhatsApp node calls: Meta's
	// Graph API at a pinned version. Meta serves a retired version from the
	// oldest one still available, so an old pin keeps working; a pin newer
	// than the app supports would not.
	whatsAppAPIRoot = "https://graph.facebook.com/v21.0"
)

// whatsAppMediaTypes are the message types that carry one media object.
var whatsAppMediaTypes = map[string]bool{"image": true, "video": true, "audio": true, "document": true}

func whatsAppNode() node.Definition {
	send := []node.VisibilityCondition{{Key: "operation", Equals: "send"}}
	return node.Definition{
		Type:        WhatsAppNodeType,
		Version:     workflow.V(1),
		DisplayName: "WhatsApp Business Cloud",
		Description: "Sends WhatsApp messages through Meta's Cloud API: text, media by link or ID, a location, or an approved template with text variables. Media upload and Send and Wait are not in this slice.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:message-circle-more"},
		IconColor:   "#25d366",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: WhatsAppCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "message",
				Options: []node.PropertyOption{{Label: "Message", Value: "message"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "sendTemplate",
				Options: []node.PropertyOption{
					{Label: "Send", Value: "send"},
					{Label: "Send Template", Value: "sendTemplate"},
				},
				Description: "A template can start a conversation; a free-form message is only delivered inside the 24 hours after the recipient last wrote.",
			},
			{
				Key: "phoneNumberId", Label: "Sender Phone Number ID", Kind: node.PropertyString, Required: true,
				Description: "The Phone number ID from the app's WhatsApp, API Setup page. It is an ID, not the phone number itself.",
			},
			{
				Key: "recipientPhoneNumber", Label: "Recipient's Phone Number", Kind: node.PropertyString, Required: true,
				Description: "With the country code, for example +62 812 3456 789. Spaces, dashes, brackets and the plus sign are removed before sending.",
			},
			{
				Key: "messageType", Label: "Message Type", Kind: node.PropertyOptions, Default: "text", VisibleWhen: send,
				Options: []node.PropertyOption{
					{Label: "Text", Value: "text"},
					{Label: "Image", Value: "image"},
					{Label: "Video", Value: "video"},
					{Label: "Audio", Value: "audio"},
					{Label: "Document", Value: "document"},
					{Label: "Location", Value: "location"},
				},
			},
			{
				Key: "textBody", Label: "Text Body", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 4},
				VisibleWhen: []node.VisibilityCondition{{Key: "messageType", Equals: "text"}},
			},
			{
				Key: "mediaPath", Label: "Take Media From", Kind: node.PropertyOptions, Default: "useMediaLink",
				Options: []node.PropertyOption{
					{Label: "Link", Value: "useMediaLink"},
					{Label: "WhatsApp Media ID", Value: "useMediaId"},
				},
				VisibleWhen: []node.VisibilityCondition{
					{Key: "messageType", Equals: "image"}, {Key: "messageType", Equals: "video"},
					{Key: "messageType", Equals: "audio"}, {Key: "messageType", Equals: "document"},
				},
			},
			{
				Key: "mediaLink", Label: "Link", Kind: node.PropertyString,
				Description: "A public HTTPS address Meta can fetch the media from.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mediaPath", Equals: "useMediaLink"}},
			},
			{
				Key: "mediaId", Label: "Media ID", Kind: node.PropertyString,
				Description: "The ID of media already uploaded to WhatsApp.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mediaPath", Equals: "useMediaId"}},
			},
			{
				Key: "latitude", Label: "Latitude", Kind: node.PropertyNumber,
				VisibleWhen: []node.VisibilityCondition{{Key: "messageType", Equals: "location"}},
			},
			{
				Key: "longitude", Label: "Longitude", Kind: node.PropertyNumber,
				VisibleWhen: []node.VisibilityCondition{{Key: "messageType", Equals: "location"}},
			},
			{
				Key: "template", Label: "Template", Kind: node.PropertyString,
				Description: "An approved template's name and language code, joined by a bar: hello_world|en_US.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "sendTemplate"}},
			},
			{
				Key: "components", Label: "Components", Kind: node.PropertyJSON,
				Description: "The template's variables, as `{\"component\": [{\"type\": \"body\", \"bodyParameters\": {\"parameter\": [{\"type\": \"text\", \"text\": \"…\"}]}}]}`. Body and header components with text parameters, and a header image by link, are sent.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "sendTemplate"}},
			},
			{
				Key: "additionalFields", Label: "Additional Fields", Kind: node.PropertyCollection, VisibleWhen: send,
				Fields: []node.PropertyDefinition{
					{Key: "previewUrl", Label: "Show URL Previews", Kind: node.PropertyBoolean, Default: false,
						Description: "Text messages only."},
					{Key: "mediaCaption", Label: "Caption", Kind: node.PropertyString,
						Description: "Image, video and document messages."},
					{Key: "mediaFilename", Label: "Filename", Kind: node.PropertyString,
						Description: "Document messages: the name the recipient sees."},
					{Key: "nameAndAddress", Label: "Name and Address", Kind: node.PropertyJSON,
						Description: "Location messages: `{\"name\": \"…\", \"address\": \"…\"}`."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     WhatsAppExecutorID,
		Validate:       validateWhatsApp,
	}
}

// WhatsAppSupports reports whether this node runs a resource and operation.
// The importer asks before it maps a node here.
func WhatsAppSupports(resource, operation string) bool {
	return resource == "message" && (operation == "send" || operation == "sendTemplate")
}

// WhatsAppSendsType reports whether Send carries a message type.
func WhatsAppSendsType(messageType string) bool {
	return messageType == "text" || messageType == "location" || whatsAppMediaTypes[messageType]
}

func validateWhatsApp(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource := strings.TrimSpace(textValue(n.Parameters["resource"], "message"))
	operation := strings.TrimSpace(textValue(n.Parameters["operation"], "sendTemplate"))
	if !WhatsAppSupports(resource, operation) {
		return fmt.Errorf("the WhatsApp node does not implement %s: %s; it sends messages and templates", resource, operation)
	}
	return nil
}

// WhatsAppExecutor runs the WhatsApp Business Cloud node.
type WhatsAppExecutor struct {
	api *chatAPI
}

// NewWhatsAppExecutor builds the WhatsApp action node over the egress policy.
func NewWhatsAppExecutor(policy safehttp.Policy) *WhatsAppExecutor {
	return &WhatsAppExecutor{api: newChatAPI("WhatsApp", whatsAppAPIRoot, policy)}
}

func (executor *WhatsAppExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		resource, operation := chatOperation(resolved, "message", "sendTemplate")
		if !WhatsAppSupports(resource, operation) {
			return nil, unsupportedChatOperation(resolved, "WhatsApp", resource, operation)
		}
		sender := strings.TrimSpace(textValue(resolved.Parameters["phoneNumberId"], ""))
		if sender == "" {
			return nil, fmt.Errorf("node %q: the sender phone number ID is required", resolved.Name)
		}
		recipient := whatsAppRecipient(textValue(resolved.Parameters["recipientPhoneNumber"], ""))
		if recipient == "" {
			return nil, fmt.Errorf("node %q: the recipient's phone number is required", resolved.Name)
		}
		message := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": recipient}
		var err error
		if operation == "sendTemplate" {
			err = whatsAppTemplate(resolved, message)
		} else {
			err = whatsAppContent(resolved, message)
		}
		if err != nil {
			return nil, err
		}

		contents, response, err := executor.api.call(ctx, request, resolved, WhatsAppCredentialType,
			http.MethodPost, "/"+url.PathEscape(sender)+"/messages", nil, message)
		if err != nil {
			return nil, err
		}
		if response.StatusCode >= 300 {
			return nil, executor.api.statusError(resolved, request, "sending a message", response, contents)
		}
		answer, err := executor.api.decodeObject(resolved, contents)
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
	})
}

// whatsAppRecipient strips what people type around a phone number and the
// Cloud API does not take.
func whatsAppRecipient(raw string) string {
	return strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "+", "").Replace(strings.TrimSpace(raw))
}

// whatsAppContent writes a free-form message of the node's message type.
func whatsAppContent(ir workflow.IRNode, message map[string]any) error {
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
		default:
			return fmt.Errorf("node %q: this server's WhatsApp node sends media by link or by media ID, not from %q; upload the file to WhatsApp first and send its media ID", ir.Name, source)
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
		location := map[string]any{
			"latitude":  numberValue(ir.Parameters["latitude"]),
			"longitude": numberValue(ir.Parameters["longitude"]),
		}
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

// WhatsAppComponentRefusal names why a template component, in n8n's shape, is
// not one this node sends, or is empty when it is. A template's variables
// travel as components, and one sent with a variable missing is delivered
// with its placeholder unfilled, so a component this node cannot build in
// full is refused rather than skipped. The importer asks the same question.
func WhatsAppComponentRefusal(component map[string]any) string {
	kind := strings.TrimSpace(textValue(component["type"], "body"))
	if kind != "body" && kind != "header" {
		return fmt.Sprintf("a %s component (it sends body and header components)", kind)
	}
	for _, parameter := range collectionEntries(component[kind+"Parameters"], "parameter") {
		switch parameterType := strings.TrimSpace(textValue(parameter["type"], "text")); {
		case parameterType == "text":
		case parameterType == "image" && kind == "header":
		default:
			return fmt.Sprintf("a %s parameter in a %s component (it sends text parameters, and an image link in a header)", parameterType, kind)
		}
	}
	return ""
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
