package n8n

import (
	"fmt"
	"math"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n asks a person before an agent's tool runs with one node per channel: a
// node that can send a message and wait gets a second form, its type with
// HitlTool appended, that takes tools in and hands them to the agent. Here it
// is one node, Human Review, with the channel as a setting. So several types
// import as it, and it exports as the type of the channel it asks on.

// humanReviewNodeType is the node every one of them becomes.
const humanReviewNodeType = nodes.HumanReviewNodeType

// humanReviewSuffix ends the type of every such n8n node.
const humanReviewSuffix = "HitlTool"

// humanReviewSource is an n8n node whose HitlTool form is known.
type humanReviewSource struct {
	// channel is where Human Review asks.
	channel string
	// service names the channel when Human Review cannot ask there; channel
	// is then the review page.
	service string
	// exportVersion and versions are the n8n versions the type is written at.
	exportVersion float64
	versions      []float64
}

// humanReviewSources is every n8n node with a send and wait, by its base type.
var humanReviewSources = map[string]humanReviewSource{
	"n8n-nodes-base.telegram":       {channel: "telegram", exportVersion: 1.2, versions: []float64{1.1, 1.2, 1.3}},
	"n8n-nodes-base.gmail":          {channel: "gmail", exportVersion: 2.1, versions: []float64{2, 2.1, 2.2, 2.3}},
	"@n8n/n8n-nodes-langchain.chat": {channel: "chat", exportVersion: 1.2, versions: []float64{1.1, 1.2, 1.3}},

	"n8n-nodes-base.discord":          {channel: "page", service: "Discord"},
	"n8n-nodes-base.emailSend":        {channel: "page", service: "SMTP mail"},
	"n8n-nodes-base.googleChat":       {channel: "page", service: "Google Chat"},
	"n8n-nodes-base.microsoftOutlook": {channel: "page", service: "Outlook"},
	"n8n-nodes-base.microsoftTeams":   {channel: "page", service: "Microsoft Teams"},
	"n8n-nodes-base.slack":            {channel: "page", service: "Slack"},
	"n8n-nodes-base.whatsApp":         {channel: "page", service: "WhatsApp"},
}

// humanReviewMapping is the import mapping of a HitlTool type.
func humanReviewMapping(nodeType string) (mapping, bool) {
	baseType, isReview := strings.CutSuffix(nodeType, humanReviewSuffix)
	if !isReview {
		return mapping{}, false
	}
	source, known := humanReviewSources[baseType]
	if !known {
		return mapping{}, false
	}
	entry := mapping{
		n8nType: nodeType, kilasType: humanReviewNodeType, kilasVersion: workflow.V(1), importOnly: true,
		toKilas: func(node Node) (map[string]any, []Unsupported) { return humanReviewToKilas(source, node) },
	}
	if source.service != "" {
		// Nothing is sent to the service, so its credential has no use here.
		entry.credentialsInUse = func(Node) []string { return nil }
	}
	return entry, true
}

// humanReviewExportMapping is the export mapping of a Human Review node whose
// channel has an n8n node. The review page and another workflow have none.
func humanReviewExportMapping(node workflow.Node) (mapping, bool) {
	if node.Type != humanReviewNodeType {
		return mapping{}, false
	}
	channel := stringParameter(node.Parameters, "channel")
	for baseType, source := range humanReviewSources {
		if source.service != "" || source.channel != channel {
			continue
		}
		return mapping{
			n8nType: baseType + humanReviewSuffix, kilasType: node.Type, kilasVersion: workflow.V(1),
			exportTypeVersion: source.exportVersion, publishedVersions: source.versions, toN8N: humanReviewToN8N,
		}, true
	}
	return mapping{}, false
}

// humanReviewSourceTypes are the n8n types that import as Human Review.
func humanReviewSourceTypes() []string {
	types := make([]string, 0, len(humanReviewSources))
	for baseType := range humanReviewSources {
		types = append(types, baseType+humanReviewSuffix)
	}
	return types
}

func humanReviewToKilas(source humanReviewSource, node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{"channel": source.channel}
	var issues []Unsupported
	if source.service != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "channel",
			Reason: fmt.Sprintf("n8n asked on %s, which Human Review here does not write to. It asks on the run's review page instead, "+
				"where nobody is notified; to send the question yourself, set Ask to Through another workflow and send its links from there", source.service),
		})
	}
	if message := node.Parameters["message"]; message != nil && message != "" {
		parameters["message"] = fromN8NValue(message)
	}

	switch source.channel {
	case "telegram":
		restricted := false
		if inChat, _ := node.Parameters["chatApproval"].(bool); inChat {
			approvers := node.Parameters["approverIds"]
			restricted = approvers != nil && approvers != ""
			if !restricted {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "chatApproval",
					Reason: "n8n took the answer on buttons within the Telegram chat; here the buttons open the run's review page",
				})
			}
		}
		if restricted {
			// Without a chat the node does not validate, so a workflow only
			// named people could approve in cannot be switched on by
			// accident as one that anybody in the chat can.
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "approverIds",
				Reason: "n8n let only named Telegram users approve. Here whoever opens the link in the message can answer, so the chat was left " +
					"out: fill in Chat ID with a chat that only the approvers are in",
			})
		} else if chat := node.Parameters["chatId"]; chat != nil {
			parameters["chatId"] = fromN8NValue(chat)
		}
	case "gmail":
		if to := node.Parameters["sendTo"]; to != nil {
			parameters["to"] = fromN8NValue(to)
		}
		if subject := node.Parameters["subject"]; subject != nil && subject != "" {
			parameters["subject"] = fromN8NValue(subject)
		}
	}

	if source.channel != "chat" {
		approval, _ := node.Parameters["approvalOptions"].(map[string]any)
		labels, _ := approval["values"].(map[string]any)
		for from, to := range map[string]string{"approveLabel": "approveLabel", "disapproveLabel": "rejectLabel"} {
			if label := labels[from]; label != nil && label != "" {
				parameters[to] = fromN8NValue(label)
			}
		}
	}

	options, _ := node.Parameters["options"].(map[string]any)
	hours, issue := humanReviewHours(options["limitWaitTime"])
	parameters["waitHours"] = hours
	if issue != "" {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "options.limitWaitTime", Reason: issue})
	}
	return parameters, issues
}

// humanReviewHours reads n8n's wait limit as Human Review's hours, and says
// what changes when it cannot be kept.
func humanReviewHours(limit any) (float64, string) {
	longest := nodes.MaxWaitDuration.Hours()
	wrapper, _ := limit.(map[string]any)
	values, _ := wrapper["values"].(map[string]any)
	if values == nil {
		return longest, fmt.Sprintf("n8n waited for an answer without a limit; here a question stays open for %g hours, and after that the agent is told nobody answered", longest)
	}
	if limitType := values["limitType"]; limitType != nil && limitType != "afterTimeInterval" {
		return longest, fmt.Sprintf("n8n stopped waiting at a set date; Human Review waits a number of hours, so it was set to %g. Set Wait for to what you need", longest)
	}
	amount := 1.0
	if raw := values["resumeAmount"]; raw != nil {
		number, isNumber := raw.(float64)
		if !isNumber || number <= 0 {
			return longest, fmt.Sprintf("the wait limit is not a number of hours this import can work out, so it was set to %g. Set Wait for to what you need", longest)
		}
		amount = number
	}
	perHour := map[string]float64{"seconds": 3600, "minutes": 60, "hours": 1, "days": 1.0 / 24}
	unit := defaultString(stringParameter(values, "resumeUnit"), "hours")
	divisor, known := perHour[unit]
	if !known {
		return longest, fmt.Sprintf("the wait limit's unit %q is not one n8n has, so the wait was set to %g hours", unit, longest)
	}
	hours := amount / divisor
	if hours > longest {
		return longest, fmt.Sprintf("n8n waited %g %s; a question here stays open for %g hours at most", amount, unit, longest)
	}
	return math.Round(hours*1e6) / 1e6, ""
}

func humanReviewToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"resource": "message", "operation": "sendAndWait", "responseType": "approval"}
	if message := node.Parameters["message"]; message != nil {
		parameters["message"] = toN8NValue(message)
	} else {
		parameters["message"] = "={{ $tool.name }}: {{ $tool.parameters.toJsonString() }}"
	}
	switch stringParameter(node.Parameters, "channel") {
	case "telegram":
		parameters["chatId"] = toN8NValue(node.Parameters["chatId"])
	case "gmail":
		parameters["sendTo"] = toN8NValue(node.Parameters["to"])
		parameters["subject"] = toN8NValue(node.Parameters["subject"])
		if parameters["subject"] == nil {
			parameters["subject"] = "An AI agent needs your approval"
		}
	case "chat":
		delete(parameters, "resource")
	}
	approval := map[string]any{"approvalType": "double"}
	for from, to := range map[string]string{"approveLabel": "approveLabel", "rejectLabel": "disapproveLabel"} {
		if label := node.Parameters[from]; label != nil && label != "" {
			approval[to] = toN8NValue(label)
		}
	}
	parameters["approvalOptions"] = map[string]any{"values": approval}
	hours := node.Parameters["waitHours"]
	if hours == nil {
		hours = 24.0
	}
	parameters["options"] = map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{
		"limitType": "afterTimeInterval", "resumeAmount": toN8NValue(hours), "resumeUnit": "hours",
	}}}

	var lossy []Lossy
	if only := stringParameter(node.Parameters, "onlyTools"); strings.TrimSpace(only) != "" {
		lossy = append(lossy, Lossy{
			Field: "onlyTools", Severity: SeverityLossy,
			Reason: "n8n asks about every tool connected to this node, not only the ones named here; connect the others to the agent directly",
		})
	}
	return parameters, lossy
}
