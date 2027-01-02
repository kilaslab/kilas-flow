package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/url"
	"strings"
)

// tenantAdminVerbs are the operator's writes on a tenant and its accounts, and
// the usage report that goes with them.
//
// Every write is guarded. The server holds each to the operator credential, so
// the authority half of the guard is the server's own rule moved in front of the
// request, and the consent half is there because each one decides who may get
// into the deployment: a tenant, a key, an account, a password.
//
// A password has no flag. It would land in shell history and in the process
// listing, which is why `auth login --token <value>` is refused too, so the two
// verbs that carry one read it from --file. Over MCP they are published like
// `credential create`, which carries a secret the same way: the inline
// document's description says the password becomes part of the client's
// transcript, and file keeps it out. They are not withheld the way `auth login`
// is, because that verb is withheld for writing a credential this server would
// not use, and the escape hatch reaches these two operations either way.
func tenantAdminVerbs() []Verb {
	return []Verb{
		{
			Path:      "tenant create",
			Example:   `kilasflow tenant create globex --name "Globex" --yes`,
			Operation: "create-tenant",
			Summary:   "add a tenant (`--name`, the id when left out) (operator credential, guarded)",
			Args:      []Arg{arg("new tenant id")},
			Guarded:   true,
			Refusal:   "adds a tenant to this deployment",
			Flags:     registerTenantCreateFlags,
			Run:       runTenantCreate,
			Human:     printResponse,
		},
		{
			Path:      "tenant update",
			Example:   `kilasflow tenant update acme --settings '{"limits":{"maxActiveWorkflows":50}}' --yes`,
			Operation: "update-tenant",
			Summary:   "merge a patch into a tenant's settings (`--settings`) (operator credential, guarded)",
			Args:      []Arg{arg("tenant id")},
			Guarded:   true,
			Refusal:   "changes the limits and settings a tenant runs under",
			Flags:     registerTenantUpdateFlags,
			Run:       runTenantUpdate,
			Human:     printResponse,
		},
		{
			Path:      "tenant hosts list",
			Example:   `kilasflow tenant hosts list`,
			Operation: "list-endpoint-hosts",
			Summary:   "list the host each workspace's API is served at (operator credential)",
			Run:       runTenantHostList,
			Human:     humanResourceList("host", "tenantId"),
		},
		{
			Path:      "tenant hosts remove",
			Example:   `kilasflow tenant hosts remove api.acme.com --yes`,
			Operation: "remove-endpoint-host",
			Summary:   "take an API host from the workspace that has it (operator credential, guarded)",
			Args:      []Arg{arg("endpoint host")},
			Guarded:   true,
			Refusal:   "stops serving a workspace's API at its host",
			Run:       runTenantHostRemove,
			Human:     humanDeletion,
		},
		{
			Path:      "tenant usage",
			Example:   `kilasflow tenant usage acme --granularity month`,
			Operation: "get-tenant-usage",
			Summary:   "read what a tenant used over a range of UTC days (`--from`, `--to`, `--granularity`) (operator credential)",
			Args:      []Arg{arg("tenant id")},
			Flags:     registerUsageFlags,
			Choices:   usageChoices(),
			Run:       runTenantUsage,
			Human:     printResponse,
		},
		{
			Path:      "tenant create-key",
			Example:   `kilasflow tenant create-key acme --label "acme backend" --yes`,
			Operation: "create-tenant-api-key",
			Summary:   "mint a tenant-wide API key for a tenant and print it once (`--label`) (operator credential, guarded)",
			Args:      []Arg{arg("tenant id")},
			Guarded:   true,
			Refusal:   "mints a credential with full access to a tenant, and prints it once",
			Flags:     registerKeyLabelFlags,
			Run:       runTenantCreateKey,
			Human:     printResponse,
		},
		{
			Path:      "tenant users create",
			Example:   `kilasflow tenant users create acme --file account.json --yes --quiet`,
			Operation: "create-tenant-user",
			Summary:   "create a dashboard account that can sign in at once, from a document with email, name and password (`--file <path>|-`) (operator credential, guarded)",
			Args:      []Arg{arg("tenant id")},
			Guarded:   true,
			Refusal:   "creates an account that can sign in to a tenant",
			Flags:     registerCreateFlags("account"),
			Run:       runTenantUserCreate,
			Human:     printResponse,
		},
		{
			Path:      "tenant users disable",
			Example:   `kilasflow tenant users disable acme "$USER_ID" --yes`,
			Operation: "disable-tenant-user",
			Summary:   "stop an account signing in, keeping what it authored (operator credential, guarded)",
			Args:      []Arg{arg("tenant id"), arg("user id")},
			Guarded:   true,
			Refusal:   "locks a person out of a tenant",
			Run:       runTenantUserDisable,
			Human:     printResponse,
		},
		{
			Path:      "tenant users enable",
			Example:   `kilasflow tenant users enable acme "$USER_ID" --yes`,
			Operation: "enable-tenant-user",
			Summary:   "let a disabled account sign in again with its existing password (operator credential, guarded)",
			Args:      []Arg{arg("tenant id"), arg("user id")},
			Guarded:   true,
			Refusal:   "lets a disabled account sign in to a tenant again",
			Run:       runTenantUserEnable,
			Human:     printResponse,
		},
		{
			Path:      "tenant users set-password",
			Example:   `kilasflow tenant users set-password acme "$USER_ID" --file password.json --yes`,
			Operation: "set-tenant-user-password",
			Summary:   "replace an account's password, from a document with password (`--file <path>|-`) (operator credential, guarded)",
			Args:      []Arg{arg("tenant id"), arg("user id")},
			Guarded:   true,
			Refusal:   "replaces a person's password and ends their sessions",
			Flags:     registerCreateFlags("password"),
			Run:       runTenantUserSetPassword,
			Human:     printResponse,
		},
	}
}

// tenantCreateFlags carry the new tenant's display name.
type tenantCreateFlags struct{ name string }

func registerTenantCreateFlags(fs *flag.FlagSet) any {
	flags := &tenantCreateFlags{}
	fs.StringVar(&flags.name, "name", "", "display name; the tenant id when left out")

	return flags
}

// tenantUpdateFlags carry the settings patch.
type tenantUpdateFlags struct{ settings string }

func registerTenantUpdateFlags(fs *flag.FlagSet) any {
	flags := &tenantUpdateFlags{}
	fs.StringVar(&flags.settings, "settings", "", "the settings to merge, as a JSON object, @<file>, or - for stdin: one object per section, null to remove a section or a field")

	return flags
}

// keyLabelFlags carry the label a key is recognised by later.
type keyLabelFlags struct{ label string }

func registerKeyLabelFlags(fs *flag.FlagSet) any {
	flags := &keyLabelFlags{}
	fs.StringVar(&flags.label, "label", "", "how this key will be recognised later (required)")

	return flags
}

// runTenantCreate adds a tenant. The API requires a name, so a caller that gave
// none gets the id for one.
func runTenantCreate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "new tenant id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[tenantCreateFlags](ctx)
	if err != nil {
		return err
	}

	name := flags.name
	if strings.TrimSpace(name) == "" {
		name = id
	}

	return ctx.sendJSON(http.MethodPost, apiPathOf("tenants"), struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}{ID: id, Name: name}, id)
}

// runTenantUpdate merges a patch into the tenant's settings. The server applies
// it as a JSON merge patch: a section or a field set to null is removed, and
// what the patch does not name stays as it is.
func runTenantHostList(ctx *Context, args []string) error {
	if err := refusePositional(args, "tenant hosts list"); err != nil {
		return err
	}
	list, err := ctx.listPage(apiPathOf("endpoint-hosts"), nil)
	if err != nil {
		return err
	}

	return listPageResultField(ctx, list, "host")
}

func runTenantHostRemove(ctx *Context, args []string) error {
	host, err := requireOneID(args, "endpoint host")
	if err != nil {
		return err
	}

	return ctx.deleteResource(apiPathOf("endpoint-hosts", host), host)
}

func runTenantUpdate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "tenant id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[tenantUpdateFlags](ctx)
	if err != nil {
		return err
	}
	settings, err := ctx.jsonObjectFlag("settings", flags.settings)
	if err != nil {
		return err
	}

	return ctx.sendJSON(http.MethodPatch, apiPathOf("tenants", id), struct {
		Settings json.RawMessage `json:"settings"`
	}{Settings: settings}, id)
}

// runTenantUsage reads one tenant's metered usage.
func runTenantUsage(ctx *Context, args []string) error {
	id, err := requireOneID(args, "tenant id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[usageFlags](ctx)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("tenants", id, "usage"), query: flags.query()}, id)
}

// runTenantCreateKey mints a key on another tenant's behalf.
func runTenantCreateKey(ctx *Context, args []string) error {
	id, err := requireOneID(args, "tenant id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[keyLabelFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.label) == "" {
		return usageError("no label: pass --label, so the key can be recognised later")
	}

	return ctx.sendMint(apiPathOf("tenants", id, "api-keys"), struct {
		Label string `json:"label"`
	}{Label: flags.label})
}

// runTenantUserCreate creates an account from a document, unchanged.
func runTenantUserCreate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "tenant id")
	if err != nil {
		return err
	}

	return ctx.sendFile(apiPathOf("tenants", id, "users"), "")
}

func runTenantUserDisable(ctx *Context, args []string) error {
	return tenantUserAction(ctx, args, "disable")
}

func runTenantUserEnable(ctx *Context, args []string) error {
	return tenantUserAction(ctx, args, "enable")
}

// tenantUserAction posts one of the account operations that take no body.
func tenantUserAction(ctx *Context, args []string, action string) error {
	id, userID, err := requireTwoIDs(args, "tenant id", "user id")
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: apiPathOf("tenants", id, "users", userID, action)}, userID)
}

// runTenantUserSetPassword replaces an account's password from a document.
func runTenantUserSetPassword(ctx *Context, args []string) error {
	id, userID, err := requireTwoIDs(args, "tenant id", "user id")
	if err != nil {
		return err
	}

	return ctx.sendFile(apiPathOf("tenants", id, "users", userID, "password"), userID)
}

// sendJSON renders body and sends it.
func (ctx *Context) sendJSON(method, path string, body any, primary string) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return usageError("could not render the request: %v", err)
	}

	return ctx.send(apiRequest{method: method, path: path, body: encoded}, primary)
}

// sendMint creates a credential whose secret the server shows once.
//
// --quiet prints the secret rather than an id, unlike every other create: the
// response is the only place it will ever be, so a --quiet that printed the id
// would mint a key nobody holds.
func (ctx *Context) sendMint(path string, body any) error {
	if err := ctx.sendJSON(http.MethodPost, path, body, ""); err != nil {
		return err
	}
	ctx.primaryFromToken()

	return nil
}

// primaryFromToken makes a minted token what --quiet prints.
func (ctx *Context) primaryFromToken() {
	if raw, ok := ctx.Data.(json.RawMessage); ok {
		if token := fieldValue(raw, "token"); token != "" {
			ctx.Primary = token
		}
	}
}

// sendFile posts the document --file names, unchanged.
func (ctx *Context) sendFile(path, primary string) error {
	body, err := credentialDocument(ctx, ctx.Verb.Path)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: path, body: body}, primary)
}

// setQuery adds a parameter the caller gave a value, and leaves an empty one to
// the server's own default.
func setQuery(query url.Values, name, value string) {
	if value = strings.TrimSpace(value); value != "" {
		query.Set(name, value)
	}
}
