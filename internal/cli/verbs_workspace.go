package cli

import (
	"flag"
	"net/http"
	"net/url"
	"strconv"
)

// workspaceVerbs are the workspace-wide reads (its counts, its usage, its
// outbound notifications) and the one write a host makes for its own page: an
// embed session.
//
// `embed create-session` is guarded because it mints a credential. The server
// refuses a scoped key the mint, so the authority half is its own rule. There is
// no verb for a stream ticket: it is what a browser's EventSource spends because
// it cannot send a header, and `exec trace` and `exec tail` already stream with
// the caller's own credential.
func workspaceVerbs() []Verb {
	return []Verb{
		{
			Path:      "overview",
			Example:   `kilasflow overview`,
			Operation: "get-overview",
			Summary:   "read this workspace's counts and its last 24 hours of runs, with the newest failures",
			Run:       endpointRead("overview", "overview"),
			Human:     printResponse,
		},
		{
			Path:      "usage",
			Example:   `kilasflow usage --granularity total`,
			Operation: "get-usage",
			Summary:   "read what this tenant used over a range of UTC days: runs, run time, model calls and tokens (`--from`, `--to`, `--granularity`)",
			Flags:     registerUsageFlags,
			Choices:   usageChoices(),
			Run:       runUsage,
			Human:     printResponse,
		},
		{
			Path:      "notification deliveries",
			Example:   `kilasflow notification deliveries --status dead --limit 20`,
			Operation: "list-notification-deliveries",
			Summary:   "list outbound notifications and whether they were delivered, newest first (`--status`, `--limit`)",
			Flags:     registerDeliveryFlags,
			Choices:   map[string]Choice{"status": choice("pending", "delivered", "dead")},
			Run:       runNotificationDeliveries,
			Human:     humanResourceList("id", "type", "status", "attempts", "lastStatusCode", "createdAt"),
		},
		{
			Path:      "embed create-session",
			Example:   `kilasflow embed create-session --file embed-session.json --yes`,
			Operation: "create-embed-session",
			Summary:   "mint a short-lived session token for an embedded editor or data table and print it once (`--file <path>|-`) (guarded)",
			Guarded:   true,
			Refusal:   "mints a token a web page can use against this tenant, and prints it once",
			Flags:     registerCreateFlags("embed session"),
			Run:       runEmbedCreateSession,
			Human:     printResponse,
		},
	}
}

// usageFlags are the range and the grouping of a usage report.
type usageFlags struct {
	from        string
	to          string
	granularity string
}

func registerUsageFlags(fs *flag.FlagSet) any {
	flags := &usageFlags{}
	fs.StringVar(&flags.from, "from", "", "first UTC day, as YYYY-MM-DD; the first of this month when left out")
	fs.StringVar(&flags.to, "to", "", "last UTC day, inclusive, as YYYY-MM-DD; today when left out")
	fs.StringVar(&flags.granularity, "granularity", "", "group by day, by month, or into one total (day when left out)")

	return flags
}

// usageChoices is the closed set --granularity takes.
func usageChoices() map[string]Choice {
	return map[string]Choice{"granularity": choice("day", "month", "total")}
}

func (f *usageFlags) query() url.Values {
	query := url.Values{}
	setQuery(query, "from", f.from)
	setQuery(query, "to", f.to)
	setQuery(query, "granularity", f.granularity)

	return query
}

func runUsage(ctx *Context, args []string) error {
	if err := refusePositional(args, "usage"); err != nil {
		return err
	}
	flags, err := verbFlags[usageFlags](ctx)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("usage"), query: flags.query()}, "")
}

// deliveryFlags filter the notification log.
type deliveryFlags struct {
	status string
	limit  int
}

func registerDeliveryFlags(fs *flag.FlagSet) any {
	flags := &deliveryFlags{}
	fs.StringVar(&flags.status, "status", "", "only notifications in this state: pending, delivered or dead")
	fs.IntVar(&flags.limit, "limit", 0, "maximum notifications to return (server default when 0)")

	return flags
}

func runNotificationDeliveries(ctx *Context, args []string) error {
	if err := refusePositional(args, "notification deliveries"); err != nil {
		return err
	}
	flags, err := verbFlags[deliveryFlags](ctx)
	if err != nil {
		return err
	}

	query := url.Values{}
	setQuery(query, "status", flags.status)
	if flags.limit > 0 {
		query.Set("limit", strconv.Itoa(flags.limit))
	}
	list, err := ctx.listPage("/notifications/deliveries", query)
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// runEmbedCreateSession mints a session from a document, unchanged: which one
// subject it opens, its scopes and the exact origin are the host's decision, and
// the body has more shapes than flags would carry.
func runEmbedCreateSession(ctx *Context, args []string) error {
	if err := refusePositional(args, "embed create-session"); err != nil {
		return err
	}
	if err := ctx.sendFile(apiPathOf("embed-sessions"), ""); err != nil {
		return err
	}
	ctx.primaryFromToken()

	return nil
}
