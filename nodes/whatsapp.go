package nodes

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The WhatsApp Business Cloud node: messages and media through Meta's Graph
// API, signed with the whatsAppApi credential's access token as a Bearer
// header. Parameter names, option values and collection shapes are those of
// n8n's WhatsApp node at versions 1 and 1.1, so an imported workflow runs as
// it was written. The executor is in whatsapp_exec.go.
const (
	WhatsAppExecutorID = "core.whatsApp"
	WhatsAppNodeType   = "kilasflow.whatsApp"
	// WhatsAppCredentialType is n8n's own name for the Cloud API credential.
	WhatsAppCredentialType = "whatsAppApi"
	// whatsAppAPIRoot is the address every Graph call goes to: Meta's Graph
	// API at the version the credential's probe uses too.
	whatsAppAPIRoot = credentials.WhatsAppGraphAPIRoot
)

// The resources and operations, by n8n's value strings.
const (
	WhatsAppResourceMessage = "message"
	WhatsAppResourceMedia   = "media"

	WhatsAppOperationSend         = "send"
	WhatsAppOperationSendTemplate = "sendTemplate"
	WhatsAppOperationMediaUpload  = "mediaUpload"
	WhatsAppOperationMediaURLGet  = "mediaUrlGet"
	WhatsAppOperationMediaDelete  = "mediaUrlDelete"
	// WhatsAppOperationMediaDownload is this server's own: it resolves a
	// media ID as mediaUrlGet does and then downloads the file with the same
	// token. n8n's node has no such operation; a workflow there follows Get
	// Media URL with an HTTP Request.
	WhatsAppOperationMediaDownload = "mediaDownload"
)

// whatsAppOperations are the operations each resource runs here.
var whatsAppOperations = map[string]map[string]bool{
	WhatsAppResourceMessage: {WhatsAppOperationSend: true, WhatsAppOperationSendTemplate: true},
	WhatsAppResourceMedia: {
		WhatsAppOperationMediaUpload: true, WhatsAppOperationMediaURLGet: true,
		WhatsAppOperationMediaDelete: true, WhatsAppOperationMediaDownload: true,
	},
}

// whatsAppDefaultOperation is the operation each resource starts on in n8n's
// editor, and so the one an export that names none means.
var whatsAppDefaultOperation = map[string]string{
	WhatsAppResourceMessage: WhatsAppOperationSendTemplate,
	WhatsAppResourceMedia:   WhatsAppOperationMediaUpload,
}

// whatsAppMediaTypes are the message types that carry one media object.
var whatsAppMediaTypes = map[string]bool{"image": true, "video": true, "audio": true, "document": true}

// whatsAppMediaSources are where a media message's file comes from: a public
// link, a media ID already uploaded, or the item's own binary data, which is
// uploaded first.
var whatsAppMediaSources = map[string]bool{"useMediaLink": true, "useMediaId": true, "useMedian8n": true}

// whatsAppDefaultBinaryField is n8n's default for Property Name.
const whatsAppDefaultBinaryField = "data"

func whatsAppNode() node.Definition {
	operation := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, value := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: value})
		}
		return conditions
	}
	send := operation(WhatsAppOperationSend)
	// A hidden setting's default still counts, so what belongs to sending says so.
	sending := func(key string, values ...any) []node.VisibilityCondition {
		conditions := slices.Clone(send)
		for _, value := range values {
			conditions = append(conditions, node.VisibilityCondition{Key: key, Equals: value})
		}
		return conditions
	}
	media := sending("messageType", "image", "video", "audio", "document")
	return node.Definition{
		Type:        WhatsAppNodeType,
		Version:     workflow.V(1),
		DisplayName: "WhatsApp Business Cloud",
		Description: "Sends WhatsApp messages through Meta's Cloud API (text, media by link, media ID or from the item's file, a location, or an approved template with text variables) " +
			"and uploads, resolves, downloads and deletes media. Send and Wait is not in this slice.",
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
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: WhatsAppResourceMessage,
				Options: []node.PropertyOption{
					{Label: "Message", Value: WhatsAppResourceMessage},
					{Label: "Media", Value: WhatsAppResourceMedia},
				},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: WhatsAppOperationSendTemplate,
				Options: offeredBy(operationLists(whatsAppOperations), []node.PropertyOption{
					{Label: "Send", Value: WhatsAppOperationSend},
					{Label: "Send template", Value: WhatsAppOperationSendTemplate},
					{Label: "Upload media", Value: WhatsAppOperationMediaUpload},
					{Label: "Get media URL", Value: WhatsAppOperationMediaURLGet},
					{Label: "Download media", Value: WhatsAppOperationMediaDownload},
					{Label: "Delete media", Value: WhatsAppOperationMediaDelete},
				}),
				Description: "A template can start a conversation. A free-form message is only delivered in the 24 hours after the recipient last wrote. " +
					"Get media URL gives Meta's short-lived address of a file, Download media the file itself.",
			},
			{
				Key: "phoneNumberId", Label: "Sender phone number ID", Kind: node.PropertyString, Required: true,
				Description: "The Phone number ID from the app's WhatsApp, API Setup page. It is an ID, not the phone number itself.",
				VisibleWhen: operation(WhatsAppOperationSend, WhatsAppOperationSendTemplate, WhatsAppOperationMediaUpload),
			},
			{
				Key: "recipientPhoneNumber", Label: "Recipient's phone number", Kind: node.PropertyString, Required: true,
				Description: "With the country code, for example +62 812 3456 789. Spaces, dashes, brackets and the plus sign are removed before sending. " +
					"Someone with a WhatsApp username may have no number in the message they sent: {{ $json.messages[0].from ?? $json.messages[0].from_user_id }} answers either.",
				VisibleWhen: operation(WhatsAppOperationSend, WhatsAppOperationSendTemplate),
			},
			{
				Key: "messageType", Label: "Message type", Kind: node.PropertyOptions, Default: "text", VisibleWhen: send,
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
				Key: "textBody", Label: "Text body", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 4},
				VisibleWhen: sending("messageType", "text"),
			},
			{
				Key: "mediaPath", Label: "Take media from", Kind: node.PropertyOptions, Default: "useMediaLink",
				Options: []node.PropertyOption{
					{Label: "Link", Value: "useMediaLink"},
					{Label: "WhatsApp media ID", Value: "useMediaId"},
					{Label: "Binary data", Value: "useMedian8n"},
				},
				Description: "Binary data uploads the item's file to WhatsApp first and sends it by the media ID Meta returns.",
				VisibleWhen: media,
			},
			{
				Key: "mediaLink", Label: "Link", Kind: node.PropertyString,
				Description: "A public HTTPS address Meta can fetch the media from.",
				VisibleWhen: append(slices.Clone(media), node.VisibilityCondition{Key: "mediaPath", Equals: "useMediaLink"}),
			},
			{
				Key: "mediaId", Label: "Media ID", Kind: node.PropertyString,
				Description: "The ID of media already uploaded to WhatsApp.",
				VisibleWhen: append(slices.Clone(media), node.VisibilityCondition{Key: "mediaPath", Equals: "useMediaId"}),
			},
			{
				Key: "mediaPropertyName", Label: "Property name", Kind: node.PropertyString, Default: whatsAppDefaultBinaryField,
				Description: "The item's binary field: the file to upload (Upload media, and Send from Binary data), or where Download media puts the file. " +
					"An upload is at most 25 MiB.",
				DisplayOptions: node.Visibility{ShowAny: [][]node.Condition{
					{{Key: "operation", Values: []any{WhatsAppOperationMediaUpload, WhatsAppOperationMediaDownload}}},
					{
						{Key: "operation", Values: []any{WhatsAppOperationSend}},
						{Key: "messageType", Values: []any{"image", "video", "audio", "document"}},
						{Key: "mediaPath", Values: []any{"useMedian8n"}},
					},
				}},
			},
			{
				Key: "latitude", Label: "Latitude", Kind: node.PropertyNumber,
				VisibleWhen: sending("messageType", "location"),
			},
			{
				Key: "longitude", Label: "Longitude", Kind: node.PropertyNumber,
				VisibleWhen: sending("messageType", "location"),
			},
			{
				Key: "template", Label: "Template", Kind: node.PropertyString,
				Description: "An approved template's name and language code, joined by a bar: hello_world|en_US.",
				VisibleWhen: operation(WhatsAppOperationSendTemplate),
			},
			{
				Key: "components", Label: "Components", Kind: node.PropertyJSON,
				Description: "The template's variables, as `{\"component\": [{\"type\": \"body\", \"bodyParameters\": {\"parameter\": [{\"type\": \"text\", \"text\": \"…\"}]}}]}`. Body and header components with text parameters, and a header image by link, are sent.",
				VisibleWhen: operation(WhatsAppOperationSendTemplate),
			},
			{
				Key: "mediaGetId", Label: "Media ID", Kind: node.PropertyString, Required: true,
				Description: "The ID of the media, as a received message's image, audio, video or document object carries it, or as Upload media returns it.",
				VisibleWhen: operation(WhatsAppOperationMediaURLGet, WhatsAppOperationMediaDownload),
			},
			{
				Key: "mediaDeleteId", Label: "Media ID", Kind: node.PropertyString, Required: true,
				Description: "The ID of uploaded media to delete.",
				VisibleWhen: operation(WhatsAppOperationMediaDelete),
			},
			{
				Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
				VisibleWhen: operation(WhatsAppOperationSend, WhatsAppOperationMediaUpload),
				Fields: []node.PropertyDefinition{
					{Key: "previewUrl", Label: "Show URL previews", Kind: node.PropertyBoolean, Default: false,
						Description: "Send, text messages only."},
					{Key: "mediaCaption", Label: "Caption", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2},
						Description: "Send: image, video and document messages."},
					{Key: "mediaFilename", Label: "Filename", Kind: node.PropertyString,
						Description: "Send: a document message's name as the recipient sees it, and the uploaded file's name when it comes from binary data."},
					{Key: "nameAndAddress", Label: "Name and address", Kind: node.PropertyJSON,
						Description: "Send, location messages: `{\"name\": \"…\", \"address\": \"…\"}`."},
					{Key: "mediaFileName", Label: "Uploaded filename", Kind: node.PropertyString,
						Description: "Upload media: the name the file is uploaded under. The binary field's own file name when empty."},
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
	return whatsAppOperations[resource][operation]
}

// WhatsAppDefaultOperation is the operation a resource runs when the node
// names none.
func WhatsAppDefaultOperation(resource string) string {
	return whatsAppDefaultOperation[resource]
}

// WhatsAppSendsType reports whether Send carries a message type.
func WhatsAppSendsType(messageType string) bool {
	return messageType == "text" || messageType == "location" || whatsAppMediaTypes[messageType]
}

// WhatsAppSendsMediaFrom reports whether Send takes a media message's file
// from a source: a link, a media ID, or the item's binary data.
func WhatsAppSendsMediaFrom(source string) bool {
	return whatsAppMediaSources[source]
}

// whatsAppSelection reads a node's resource and operation, with the node's
// own defaults for a parameter an export left out.
func whatsAppSelection(parameters map[string]any) (string, string) {
	resource := strings.TrimSpace(textValue(parameters["resource"], WhatsAppResourceMessage))
	operation := strings.TrimSpace(textValue(parameters["operation"], whatsAppDefaultOperation[resource]))
	return resource, operation
}

func validateWhatsApp(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource, operation := whatsAppSelection(n.Parameters)
	if !WhatsAppSupports(resource, operation) {
		return fmt.Errorf("the WhatsApp node does not implement %s: %s; it sends messages and templates, and uploads, resolves, downloads and deletes media", resource, operation)
	}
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
