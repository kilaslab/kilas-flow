package cli

import (
	"flag"
	"net/http"
	"strings"
)

// apiKeyVerbs are the caller's own tenant's keys: what an agent, a script or a
// backend authenticates with. Minting and revoking are guarded; a scoped agent
// token may do neither, here or at the server. Listing carries no secret.
func apiKeyVerbs() []Verb {
	return []Verb{
		{
			Path:      "api-key list",
			Example:   `kilasflow api-key list --limit 20`,
			Operation: "list-api-keys",
			Summary:   "list this tenant's API keys, newest first, without any secret (`--limit`, `--cursor`)",
			Flags:     registerPageFlags,
			Run:       runAPIKeyList,
			Human:     humanResourceList("id", "label", "prefix", "scopes", "expiresAt", "revokedAt"),
		},
		{
			Path:      "api-key create",
			NotBlank:  []string{"scope", "workflow", "expires-at"},
			Example:   `kilasflow api-key create --label agent --scope workflow:read --scope workflow:run --yes`,
			Operation: "create-api-key",
			Summary:   "mint an API key for this tenant and print it once (`--label`, `--scope`, `--workflow`, `--expires-at`) (guarded)",
			Guarded:   true,
			Refusal:   "mints a credential for this tenant, and prints it once",
			Flags:     registerAPIKeyCreateFlags,
			Choices:   map[string]Choice{"scope": choice(apiKeyScopes...)},
			Run:       runAPIKeyCreate,
			Human:     printResponse,
		},
		{
			Path:      "api-key revoke",
			Example:   `kilasflow api-key revoke "$KEY_ID" --yes`,
			Operation: "revoke-api-key",
			Summary:   "stop an API key working, at once and for good (guarded)",
			Args:      []Arg{arg("api key id")},
			Guarded:   true,
			Refusal:   "stops an API key working for good, for everything that uses it",
			Run:       runAPIKeyRevoke,
			Human:     printResponse,
		},
	}
}

// apiKeyScopes are the scopes a key can be minted with; a test holds them to
// the server's own list.
var apiKeyScopes = []string{"workflow:read", "workflow:write", "workflow:run", "workflow:activate", "datastore:read", "datastore:write"}

// apiKeyCreateFlags describe the key to mint.
type apiKeyCreateFlags struct {
	label     string
	scopes    stringListFlag
	workflow  string
	expiresAt string
}

func registerAPIKeyCreateFlags(fs *flag.FlagSet) any {
	flags := &apiKeyCreateFlags{}
	fs.StringVar(&flags.label, "label", "", "how this key will be recognised later (required)")
	fs.Var(&flags.scopes, "scope", "what the key may do (repeatable); a key with no scope is tenant-wide and may do everything")
	fs.StringVar(&flags.workflow, "workflow", "", "narrow a scoped key to this workflow id")
	fs.StringVar(&flags.expiresAt, "expires-at", "", "when the key stops working, as an RFC 3339 time; never when left out")

	return flags
}

func runAPIKeyList(ctx *Context, args []string) error {
	if err := refusePositional(args, "api-key list"); err != nil {
		return err
	}
	list, err := ctx.listPage("/api-keys", pageQuery(ctx))
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

func runAPIKeyCreate(ctx *Context, args []string) error {
	if err := refusePositional(args, "api-key create"); err != nil {
		return err
	}
	flags, err := verbFlags[apiKeyCreateFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.label) == "" {
		return usageError("no label: pass --label, so the key can be recognised later")
	}

	return ctx.sendMint(apiPathOf("api-keys"), struct {
		Label      string   `json:"label"`
		Scopes     []string `json:"scopes,omitempty"`
		WorkflowID string   `json:"workflowId,omitempty"`
		ExpiresAt  string   `json:"expiresAt,omitempty"`
	}{
		Label: flags.label, Scopes: flags.scopes,
		WorkflowID: strings.TrimSpace(flags.workflow), ExpiresAt: strings.TrimSpace(flags.expiresAt),
	})
}

// runAPIKeyRevoke revokes a key. The answer is the key's own row with
// revokedAt set, not a 204: the row is kept so an audit has something to name.
func runAPIKeyRevoke(ctx *Context, args []string) error {
	id, err := requireOneID(args, "api key id")
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodDelete, path: apiPathOf("api-keys", id)}, id)
}
