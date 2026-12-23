package nodes

import (
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// PollHandlers is the poll handler for each trigger type ExtractPolls
// recognises. It is the one list main wires into the poll service, so adding a
// polling trigger means adding it here and in ExtractPolls, and a test holds
// the two together.
func PollHandlers(policy safehttp.Policy) map[string]poller.Handler {
	return map[string]poller.Handler{
		GmailTriggerNodeType:          NewGmailPoller(policy),
		GoogleDriveTriggerNodeType:    NewGoogleDrivePoller(policy),
		GoogleSheetsTriggerNodeType:   NewGoogleSheetsPoller(policy),
		GoogleCalendarTriggerNodeType: NewGoogleCalendarPoller(policy),
		EmailReadImapNodeType:         NewEmailImapPoller(policy),
		RssFeedReadTriggerNodeType:    NewRSSFeedPoller(policy),
	}
}

// ExtractPolls turns a document's Gmail, Drive, Sheets, Calendar, IMAP and RSS feed
// triggers into the leased cursor rows an activation stores.
func ExtractPolls(document workflow.Document) []repository.PollTrigger {
	triggers := make([]repository.PollTrigger, 0, 1)
	for _, step := range document.Nodes {
		if step.Disabled {
			continue
		}
		switch step.Type {
		case GmailTriggerNodeType, GoogleDriveTriggerNodeType, GoogleSheetsTriggerNodeType,
			GoogleCalendarTriggerNodeType, EmailReadImapNodeType, RssFeedReadTriggerNodeType:
		default:
			continue
		}
		triggers = append(triggers, repository.PollTrigger{
			NodeID: step.ID, NodeType: step.Type, Interval: PollInterval(step.Parameters),
		})
	}
	return triggers
}

// pollTimesProperty is when a polling trigger looks: n8n's pollTimes, whose
// rows are here the three ways PollInterval tells apart.
func pollTimesProperty() node.PropertyDefinition {
	every := []node.VisibilityCondition{{Key: "mode", Equals: "everyX"}}
	return node.PropertyDefinition{
		Key: "pollTimes", Label: "Check for New Items", Kind: node.PropertyFixedCollection,
		Description: "How often to look. With several, the most frequent one counts.",
		TypeOptions: &node.TypeOptions{MultipleValues: true},
		Default:     map[string]any{"item": []any{map[string]any{"mode": "everyMinute"}}},
		Groups: []node.PropertyGroup{{Key: "item", Label: "Interval", Fields: []node.PropertyDefinition{
			{
				Key: "mode", Label: "How Often", Kind: node.PropertyOptions, Default: "everyMinute",
				Options: []node.PropertyOption{
					{Label: "Every minute", Value: "everyMinute"},
					{Label: "Every hour", Value: "everyHour"},
					{Label: "At an interval", Value: "everyX"},
				},
			},
			{Key: "value", Label: "Every", Kind: node.PropertyNumber, Default: float64(5), VisibleWhen: every},
			{
				Key: "unit", Label: "Unit", Kind: node.PropertyOptions, Default: "minutes",
				Options:     []node.PropertyOption{{Label: "Minutes", Value: "minutes"}, {Label: "Hours", Value: "hours"}},
				VisibleWhen: every,
			},
		}}},
	}
}

// PollInterval reads n8n's pollTimes collection: the most frequent of its
// rows. Missing or unrecognised values default to one minute so a trigger
// still ticks.
func PollInterval(parameters map[string]any) time.Duration {
	raw, _ := parameters["pollTimes"].(map[string]any)
	items, _ := raw["item"].([]any)
	interval := time.Duration(0)
	for _, item := range items {
		row, _ := item.(map[string]any)
		if every := pollRowInterval(row); interval == 0 || every < interval {
			interval = every
		}
	}
	if interval == 0 {
		return time.Minute
	}
	return interval
}

func pollRowInterval(row map[string]any) time.Duration {
	switch strings.ToLower(strings.TrimSpace(textValue(row["mode"], ""))) {
	case "everyhour":
		return time.Hour
	case "everyx", "everyxminutes":
		value := max(int(numberValue(row["value"])), 1)
		switch strings.ToLower(strings.TrimSpace(textValue(row["unit"], "minutes"))) {
		case "hours", "hour":
			return time.Duration(value) * time.Hour
		case "seconds", "second":
			return time.Duration(max(value, 15)) * time.Second
		default:
			return time.Duration(value) * time.Minute
		}
	default:
		return time.Minute
	}
}
