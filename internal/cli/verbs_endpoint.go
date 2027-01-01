package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// endpointVerbs are the API a workspace publishes from its API Endpoint nodes:
// what it serves, who called it, and the keys its callers hold. An endpoint key
// calls those endpoints and nothing else; the management API's own keys are
// `api-key`.
func endpointVerbs() []Verb {
	return []Verb{
		{
			Path:      "endpoint list",
			Example:   `kilasflow endpoint list`,
			Operation: "list-endpoints",
			Summary:   "list the API endpoints active workflows answer, and the address they are served at (`--environment`)",
			Flags:     registerEnvironmentFlag("the side to list: production, or what is on staging"),
			Choices:   map[string]Choice{"environment": choice(environments...)},
			Run:       endpointSideRead("endpoint list", "endpoints"),
			Human:     printResponse,
		},
		{
			Path:      "endpoint openapi",
			Example:   `kilasflow endpoint openapi`,
			Operation: "get-endpoints-openapi",
			Summary:   "read the OpenAPI document of the endpoints this workspace serves (`--environment`)",
			Flags:     registerEnvironmentFlag("the side to describe: production, or what is on staging"),
			Choices:   map[string]Choice{"environment": choice(environments...)},
			Run:       endpointSideRead("endpoint openapi", "endpoints", "openapi.json"),
			Human:     printResponse,
		},
		{
			Path:      "endpoint requests",
			Example:   `kilasflow endpoint requests --outcome serverError --limit 20`,
			Operation: "list-endpoint-requests",
			Summary:   "list recent requests to the endpoints, newest first (`--method`, `--pattern`, `--outcome`, `--environment`, `--before`, `--limit`)",
			Flags:     registerEndpointRequestFlags,
			Choices:   map[string]Choice{"outcome": choice("success", "clientError", "serverError"), "environment": choice(environments...)},
			Run:       runEndpointRequests,
			Human:     printResponse,
		},
		{
			Path:      "endpoint stats",
			Example:   `kilasflow endpoint stats --window 24h`,
			Operation: "get-endpoint-stats",
			Summary:   "count each endpoint's requests, errors and response times over a window (`--window`, `--environment`)",
			Flags:     registerEndpointStatsFlags,
			Choices:   map[string]Choice{"window": choice("1h", "24h", "7d"), "environment": choice(environments...)},
			Run:       runEndpointStats,
			Human:     printResponse,
		},
		{
			Path:      "endpoint host get",
			Example:   `kilasflow endpoint host get --host api.acme.com`,
			Operation: "get-endpoint-host",
			Summary:   "read the host the endpoints are served at, or the DNS record that proves another host before it is set (`--host`)",
			Flags:     registerEndpointHostGetFlags,
			Run:       runEndpointHostGet,
			Human:     printResponse,
		},
		{
			Path:      "endpoint host set",
			Example:   `kilasflow endpoint host set api.acme.com --yes`,
			Operation: "set-endpoint-host",
			Summary:   "serve the endpoints at the root of a host of this workspace's own, proven with a DNS record, in place of the one it had (guarded)",
			Args:      []Arg{arg("host")},
			Guarded:   true,
			Refusal:   "moves where this workspace's API is served; callers of the host it had are answered nothing",
			Run:       runEndpointHostSet,
			Human:     printResponse,
		},
		{
			Path:      "endpoint host clear",
			Example:   `kilasflow endpoint host clear --yes`,
			Operation: "delete-endpoint-host",
			Summary:   "stop serving the endpoints at the workspace's own host; the handle address keeps answering (guarded)",
			Guarded:   true,
			Refusal:   "callers of the workspace's own host are answered nothing from then on",
			Run:       runEndpointHostClear,
			Human:     humanDeletion,
		},
		{
			Path:      "endpoint keys list",
			Example:   `kilasflow endpoint keys list`,
			Operation: "list-endpoint-keys",
			Summary:   "list the keys callers of the endpoints hold, without any secret",
			Run:       runEndpointKeyList,
			Human:     humanResourceList("id", "name", "prefix", "environment", "endpoints", "createdAt"),
		},
		{
			Path:      "endpoint keys create",
			NotBlank:  []string{"endpoint"},
			Example:   `kilasflow endpoint keys create --name partner --endpoint "GET /v1/orders" --rate-limit 60 --yes`,
			Operation: "create-endpoint-key",
			Summary:   "mint a key for callers of the endpoints and print it once (`--name`, `--endpoint`, `--rate-limit`, `--environment`) (guarded)",
			Guarded:   true,
			Refusal:   "mints a key that can call this workspace's API endpoints, and prints it once",
			Flags:     registerEndpointKeyFlags,
			Choices:   map[string]Choice{"environment": choice(environments...)},
			Run:       runEndpointKeyCreate,
			Human:     printResponse,
		},
		{
			Path:      "endpoint keys delete",
			Example:   `kilasflow endpoint keys delete "$ENDPOINT_KEY_ID" --yes`,
			Operation: "delete-endpoint-key",
			Summary:   "revoke an endpoint key; its callers are refused from the next request (guarded)",
			Args:      []Arg{arg("endpoint key id")},
			Guarded:   true,
			Refusal:   "cuts off every caller that uses an endpoint key",
			Run:       runEndpointKeyDelete,
			Human:     humanDeletion,
		},
	}
}

func registerEnvironmentFlag(usage string) func(*flag.FlagSet) any {
	return func(fs *flag.FlagSet) any {
		flags := &environmentFlag{}
		flags.register(fs, usage+" (production when left out)")

		return flags
	}
}

// endpointRead is a read that takes no arguments and no parameters.
func endpointRead(verb string, segments ...string) func(*Context, []string) error {
	return func(ctx *Context, args []string) error {
		if err := refusePositional(args, verb); err != nil {
			return err
		}

		return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf(segments...)}, "")
	}
}

// endpointSideRead is a read of one side of the API that takes nothing else.
func endpointSideRead(verb string, segments ...string) func(*Context, []string) error {
	return func(ctx *Context, args []string) error {
		if err := refusePositional(args, verb); err != nil {
			return err
		}

		flags, err := verbFlags[environmentFlag](ctx)
		if err != nil {
			return err
		}
		query := url.Values{}
		flags.addTo(query)

		return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf(segments...), query: query}, "")
	}
}

// endpointRequestFlags filter the request log.
type endpointRequestFlags struct {
	method  string
	pattern string
	outcome string
	before  uint64
	limit   int
	environmentFlag
}

func registerEndpointRequestFlags(fs *flag.FlagSet) any {
	flags := &endpointRequestFlags{}
	fs.StringVar(&flags.method, "method", "", "only this request method")
	fs.StringVar(&flags.pattern, "pattern", "", "only this route, as its pattern: /v1/users/:id")
	fs.StringVar(&flags.outcome, "outcome", "", "only requests answered below 400 (success), with a 4xx (clientError) or with a 5xx (serverError)")
	flags.register(fs, "the side asked: production or staging (production when left out)")
	fs.Uint64Var(&flags.before, "before", 0, "only requests older than this id: the next value of the page before")
	fs.IntVar(&flags.limit, "limit", 0, "maximum requests to return (server default when 0)")

	return flags
}

func runEndpointRequests(ctx *Context, args []string) error {
	if err := refusePositional(args, "endpoint requests"); err != nil {
		return err
	}
	flags, err := verbFlags[endpointRequestFlags](ctx)
	if err != nil {
		return err
	}

	query := url.Values{}
	setQuery(query, "method", flags.method)
	setQuery(query, "pattern", flags.pattern)
	setQuery(query, "outcome", flags.outcome)
	flags.addTo(query)
	if flags.before > 0 {
		query.Set("before", strconv.FormatUint(flags.before, 10))
	}
	if flags.limit > 0 {
		query.Set("limit", strconv.Itoa(flags.limit))
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("endpoints", "requests"), query: query}, "")
}

// endpointStatsFlags carry the window.
type endpointStatsFlags struct {
	window string
	environmentFlag
}

func registerEndpointStatsFlags(fs *flag.FlagSet) any {
	flags := &endpointStatsFlags{}
	fs.StringVar(&flags.window, "window", "", "how far back to count: 1h, 24h or 7d (24h when left out)")
	flags.register(fs, "the side to count: production or staging (production when left out)")

	return flags
}

func runEndpointStats(ctx *Context, args []string) error {
	if err := refusePositional(args, "endpoint stats"); err != nil {
		return err
	}
	flags, err := verbFlags[endpointStatsFlags](ctx)
	if err != nil {
		return err
	}

	query := url.Values{}
	setQuery(query, "window", flags.window)
	flags.addTo(query)

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("endpoints", "stats"), query: query}, "")
}

// registerEndpointHostGetFlags attaches --host.
func registerEndpointHostGetFlags(fs *flag.FlagSet) any {
	return fs.String("host", "", "a host the workspace may set, to read its DNS record (default: the one it has)")
}

func runEndpointHostGet(ctx *Context, args []string) error {
	if err := refusePositional(args, "endpoint host get"); err != nil {
		return err
	}
	query := url.Values{}
	if host := *ctx.VerbFlags.(*string); host != "" {
		query.Set("host", host)
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("endpoints", "host"), query: query}, "")
}

func runEndpointHostSet(ctx *Context, args []string) error {
	host, err := requireOneID(args, "host")
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Host string `json:"host"`
	}{Host: host})
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPut, path: apiPathOf("endpoints", "host"), body: body}, host)
}

func runEndpointHostClear(ctx *Context, args []string) error {
	if err := refusePositional(args, "endpoint host clear"); err != nil {
		return err
	}

	return ctx.deleteResource(apiPathOf("endpoints", "host"), "host")
}

func runEndpointKeyList(ctx *Context, args []string) error {
	if err := refusePositional(args, "endpoint keys list"); err != nil {
		return err
	}
	list, err := ctx.listPage("/endpoint-keys", nil)
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// endpointKeyFlags describe the key to mint.
type endpointKeyFlags struct {
	name      string
	endpoints stringListFlag
	rateLimit int
	environmentFlag
}

func registerEndpointKeyFlags(fs *flag.FlagSet) any {
	flags := &endpointKeyFlags{}
	fs.StringVar(&flags.name, "name", "", "a name telling keys apart, at most 64 characters (required)")
	fs.Var(&flags.endpoints, "endpoint", `an endpoint the key may call, as "METHOD /v1/path" (repeatable); every endpoint when left out`)
	fs.IntVar(&flags.rateLimit, "rate-limit", 0, "requests a minute across every endpoint the key calls; 0 is no limit of its own")
	flags.register(fs, "the side the key calls, and the only one: production or staging (production when left out)")

	return flags
}

func runEndpointKeyCreate(ctx *Context, args []string) error {
	if err := refusePositional(args, "endpoint keys create"); err != nil {
		return err
	}
	flags, err := verbFlags[endpointKeyFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.name) == "" {
		return usageError("no name: pass --name, so the key can be told apart later")
	}
	if flags.rateLimit < 0 {
		return usageError("--rate-limit takes a whole number of requests a minute, 0 or more")
	}

	return ctx.sendMint(apiPathOf("endpoint-keys"), struct {
		Name               string   `json:"name"`
		Endpoints          []string `json:"endpoints,omitempty"`
		RateLimitPerMinute int      `json:"rateLimitPerMinute,omitempty"`
		Environment        string   `json:"environment,omitempty"`
	}{Name: flags.name, Endpoints: flags.endpoints, RateLimitPerMinute: flags.rateLimit, Environment: flags.environment})
}

func runEndpointKeyDelete(ctx *Context, args []string) error {
	id, err := requireOneID(args, "endpoint key id")
	if err != nil {
		return err
	}

	return ctx.deleteResource(apiPathOf("endpoint-keys", id), id)
}
