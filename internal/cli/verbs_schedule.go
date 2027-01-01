package cli

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// scheduleVerbs are the cron schedule verbs.
//
// create, update and delete are guarded: a schedule runs a workflow with nobody
// there, again and again, so when one runs is the user's decision (design
// §4.7). They ask for consent only: the server lets a scoped token that holds
// workflow:write make them.
// preview answers from the expression alone and stores nothing, so an agent can
// show the user when a schedule would fire before asking for that decision.
func scheduleVerbs() []Verb {
	return []Verb{
		{
			Path:      "schedule list",
			Example:   `kilasflow schedule list --limit 20`,
			Operation: "list-schedules",
			Summary:   "list cron schedules, each in plain words too (`--limit`, `--cursor`, `--locale`)",
			Flags:     registerScheduleListFlags,
			Choices:   map[string]Choice{"locale": choice("en", "id")},
			Run:       runScheduleList,
			Human:     humanResourceList("id", "workflowId", "cron", "description", "active", "nextRunAt"),
		},
		{
			Path:      "schedule preview",
			Example:   `kilasflow schedule preview --cron "TZ=Asia/Jakarta 0 9 * * 1-5" --count 5`,
			Operation: "preview-schedule",
			Summary:   "read a cron expression in plain words with its next run times, storing nothing (`--cron`)",
			Flags:     registerSchedulePreviewFlags,
			Choices:   map[string]Choice{"locale": choice("en", "id")},
			Run:       runSchedulePreview,
			Human:     printResponse,
		},
		{
			Path:      "schedule timezones",
			Example:   `kilasflow schedule timezones --quiet`,
			Operation: "list-schedule-timezones",
			Summary:   "list the time zones a cron expression's TZ= prefix takes",
			Run:       runScheduleTimezones,
			Human:     printResponse,
		},
		{
			Path:        "schedule create",
			NotBlank:    []string{"node", "active"},
			Example:     `kilasflow schedule create "$WORKFLOW_ID" --cron "0 9 * * *" --active false --yes --quiet`,
			Operation:   "create-schedule",
			Summary:     "run a workflow on a cron expression (`--cron`, `--node`, `--active`, guarded)",
			Args:        []Arg{arg("workflow id")},
			Flags:       registerScheduleCreateFlags,
			Choices:     map[string]Choice{"active": choice("true", "false")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "makes a workflow run on its own at the times it names",
			Run:         runScheduleCreate,
			Human:       humanSchedule,
		},
		{
			Path:        "schedule update",
			NotBlank:    []string{"cron", "active"},
			Example:     `kilasflow schedule update "$SCHEDULE_ID" --cron "0 8 * * *" --yes`,
			Operation:   "update-schedule",
			Summary:     "change when a schedule fires, or pause and resume it (`--cron`, `--active`, guarded)",
			Args:        []Arg{arg("schedule id")},
			Flags:       registerScheduleUpdateFlags,
			Choices:     map[string]Choice{"active": choice("true", "false")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "changes when a workflow runs on its own",
			Usage:       scheduleUpdateUsage,
			Run:         runScheduleUpdate,
			Human:       humanSchedule,
		},
		{
			Path:        "schedule delete",
			Example:     `kilasflow schedule delete "$SCHEDULE_ID" --yes`,
			Operation:   "delete-schedule",
			Summary:     "delete a schedule, so its workflow no longer runs on it (guarded)",
			Args:        []Arg{arg("schedule id")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "deletes a schedule",
			Run:         runScheduleDelete,
			Human:       humanDeletion,
		},
	}
}

type scheduleListFlags struct {
	pageFlags
	locale string
}

func registerScheduleListFlags(fs *flag.FlagSet) any {
	flags := &scheduleListFlags{}
	fs.IntVar(&flags.limit, "limit", 0, "maximum items to return (server default when 0)")
	fs.StringVar(&flags.cursor, "cursor", "", "opaque cursor from a previous page")
	fs.StringVar(&flags.locale, "locale", "", "language of each description")

	return flags
}

// runScheduleList reads one page of schedules.
func runScheduleList(ctx *Context, args []string) error {
	if err := refusePositional(args, "schedule list"); err != nil {
		return err
	}

	flags, err := verbFlags[scheduleListFlags](ctx)
	if err != nil {
		return err
	}
	query := flags.query()
	if locale := strings.TrimSpace(flags.locale); locale != "" {
		query.Set("locale", locale)
	}
	list, err := ctx.listPage("/schedules", query)
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

const scheduleCronUsage = "cron expression: five fields, or six with a leading seconds field, read in UTC unless it starts with a zone, as in TZ=Asia/Jakarta 0 9 * * *"

type schedulePreviewFlags struct {
	cron   string
	count  int
	locale string
}

func registerSchedulePreviewFlags(fs *flag.FlagSet) any {
	flags := &schedulePreviewFlags{}
	fs.StringVar(&flags.cron, "cron", "", scheduleCronUsage)
	fs.IntVar(&flags.count, "count", 0, "how many upcoming run times to return, 1 to 10 (server default when 0)")
	fs.StringVar(&flags.locale, "locale", "", "language of the description")

	return flags
}

func runSchedulePreview(ctx *Context, args []string) error {
	if err := refusePositional(args, "schedule preview"); err != nil {
		return err
	}
	flags, err := verbFlags[schedulePreviewFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.cron) == "" {
		return usageError("no cron expression: pass --cron, as in --cron \"0 9 * * *\"")
	}
	query := url.Values{"cron": []string{flags.cron}}
	if flags.count != 0 {
		query.Set("count", strconv.Itoa(flags.count))
	}
	if locale := strings.TrimSpace(flags.locale); locale != "" {
		query.Set("locale", locale)
	}
	if err := ctx.send(apiRequest{method: http.MethodGet, path: "/schedules/preview", query: query}, ""); err != nil {
		return err
	}
	if raw, ok := ctx.Data.(json.RawMessage); ok {
		var preview struct {
			NextRuns []string `json:"nextRuns"`
		}
		if json.Unmarshal(raw, &preview) == nil {
			ctx.Primary = strings.Join(preview.NextRuns, "\n")
		}
	}

	return nil
}

func runScheduleTimezones(ctx *Context, args []string) error {
	if err := refusePositional(args, "schedule timezones"); err != nil {
		return err
	}
	if err := ctx.send(apiRequest{method: http.MethodGet, path: "/schedules/timezones"}, ""); err != nil {
		return err
	}
	if raw, ok := ctx.Data.(json.RawMessage); ok {
		var answer struct {
			Timezones []string `json:"timezones"`
		}
		if json.Unmarshal(raw, &answer) == nil {
			ctx.Primary = strings.Join(answer.Timezones, "\n")
		}
	}

	return nil
}

// scheduleBody is what a create and an update send. An update carries only the
// expression and the state: the workflow and the node a schedule was created
// for never change.
type scheduleBody struct {
	WorkflowID string `json:"workflowId,omitempty"`
	NodeID     string `json:"nodeId,omitempty"`
	Cron       string `json:"cron"`
	Active     bool   `json:"active"`
}

type scheduleCreateFlags struct {
	cron   string
	node   string
	active string
}

func registerScheduleCreateFlags(fs *flag.FlagSet) any {
	flags := &scheduleCreateFlags{}
	fs.StringVar(&flags.cron, "cron", "", scheduleCronUsage)
	fs.StringVar(&flags.node, "node", "", "id of the schedule trigger node a run starts from; omit to start from every trigger")
	fs.StringVar(&flags.active, "active", "true", "whether the schedule fires: true, or false to store it paused")

	return flags
}

func runScheduleCreate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[scheduleCreateFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.cron) == "" {
		return usageError("no cron expression: pass --cron, as in --cron \"0 9 * * *\"")
	}
	active, err := parseActiveFlag(flags.active)
	if err != nil {
		return err
	}

	body, err := json.Marshal(scheduleBody{
		WorkflowID: id, NodeID: strings.TrimSpace(flags.node), Cron: flags.cron, Active: !active.set || active.value,
	})
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: "/schedules", body: body}, "")
}

type scheduleUpdateFlags struct {
	cron   string
	active string
}

func registerScheduleUpdateFlags(fs *flag.FlagSet) any {
	flags := &scheduleUpdateFlags{}
	fs.StringVar(&flags.cron, "cron", "", scheduleCronUsage+"; omit to keep the stored one")
	fs.StringVar(&flags.active, "active", "", "true resumes the schedule and false pauses it; omit to leave it as it is")

	return flags
}

// scheduleUpdateUsage refuses an update that changes nothing before anything
// is sent.
func scheduleUpdateUsage(ctx *Context, args []string) error {
	if _, err := requireOneID(args, "schedule id"); err != nil {
		return err
	}
	flags, err := verbFlags[scheduleUpdateFlags](ctx)
	if err != nil {
		return err
	}
	if _, err := parseActiveFlag(flags.active); err != nil {
		return err
	}
	if strings.TrimSpace(flags.cron) == "" && strings.TrimSpace(flags.active) == "" {
		return usageError("nothing to change: pass --cron, --active true|false, or both")
	}

	return nil
}

// runScheduleUpdate replaces a schedule's expression and state.
//
// The operation takes both every time, so whichever the caller left out is read
// from the stored schedule first. There is no operation that reads one, so the
// listing is walked for it: without that, pausing a schedule would mean knowing
// its expression, and a caller who guessed would change when it fires.
func runScheduleUpdate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "schedule id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[scheduleUpdateFlags](ctx)
	if err != nil {
		return err
	}
	active, err := parseActiveFlag(flags.active)
	if err != nil {
		return err
	}

	body := scheduleBody{Cron: flags.cron, Active: active.value}
	if strings.TrimSpace(flags.cron) == "" || !active.set {
		stored, err := findSchedule(ctx, id)
		if err != nil {
			return err
		}
		if strings.TrimSpace(flags.cron) == "" {
			body.Cron = stored.Cron
		}
		if !active.set {
			body.Active = stored.Active
		}
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPut, path: apiPathOf("schedules", id), body: encoded}, id)
}

// findSchedule reads one schedule out of the listing.
func findSchedule(ctx *Context, id string) (scheduleBody, error) {
	var (
		stored  scheduleBody
		found   bool
		invalid error
	)
	err := ctx.walkPages("/schedules", url.Values{}, func(item json.RawMessage) bool {
		if fieldText(item, "id") != id {
			return true
		}
		found = true
		invalid = json.Unmarshal(item, &stored)

		return false
	})
	if err != nil {
		return scheduleBody{}, err
	}
	if !found {
		return scheduleBody{}, &ExitError{
			Code: ExitNotFound, ErrCode: "not_found", Message: "no schedule " + id,
			Next: "run `kilasflow schedule list` to see what exists",
		}
	}
	if invalid != nil {
		return scheduleBody{}, &ExitError{
			Code: ExitFailure, ErrCode: "unexpected_response",
			Message: "schedule " + id + " is not the shape this CLI expects: " + invalid.Error(),
		}
	}

	return stored, nil
}

func runScheduleDelete(ctx *Context, args []string) error {
	id, err := requireOneID(args, "schedule id")
	if err != nil {
		return err
	}

	return ctx.deleteResource(apiPathOf("schedules", id), id)
}

// humanSchedule prints one schedule as the lines that say when it runs what.
func humanSchedule(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	if !ok {
		printJSONValue(w, data)

		return
	}
	lines := [][2]string{
		{"id", fieldText(raw, "id")},
		{"workflow", fieldText(raw, "workflowId")},
		{"cron", fieldText(raw, "cron")},
		{"active", strconv.FormatBool(fieldActive(raw))},
		{"next run", fieldText(raw, "nextRunAt")},
	}
	for field, unit := range map[string]string{"everyWeeks": " weeks", "everyDays": " days", "everyMonths": " months", "everyHours": " hours", "everyMinutes": " minutes"} {
		if count, _ := fieldOf(raw, field).(float64); count > 1 {
			// The expression alone reads as every week, or as days that begin again.
			lines = slices.Insert(lines, 3, [2]string{"every", strconv.Itoa(int(count)) + unit})
		}
	}
	printKV(w, lines)
}
