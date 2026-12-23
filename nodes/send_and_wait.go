package nodes

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's "Send and Wait for Response", the part every channel shares: read
// the response settings, build the hosted page the links open, and suspend
// on it. What differs per channel is only how the question and its links are
// sent — a mail with buttons for Gmail, a message with an inline keyboard for
// Telegram — so each node sends its own way and suspends through this.
//
// The links are the run's own hosted page, $execution.resumeFormUrl: the
// address of the wait the node suspends on, unguessable, scoped to this one
// execution and spent by the first answer. The page (internal/webhook's
// send-and-wait page) records an approval, a free-text reply or, on a channel
// that offers one, a custom form, and resumes the run with n8n's output,
// {data: {approved, respondedAt}}, {data: {text, respondedAt}} or {data:
// {<field>: value, …, respondedAt}}. A custom form's fields are the Form
// node's own rows, drawn by the same hosted-form renderer. A limit on the wait, when the author sets one, is held as a
// timer like a Wait's: at the limit the run goes on with the node's input
// items, which is what n8n hands on when nobody answers in time.

// Approval types, n8n's approvalOptions.values.approvalType.
const (
	sendAndWaitApprovalSingle = "single"
	sendAndWaitApprovalDouble = "double"
)

// sendAndWaitButton is one link in the message.
type sendAndWaitButton struct {
	label, url, style string
}

// sendAndWaitChannel is what differs between channels' send and wait: their
// default button labels, and whether they answer by a custom form.
type sendAndWaitChannel struct {
	// approve and disapprove are the labels when approvalOptions sets values
	// but no label; bareApprove is the approve label when it sets none at
	// all. Gmail uses one pair throughout; Telegram's node defaults its
	// labels with marks, but only when the collection is present.
	approve, disapprove, bareApprove string
	// customForm allows n8n's customForm response type, a page of the
	// author's own fields; a channel without it refuses that type.
	customForm bool
}

// sendAndWaitPlan is a send and wait ready to send: the links to put in the
// message, and the suspension that follows it.
type sendAndWaitPlan struct {
	buttons     []sendAndWaitButton
	attribution bool
	page        json.RawMessage
	// limit is zero for a wait with no limit of its own.
	limit     time.Time
	limitMode string
	now       time.Time
}

// sendAndWaitRefusesUnrunnable refuses the two contexts a send and wait
// cannot run in, before anything is sent.
func sendAndWaitRefusesUnrunnable(ir workflow.IRNode, request engine.Request) error {
	if request.FromAIArguments != nil {
		// A tool call answers its agent now; parking the agent's whole run on
		// a person's answer is not something a tool can do.
		return fmt.Errorf("node %q: send and wait for response cannot run as an agent's tool", ir.Name)
	}
	if request.Execution.CalledWorkflow() {
		// A called workflow is refused when it suspends, after this node
		// would already have sent links to a wait that is never made.
		return engine.SuspendInCalledWorkflowError(request.Execution.WorkflowID, ir.ID)
	}
	return nil
}

// planSendAndWait reads the response settings of a resolved node and builds
// the page its links open. Everything that can refuse is read here, before
// the node sends: a message whose links could never be answered must not go.
// title and message are the question as the channel sends it, and noun is
// what the channel calls what it sends ("mail", "message"), for its errors.
func planSendAndWait(ir workflow.IRNode, parameters map[string]any, request engine.Request, noun, title, message string,
	channel sendAndWaitChannel) (sendAndWaitPlan, error) {
	if strings.TrimSpace(message) == "" {
		return sendAndWaitPlan{}, fmt.Errorf("node %q: send and wait needs a message", ir.Name)
	}
	responseType := textValue(parameters["responseType"], webhook.SendAndWaitApproval)
	if err := webhook.SendAndWaitResponseTypeRefusal(responseType, channel.customForm); err != nil {
		return sendAndWaitPlan{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	var customFields []webhook.FormField
	if responseType == webhook.SendAndWaitCustomForm {
		// Read before the message goes, as n8n does: a form that cannot be
		// built must not be linked from a message.
		fields, err := sendAndWaitCustomFormFields(parameters)
		if err != nil {
			return sendAndWaitPlan{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		customFields = fields
	}
	pageURL := strings.TrimSpace(request.Execution.ResumeFormURL)
	if pageURL == "" {
		return sendAndWaitPlan{}, fmt.Errorf("node %q: send and wait needs this run's response page ($execution.resumeFormUrl), "+
			"which only a stored execution has", ir.Name)
	}
	if !absoluteWebURL(pageURL) {
		// With no public URL the page is a bare path, and a link in a
		// message that names no server opens nothing.
		return sendAndWaitPlan{}, fmt.Errorf("node %q: the response page address %q is not a full http(s) URL; "+
			"set the server's public URL (server.public_url, KILASFLOW_SERVER_PUBLIC_URL) so the approval links in the %s can be opened",
			ir.Name, pageURL, noun)
	}
	options := mapValue(parameters["options"])
	// Read from the run's clock, which the service validates the deadline
	// against too; nil is the wall clock.
	now := time.Now()
	if request.Now != nil {
		now = request.Now()
	}
	limit, limitMode, err := sendAndWaitDeadline(options, now, noun)
	if err != nil {
		return sendAndWaitPlan{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	attribution := true
	if value, set := options["appendAttribution"].(bool); set {
		attribution = value
	}
	page := webhook.FormPage{SendAndWait: &webhook.SendAndWaitPage{
		ResponseType: responseType, Title: title, Message: message, Attribution: attribution,
	}}
	var buttons []sendAndWaitButton
	switch responseType {
	case webhook.SendAndWaitFreeText, webhook.SendAndWaitCustomForm:
		fields := customFields
		if responseType == webhook.SendAndWaitFreeText {
			fields = []webhook.FormField{{Label: webhook.SendAndWaitResponseField, Kind: "textarea", Required: true}}
		}
		page.Form = webhook.Form{
			Title:       textValue(options["responseFormTitle"], title),
			Description: textValue(options["responseFormDescription"], message),
			ButtonLabel: textValue(options["responseFormButtonLabel"], "Submit"),
			Attribution: attribution,
			Fields:      fields,
		}
		if strings.TrimSpace(page.Form.Title) == "" {
			page.Form.Title = "Response"
		}
		buttons = []sendAndWaitButton{{label: textValue(options["messageButtonLabel"], "Respond"), url: pageURL, style: "primary"}}
	default:
		approval, set := sendAndWaitApprovalOptions(parameters)
		approveDefault := channel.approve
		if !set && channel.bareApprove != "" {
			approveDefault = channel.bareApprove
		}
		approveLink, err := withApproved(pageURL, "true")
		if err != nil {
			return sendAndWaitPlan{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		page.SendAndWait.ApproveLabel = textValue(approval["approveLabel"], approveDefault)
		approve := sendAndWaitButton{label: page.SendAndWait.ApproveLabel, url: approveLink, style: textValue(approval["buttonApprovalStyle"], "primary")}
		if textValue(approval["approvalType"], sendAndWaitApprovalSingle) == sendAndWaitApprovalDouble {
			disapproveLink, err := withApproved(pageURL, "false")
			if err != nil {
				return sendAndWaitPlan{}, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			page.SendAndWait.Disapprove = true
			page.SendAndWait.DisapproveLabel = textValue(approval["disapproveLabel"], channel.disapprove)
			// n8n's order: the disapprove button first, then approve.
			buttons = append(buttons, sendAndWaitButton{label: page.SendAndWait.DisapproveLabel, url: disapproveLink,
				style: textValue(approval["buttonDisapprovalStyle"], "secondary")})
		}
		buttons = append(buttons, approve)
	}
	encodedPage, err := json.Marshal(page)
	if err != nil {
		return sendAndWaitPlan{}, fmt.Errorf("node %q: encode the response page: %w", ir.Name, err)
	}
	return sendAndWaitPlan{buttons: buttons, attribution: attribution, page: encodedPage, limit: limit, limitMode: limitMode, now: now}, nil
}

// suspend is the suspension that follows the sent message.
func (plan sendAndWaitPlan) suspend() error {
	if plan.limit.IsZero() {
		// No limit of its own. n8n waits for ever; a wait here is held at
		// most MaxWaitDuration, so an unlimited one is given all of it rather
		// than the engine's one-day default, and a message nobody answers in
		// that time fails the run by name.
		return &engine.SuspendError{Mode: engine.WaitModeForm, ExpiresAt: plan.now.Add(MaxWaitDuration), Page: plan.page}
	}
	// Held as a timer, as a limited Wait is: the page is served until the
	// limit, an answer ends the wait early, and the limit itself passes the
	// input items on.
	return &engine.SuspendError{Mode: plan.limitMode, ExpiresAt: plan.limit, Page: plan.page}
}

// sendAndWaitCustomFormFields reads a custom form's fields from the resolved
// parameters, as the Form node reads its page's: the formFields rows, or the
// array jsonOutput holds when the form is defined using JSON. A form with no
// field, or with a field this server's hosted form does not draw, is refused.
func sendAndWaitCustomFormFields(parameters map[string]any) ([]webhook.FormField, error) {
	var fields []webhook.FormField
	switch define := textValue(parameters["defineForm"], formDefineFields); define {
	case formDefineFields:
		fields = webhook.FormFromParameters(parameters).Fields
	case formDefineJSON:
		rows, err := formRowsFromJSON(parameters["jsonOutput"])
		if err != nil {
			return nil, fmt.Errorf("the custom form: %w", err)
		}
		fields = webhook.FormFieldsFromRows(rows)
	default:
		return nil, fmt.Errorf("the custom form's defineForm %q is not supported; use fields or json", define)
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("the custom form has no fields, so its answer would carry nothing")
	}
	if unrendered := webhook.UnrenderedFormFields(fields); len(unrendered) > 0 {
		return nil, fmt.Errorf("the custom form has fields this server's hosted form cannot show: %s", strings.Join(unrendered, ", "))
	}
	return fields, nil
}

// sendAndWaitApprovalOptions reads n8n's approvalOptions fixed collection,
// whose one set of values sits under "values"; a flat collection is read too.
// set reports whether the collection carried anything.
func sendAndWaitApprovalOptions(parameters map[string]any) (map[string]any, bool) {
	collection := mapValue(parameters["approvalOptions"])
	if values := mapValue(collection["values"]); values != nil {
		return values, true
	}
	if len(collection) == 0 {
		return map[string]any{}, false
	}
	return collection, true
}

// sendAndWaitDeadline is sendAndWaitLimit for a node about to send: a limit
// that leaves nobody time to answer, or past what this server holds a wait
// for, is refused before noun ("mail", "message") goes.
func sendAndWaitDeadline(options map[string]any, now time.Time, noun string) (time.Time, string, error) {
	limit, mode, err := sendAndWaitLimit(options, now)
	if err != nil || limit.IsZero() {
		return time.Time{}, "", err
	}
	if !limit.After(now) {
		return time.Time{}, "", fmt.Errorf("the wait limit has already passed, so the %s could never be answered", noun)
	}
	if limit.Sub(now) > MaxWaitDuration {
		return time.Time{}, "", waitTooLong(limit.Sub(now))
	}
	return limit, mode, nil
}

// waitTooLong refuses a wait past what this server holds one for.
func waitTooLong(length time.Duration) error {
	return fmt.Errorf("a wait of %s is longer than this server's limit of %s", length.Truncate(time.Second), MaxWaitDuration)
}

// sendAndWaitLimit reads n8n's options.limitWaitTime: absent (or with no
// values) is no limit; present, its missing fields take n8n's own defaults,
// after one hour. The result is the instant the wait ends and the timer mode
// it is held in.
func sendAndWaitLimit(options map[string]any, now time.Time) (time.Time, string, error) {
	values := mapValue(mapValue(options["limitWaitTime"])["values"])
	if values == nil {
		return time.Time{}, "", nil
	}
	limitType := textValue(values["limitType"], waitLimitAfterInterval)
	amount := 0.0
	if limitType != waitLimitAtTime {
		// Read only where it counts: a limit at a time may keep any amount.
		var err error
		if amount, err = sendAndWaitLimitAmount(values["resumeAmount"]); err != nil {
			return time.Time{}, "", fmt.Errorf("the wait limit: %w", err)
		}
	}
	// The same reader as the Wait node's limit, under the Wait's names.
	limit, mode, err := waitLimit(map[string]any{
		"limitWaitTime": true,
		"limitType":     limitType,
		"limitAmount":   amount,
		"limitUnit":     textValue(values["resumeUnit"], "hours"),
		"limitAt":       values["maxDateAndTime"],
	}, now)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("the wait limit: %w", err)
	}
	return limit, mode, nil
}

// sendAndWaitAnswerProperties are the settings that say how a mailed question
// is answered, for the nodes whose send and wait takes every way there is.
func sendAndWaitAnswerProperties() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{
			Key: "responseType", Label: "Response Type", Kind: node.PropertyOptions, Default: "approval",
			Options: []node.PropertyOption{
				{Label: "Approval", Value: "approval"},
				{Label: "Free Text", Value: "freeText"},
				{Label: "Custom Form", Value: "customForm"},
			},
			Description: "How the recipient answers: an approval link (approve, or approve and disapprove), " +
				"a page with a text box, or a page with the fields you define. The run waits until they answer, then continues with " +
				"{data: {approved}}, {data: {text}} or {data: {<field>: value}}.",
			VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "sendAndWait"}},
		},
		{
			Key: "defineForm", Label: "Define Form", Kind: node.PropertyOptions, Default: formDefineFields,
			Options: []node.PropertyOption{
				{Label: "Using Fields Below", Value: formDefineFields},
				{Label: "Using JSON", Value: formDefineJSON},
			},
			VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "sendAndWait"}, {Key: "responseType", Equals: "customForm"}},
		},
		{
			Key: "jsonOutput", Label: "Form Fields (JSON)", Kind: node.PropertyJSON,
			Description: "An array of fields in the same shape as the rows below, such as " +
				"[{\"fieldLabel\": \"Name\", \"requiredField\": true}]. Supports expressions.",
			VisibleWhen: []node.VisibilityCondition{
				{Key: "operation", Equals: "sendAndWait"}, {Key: "responseType", Equals: "customForm"}, {Key: "defineForm", Equals: formDefineJSON},
			},
		},
		formFieldsProperty([]node.VisibilityCondition{
			{Key: "operation", Equals: "sendAndWait"}, {Key: "responseType", Equals: "customForm"}, {Key: "defineForm", Equals: formDefineFields},
		}),
		{
			Key: "approvalOptions", Label: "Approval Options", Kind: node.PropertyCollection,
			Description: "values.approvalType (single: approve only; double: approve and disapprove), " +
				"values.approveLabel, values.disapproveLabel, values.buttonApprovalStyle, values.buttonDisapprovalStyle " +
				"(primary or secondary).",
			VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "sendAndWait"}, {Key: "responseType", Equals: "approval"}},
		},
	}
}

// sendAndWaitLimitFields are the settings of n8n's options.limitWaitTime, for
// a node whose options are declared field by field.
func sendAndWaitLimitFields() []node.PropertyDefinition {
	shownFor := func(limitType string) []node.VisibilityCondition {
		return []node.VisibilityCondition{{Key: "limitType", Equals: limitType}}
	}
	return []node.PropertyDefinition{
		{
			Key: "limitType", Label: "Limit type", Kind: node.PropertyOptions, Default: waitLimitAfterInterval,
			Options: []node.PropertyOption{
				{Label: "After time interval", Value: waitLimitAfterInterval},
				{Label: "At specified time", Value: waitLimitAtTime},
			},
		},
		{
			Key: "resumeAmount", Label: "Limit amount", Kind: node.PropertyNumber, Default: 1,
			Description: "How long to wait for the answer. Supports expressions.",
			VisibleWhen: shownFor(waitLimitAfterInterval),
		},
		{
			Key: "resumeUnit", Label: "Limit unit", Kind: node.PropertyOptions, Default: "hours",
			Options: []node.PropertyOption{
				{Label: "Seconds", Value: "seconds"},
				{Label: "Minutes", Value: "minutes"},
				{Label: "Hours", Value: "hours"},
				{Label: "Days", Value: "days"},
			},
			VisibleWhen: shownFor(waitLimitAfterInterval),
		},
		{
			Key: "maxDateAndTime", Label: "Limit at", Kind: node.PropertyString,
			Description: "When the limit passes. Write the offset (2027-01-01T09:00:00+07:00) so the instant is " +
				"unambiguous; without one it is UTC. A time already past fails the node before it asks. Supports expressions.",
			VisibleWhen: shownFor(waitLimitAtTime),
		},
	}
}

// sendAndWaitLimitAmount is n8n's resumeAmount, whose default is 1. An
// expression often gives a number as text, which counts; anything else that
// is no number is refused rather than read as a limit of zero.
func sendAndWaitLimitAmount(value any) (float64, error) {
	switch typed := value.(type) {
	case nil:
		return 1, nil
	case string:
		amount, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
			return 0, fmt.Errorf("the amount %q is not a number", typed)
		}
		return amount, nil
	case float64, int, json.Number:
		return numberValue(typed), nil
	default:
		return 0, fmt.Errorf("the amount %v is not a number", value)
	}
}

// withApproved adds n8n's approved query value to the page's address.
func withApproved(pageURL, approved string) (string, error) {
	parsed, err := url.Parse(pageURL)
	if err != nil {
		return "", fmt.Errorf("the response page address is not a URL: %w", err)
	}
	query := parsed.Query()
	query.Set("approved", approved)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// absoluteWebURL reports whether address is an http(s) URL with a host, one
// a message's reader can open.
func absoluteWebURL(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}
