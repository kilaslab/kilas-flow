package nodes

import (
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Slack tool is the Slack node offered to an AI Agent (tool_form.go has
// the table row; there is no tool-specific executor). What kind of call it
// makes is the author's: the resource and operation, how it signs in, whether
// a message goes to a channel or to one person, and whether it is text, blocks
// or attachments. So is who a message claims to be from: a custom bot name or
// profile photo is a setting the author writes, never one the model picks. The
// model fills the rest: the channel or the member, the text or the blocks, a
// thread to reply in, a search's query, how many to read.

// SlackToolNodeType is the Slack node as an AI Agent's tool.
const SlackToolNodeType = "kilasflow.slackTool"

// slackToolStructuralKeys are the Slack tool's author-only parameters besides
// resource and operation.
var slackToolStructuralKeys = []string{"authentication", "select", "messageType"}

// slackToolAuthorOptions are the message options that decide who a message
// appears to come from, with what each decides.
var slackToolAuthorOptions = []struct{ key, what string }{
	{"sendAsUser", "decides the name the message is posted under"},
	{"botProfile", "decides the picture the message is posted with"},
}

// validateSlackTool is the Slack tool form's own rule, run before the generic
// ones. It names every field it refuses.
func validateSlackTool(n workflow.Node) error {
	raw, present := n.Parameters["otherOptions"]
	if !present || raw == nil {
		return nil
	}
	options, ok := plainSheetsMap(raw)
	if !ok {
		return &ToolFormParameterError{Key: "otherOptions", Reason: "otherOptions is the set of settings a message is " +
			"sent with, so the workflow author writes it as an object: it cannot call $fromAI, be an expression or hold " +
			"{{ }}. Write the options out, and put " + toolFormMarkerHint + " in the value of one the model fills, such as " +
			"the thread to reply in"}
	}
	var refusals []error
	for _, option := range slackToolAuthorOptions {
		if authorChoiceIsOpen(options[option.key]) {
			refusals = append(refusals, &ToolFormParameterError{Key: "otherOptions." + option.key, Reason: fmt.Sprintf(
				"otherOptions.%s %s, so the workflow author sets it: it cannot call $fromAI, be an expression or hold {{ }}",
				option.key, option.what)})
		}
	}
	return errors.Join(refusals...)
}
