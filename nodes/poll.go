package nodes

import (
	"strconv"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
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

// ConsumerHandlers is the handler for each trigger type that holds a
// subscription open instead of polling. Adding one means adding it here and in
// ExtractPolls, which a test holds together as it does the polling ones.
func ConsumerHandlers(policy safehttp.Policy) map[string]consumer.Handler {
	return map[string]consumer.Handler{
		KafkaTriggerNodeType:    NewKafkaConsumer(policy),
		RabbitMQTriggerNodeType: NewRabbitMQConsumer(policy),
	}
}

// ExtractPolls turns a document's Gmail, Drive, Sheets, Calendar, IMAP and RSS feed
// triggers, and those that consume from a message broker, into the leased rows an
// activation stores.
func ExtractPolls(document workflow.Document) []repository.PollTrigger {
	return ExtractPollsIn("")(document)
}

// ExtractPollsIn is ExtractPolls for an instance with its own timezone, which
// poll times are read in when a workflow names none.
func ExtractPollsIn(instanceZone string) repository.PollExtractor {
	return func(document workflow.Document) []repository.PollTrigger {
		triggers := make([]repository.PollTrigger, 0, 1)
		for _, node := range document.Nodes {
			if node.Disabled {
				continue
			}
			switch node.Type {
			case GmailTriggerNodeType, GoogleDriveTriggerNodeType, GoogleSheetsTriggerNodeType,
				GoogleCalendarTriggerNodeType, EmailReadImapNodeType, RssFeedReadTriggerNodeType:
			case KafkaTriggerNodeType, RabbitMQTriggerNodeType:
				triggers = append(triggers, repository.PollTrigger{NodeID: node.ID, NodeType: node.Type, Consumes: true})
				continue
			default:
				continue
			}
			// Activation has already refused rules that cannot run; the times
			// beside the error are what the poller would use.
			times, _ := scheduler.ReadPollTimes(node.Parameters, scheduler.WorkflowZone(document, instanceZone))
			triggers = append(triggers, repository.PollTrigger{
				NodeID: node.ID, NodeType: node.Type, Interval: times.Interval(), Reschedule: times.Reschedule,
			})
		}
		return triggers
	}
}

// validatePollTimes refuses poll times that cannot run. It is a trigger's
// ValidateNew rather than its Validate: such rules used to be polled every
// minute without a word, and failing the runs of a workflow activated then
// would silence it.
func validatePollTimes(node workflow.Node) error {
	_, err := scheduler.ReadPollTimes(node.Parameters, "")
	return err
}

// pollTimesProperty is the Poll Times form every polling trigger shows: n8n's
// fields and defaults, so an imported node opens in it as it was.
func pollTimesProperty() node.PropertyDefinition {
	shownFor := func(modes ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(modes))
		for _, mode := range modes {
			conditions = append(conditions, node.VisibilityCondition{Key: "mode", Equals: mode})
		}
		return conditions
	}
	return node.PropertyDefinition{
		Key: "pollTimes", Label: "Poll times", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add poll time"},
		Description: "When to look for new items: every minute when empty, otherwise at each time in the list. " +
			"Every day at 09:00 is " + `{"item": [{"mode": "everyDay", "hour": 9, "minute": 0}]}. ` +
			"Times are in the workflow's timezone, or the server's default when it has none. The first look comes " +
			"right after activation and only notes what is already there.",
		Groups: []node.PropertyGroup{{
			Key: "item", Label: "Poll time",
			Fields: []node.PropertyDefinition{
				{
					Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: scheduler.ModeEveryDay,
					Options: []node.PropertyOption{
						{Label: "Every minute", Value: scheduler.ModeEveryMinute},
						{Label: "Every hour", Value: scheduler.ModeEveryHour},
						{Label: "Every day", Value: scheduler.ModeEveryDay},
						{Label: "Every week", Value: scheduler.ModeEveryWeek},
						{Label: "Every month", Value: scheduler.ModeEveryMonth},
						{Label: "Every X", Value: scheduler.ModeEveryX},
						{Label: "Custom", Value: scheduler.ModeCustom},
					},
				},
				{
					Key: "hour", Label: "Hour", Kind: node.PropertyNumber, Default: scheduler.DefaultTimeHour,
					Description: "0 to 23, in the workflow's timezone.",
					VisibleWhen: shownFor(scheduler.ModeEveryDay, scheduler.ModeEveryWeek, scheduler.ModeEveryMonth),
				},
				{
					Key: "minute", Label: "Minute", Kind: node.PropertyNumber, Default: 0,
					Description: "0 to 59.",
					VisibleWhen: shownFor(scheduler.ModeEveryHour, scheduler.ModeEveryDay, scheduler.ModeEveryWeek, scheduler.ModeEveryMonth),
				},
				{
					Key: "weekday", Label: "Weekday", Kind: node.PropertyOptions, Default: strconv.Itoa(scheduler.DefaultTimeWeekday),
					Options: []node.PropertyOption{
						{Label: "Monday", Value: "1"}, {Label: "Tuesday", Value: "2"}, {Label: "Wednesday", Value: "3"},
						{Label: "Thursday", Value: "4"}, {Label: "Friday", Value: "5"}, {Label: "Saturday", Value: "6"},
						{Label: "Sunday", Value: "0"},
					},
					VisibleWhen: shownFor(scheduler.ModeEveryWeek),
				},
				{
					Key: "dayOfMonth", Label: "Day of month", Kind: node.PropertyNumber, Default: scheduler.DefaultTimeDayOfMonth,
					Description: "1 to 31. A month without that day is skipped rather than moved.",
					VisibleWhen: shownFor(scheduler.ModeEveryMonth),
				},
				{
					Key: "value", Label: "Value", Kind: node.PropertyNumber, Default: scheduler.DefaultTimeValue,
					Description: "How many minutes or hours to wait after each poll.",
					VisibleWhen: shownFor(scheduler.ModeEveryX),
				},
				{
					Key: "unit", Label: "Unit", Kind: node.PropertyOptions, Default: scheduler.DefaultTimeUnit,
					Options: []node.PropertyOption{
						{Label: "Minutes", Value: "minutes"},
						{Label: "Hours", Value: "hours"},
					},
					VisibleWhen: shownFor(scheduler.ModeEveryX),
				},
				{
					Key: "cronExpression", Label: "Cron expression", Kind: node.PropertyString,
					Description: "Five-field cron, or six with a leading seconds field. 0 9 * * 1-5 is every weekday at 09:00.",
					VisibleWhen: shownFor(scheduler.ModeCustom),
				},
			},
		}},
	}
}
