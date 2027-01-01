package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Send Event publishes to the event streams that Respond to Webhook opened.
const (
	SendEventExecutorID = "core.sendEvent"
	SendEventNodeType   = "kilasflow.sendEvent"
)

// What an event carries.
const (
	SendEventItem = "item"
	SendEventJSON = "json"
	SendEventText = "text"
)

func sendEventNode() node.Definition {
	return node.Definition{
		Type:        SendEventNodeType,
		Version:     workflow.V(1),
		DisplayName: "Send Event",
		Description: "Sends an event to everyone who is listening to a channel, such as a page that shows an order's status.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:radio"},
		IconColor:   "#8b5cf6",
		Subtitle:    "{{ $parameter.channel }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "channel", Label: "Channel", Kind: node.PropertyString, Required: true,
				Description: "Reaches the callers that a Respond to Webhook node, set to Event stream, answered with the same channel.",
			},
			{
				Key: "eventName", Label: "Event name", Kind: node.PropertyString, Default: eventstream.DefaultEvent,
				Description: "What the page listens for. An event called message arrives at EventSource's onmessage.",
			},
			{
				Key: "send", Label: "Data", Kind: node.PropertyOptions, Required: true, Default: SendEventItem,
				Options: []node.PropertyOption{
					{Label: "The incoming item", Value: SendEventItem},
					{Label: "JSON", Value: SendEventJSON},
					{Label: "Text", Value: SendEventText},
				},
				Description: "One event is sent for each item, with at most 64 KB of data. Nothing is stored: whoever is not connected at that moment does not get it.",
			},
			{
				Key: "json", Label: "JSON", Kind: node.PropertyJSON, Default: "{}",
				VisibleWhen: []node.VisibilityCondition{{Key: "send", Equals: SendEventJSON}},
			},
			{
				Key: "text", Label: "Text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3},
				VisibleWhen: []node.VisibilityCondition{{Key: "send", Equals: SendEventText}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     SendEventExecutorID,
		Validate:       validateSendEventConfiguration,
		// The events of a batch leave together, in one message to the other
		// servers.
		WholeBatch: true,
	}
}

func validateSendEventConfiguration(n workflow.Node) error {
	if err := validateChannel(n.Parameters["channel"]); err != nil {
		return err
	}
	if name := n.Parameters["eventName"]; !expression.IsExpression(name) {
		if err := eventstream.CheckEvent(textValue(name, "")); err != nil {
			return err
		}
	}
	if send := n.Parameters["send"]; !expression.IsExpression(send) {
		switch send := textValue(send, SendEventItem); send {
		case SendEventItem, SendEventJSON, SendEventText:
		default:
			return fmt.Errorf("data must be item, json or text, not %q", send)
		}
	}
	return nil
}

func validateChannel(channel any) error {
	if expression.IsExpression(channel) {
		return nil
	}
	return eventstream.CheckChannel(textValue(channel, ""))
}

var errEventStreamStatus = errors.New("an event stream is always answered with status 200: a browser takes no other for one")

// respondStream reads the answer that opens a stream.
func respondStream(parameters map[string]any, code int) (channel, first string, err error) {
	if code != http.StatusOK {
		return "", "", errEventStreamStatus
	}
	channel = textValue(parameters["channel"], "")
	if err := eventstream.CheckChannel(channel); err != nil {
		return "", "", err
	}
	first = textValue(parameters["firstEvent"], "")
	return channel, first, eventstream.CheckData(first)
}

// EventStreamIssues names each node of a document that sends to a channel or
// lets a caller listen to one, for a caller that has one workflow and not the
// workspace. A channel is the whole workspace's, and its name is often known only
// when the workflow runs, so a check of the document cannot tell this workflow's
// channels from those of another customer's.
func EventStreamIssues(document workflow.Document, caller string) []string {
	var issues []string
	for _, n := range document.Nodes {
		with, known := outlookLiteral(n.Parameters, "respondWith", RespondWithFirstIncomingItem)
		listens := n.Type == RespondNodeType && (!known || with == RespondWithEventStream)
		if n.Type == SendEventNodeType || listens {
			issues = append(issues, fmt.Sprintf(
				"node %s uses an event stream's channel, which every workflow of the workspace shares, and %s cannot use one", embedNodeLabel(n), caller))
		}
	}
	return issues
}

func executeSendEvent(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.SendEvents == nil {
		return nil, fmt.Errorf("node %q: this server has no event streams", ir.Name)
	}
	items := input["main"]
	events := make([]eventstream.Event, 0, len(items))
	outcomes := make(engine.ItemOutcomes, len(items))
	failed := false
	for index, item := range items {
		event, err := eventOf(ir, input, request, item, index)
		if err != nil {
			err = fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			if !request.TolerateItemFailures {
				// Before anything was sent, so that the run can be tried again.
				return nil, err
			}
			outcomes[index].Err, failed = err, true
			continue
		}
		outcomes[index].Items = []workflow.Item{passItem(item)}
		events = append(events, event)
	}
	if err := request.SendEvents(events); err != nil {
		return nil, &engine.BatchFailure{Err: fmt.Errorf("node %q: %w", ir.Name, err)}
	}
	if failed {
		return nil, outcomes
	}
	output := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		output = append(output, passItem(item))
	}
	return workflow.NodeOutput{output}, nil
}

func eventOf(ir workflow.IRNode, input workflow.NodeInput, request engine.Request, item workflow.Item, index int) (eventstream.Event, error) {
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
	if err != nil {
		return eventstream.Event{}, err
	}
	event := eventstream.Event{Channel: textValue(parameters["channel"], ""), Name: textValue(parameters["eventName"], "")}
	if err := eventstream.CheckChannel(event.Channel); err != nil {
		return event, err
	}
	if err := eventstream.CheckEvent(event.Name); err != nil {
		return event, err
	}
	switch send := textValue(parameters["send"], SendEventItem); send {
	case SendEventItem:
		data, err := json.Marshal(jsonOf(item))
		if err != nil {
			return event, fmt.Errorf("encode the item: %w", err)
		}
		event.Data = string(data)
	case SendEventJSON:
		text := strings.TrimSpace(textValue(parameters["json"], "{}"))
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(text)); err != nil {
			return event, fmt.Errorf("the data is not valid JSON: %w", err)
		}
		event.Data = compact.String()
	case SendEventText:
		event.Data = textValue(parameters["text"], "")
	default:
		return event, fmt.Errorf("data must be item, json or text, not %q", send)
	}
	return event, eventstream.CheckData(event.Data)
}
