package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"strings"
	"time"
)

// eventVerbs publish a host event, which starts every active workflow that
// listens for its type. It is unguarded for the reason `run` is: what it can
// start has already been activated.
func eventVerbs() []Verb {
	return []Verb{
		{
			Path:      "event publish",
			NotBlank:  []string{"event-id", "idempotency-key"},
			Example:   `kilasflow event publish order.paid --payload '{"orderId":"A-1"}'`,
			Operation: "publish-event",
			Summary:   "publish an event, starting every active workflow that listens for its type (`--payload`)",
			Args:      []Arg{arg("event type")},
			Flags:     registerEventFlags,
			Run:       runEventPublish,
			Human:     printResponse,
		},
		{
			Path:      "event subscriptions",
			Example:   `kilasflow event subscriptions`,
			Operation: "list-event-subscriptions",
			Summary:   "list the event types at least one active workflow listens for",
			Run:       runEventSubscriptions,
			Human:     printResponse,
		},
	}
}

// runEventSubscriptions lists the types a publish would reach somebody with.
func runEventSubscriptions(ctx *Context, args []string) error {
	if err := refusePositional(args, "event subscriptions"); err != nil {
		return err
	}
	return ctx.send(apiRequest{method: http.MethodGet, path: "/events/subscriptions"}, "")
}

// eventFlags are the event beside its type.
type eventFlags struct {
	payload        string
	eventID        string
	occurredAt     string
	customData     string
	idempotencyKey string
}

// registerEventFlags attaches the event's fields.
func registerEventFlags(fs *flag.FlagSet) any {
	flags := &eventFlags{}
	fs.StringVar(&flags.payload, "payload", "", "the event's body as JSON, @<file>, or - for stdin; each workflow receives it as the trigger item's payload")
	fs.StringVar(&flags.eventID, "event-id", "", "your own id for the event; publishing it again within five minutes reaches each workflow once")
	fs.StringVar(&flags.occurredAt, "occurred-at", "", "when the event happened, as an RFC 3339 time; defaults to now")
	fs.StringVar(&flags.customData, "custom-data", "", "labels for each run it starts as a JSON object of strings, @<file>, or - for stdin; the run history shows them and execution list filters by them")
	registerIdempotencyFlag(fs, &flags.idempotencyKey)

	return flags
}

// runEventPublish publishes one event.
func runEventPublish(ctx *Context, args []string) error {
	eventType, err := requireOneID(args, "event type")
	if err != nil {
		return err
	}
	flags, err := verbFlags[eventFlags](ctx)
	if err != nil {
		return err
	}

	event := struct {
		Type       string          `json:"type"`
		Payload    json.RawMessage `json:"payload,omitempty"`
		EventID    string          `json:"eventId,omitempty"`
		OccurredAt string          `json:"occurredAt,omitempty"`
		CustomData json.RawMessage `json:"customData,omitempty"`
	}{Type: eventType, EventID: strings.TrimSpace(flags.eventID), OccurredAt: strings.TrimSpace(flags.occurredAt)}
	if event.OccurredAt != "" {
		if _, err := time.Parse(time.RFC3339, event.OccurredAt); err != nil {
			return usageError("--occurred-at takes an RFC 3339 time, such as 2026-12-22T09:00:00Z; got %q", event.OccurredAt)
		}
	}
	if strings.TrimSpace(flags.payload) != "" {
		if event.Payload, err = ctx.jsonFlag("payload", flags.payload); err != nil {
			return err
		}
	}
	if strings.TrimSpace(flags.customData) != "" {
		if event.CustomData, err = ctx.jsonObjectFlag("custom-data", flags.customData); err != nil {
			return err
		}
	}
	body, err := json.Marshal(event)
	if err != nil {
		return usageError("could not render the event: %v", err)
	}

	return ctx.send(apiRequest{
		method: http.MethodPost, path: "/events", header: idempotencyHeader(flags.idempotencyKey), body: body,
	}, "")
}
