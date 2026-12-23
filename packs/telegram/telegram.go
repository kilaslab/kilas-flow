// Package telegram registers the Telegram action node.
//
// Unlike WAHA's, this pack is hand-written. Telegram publishes its API as HTML
// documentation rather than an OpenAPI document, and the community-maintained
// specs that do exist are unvetted third-party artifacts — for twenty-three
// operations with stable parameter names, metadata reviewed once is cheaper and
// safer than importing a conversion of somebody else's transcription.
//
// Hand-written, but still *declarative*: it runs on the same routing
// interpreter the generated packs do, so it inherits the egress policy, the
// credential host scope and the multipart upload path rather than growing its
// own executor. The one thing it does not do is what the trigger does — it
// makes no long-lived connection and holds no state — which is why the trigger
// stayed Go and this did not.
//
// One operation is the exception: Send and Wait for Response suspends the run,
// which no request can, so the pack marks it native and the server's own Go
// runs it (nodes.TelegramSendAndWaitExecutor, installed on the interpreter by
// nodes.RegisterRoutingExecutor). The pack still declares its parameters, and
// Register adds the node's rule for them (Validate).
package telegram

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

//go:embed pack.json
var packJSON []byte

// NodeType is the action node this pack registers.
const NodeType = "pack.telegram"

// CredentialType is what every request it makes authenticates with. It is the
// same type the trigger uses, so one bot needs one credential.
const CredentialType = "telegramApi"

// Pack decodes the embedded pack.
func Pack() (*nodepack.Pack, error) {
	pack, err := nodepack.Decode(packJSON)
	if err != nil {
		return nil, fmt.Errorf("telegram pack: %w", err)
	}
	for index := range pack.Parameters {
		if pack.Parameters[index].Key == "options" {
			pack.Parameters[index].Fields = sendAndWaitOptions()
		}
	}
	return pack, nil
}

// sendAndWaitOptions are the settings of Send and Wait for Response, which the
// server's own Go runs. They are declared here because one of them holds a
// group of its own, which a pack file has no way to say.
func sendAndWaitOptions() []property.PropertyDefinition {
	page := []property.VisibilityCondition{{Key: "responseType", Equals: "freeText"}}
	return []property.PropertyDefinition{
		{
			Key: "limitWaitTime", Label: "Limit Wait Time", Kind: property.KindFixedCollection,
			Description: "How long to wait for the answer. When the limit passes, the workflow goes on with this node's items.",
			Groups:      []property.PropertyGroup{{Key: "values", Label: "Limit", Fields: webhook.SendAndWaitLimitFields()}},
		},
		{
			Key: "appendAttribution", Label: "Add Attribution", Kind: property.KindBoolean, Default: false,
			Description: "Whether the message ends by saying it was sent automatically with KilasFlow. It does unless this is off.",
		},
		{
			Key: "messageButtonLabel", Label: "Message Button Label", Kind: property.KindString, Default: "Respond",
			Description: "The button under the message that opens the page.", VisibleWhen: page,
		},
		{Key: "responseFormTitle", Label: "Page Title", Kind: property.KindString, Description: "The title of the page the button opens.", VisibleWhen: page},
		{
			Key: "responseFormDescription", Label: "Page Description", Kind: property.KindString,
			TypeOptions: &property.TypeOptions{Rows: 2}, Description: "The text on the page. The message unless set.", VisibleWhen: page,
		},
		{Key: "responseFormButtonLabel", Label: "Page Button Label", Kind: property.KindString, Default: "Submit", VisibleWhen: page},
	}
}

// Register installs the node.
func Register(
	definitions *node.Registry,
	routes *routing.Registry,
	executors nodepack.ExecutorSet,
	options *loadoptions.Resolver,
) error {
	pack, err := Pack()
	if err != nil {
		return err
	}
	return nodepack.RegisterValidated(definitions, routes, executors, options, pack, Validate)
}

// Validate is the node's own rule: a send and wait this server cannot run is
// refused when the workflow is validated, not on its first run. Values an
// expression supplies are checked when the node runs.
func Validate(n workflow.Node) error {
	resource, _ := n.Parameters["resource"].(string)
	operation, _ := n.Parameters["operation"].(string)
	if (resource != "" && resource != "message") || operation != "sendAndWait" {
		return nil
	}
	if approval, _ := n.Parameters["chatApproval"].(bool); approval {
		return fmt.Errorf("send and wait approves through link buttons here; " +
			"approving within the chat (chatApproval) is not supported, turn it off")
	}
	if message, literal := n.Parameters["message"].(string); literal && strings.TrimSpace(message) == "" {
		return fmt.Errorf("send and wait needs a message")
	}
	return webhook.ValidateSendAndWaitSettings(n.Parameters)
}
