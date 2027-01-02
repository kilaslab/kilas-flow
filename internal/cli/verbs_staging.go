package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/url"
	"strings"
)

// stagingVerbs put one revision of a workflow's API beside the published one,
// at an address, with credentials and with data of its own, and move production
// forward to it or back.
func stagingVerbs() []Verb {
	return []Verb{
		{
			Path:      "workflow staging get",
			Example:   `kilasflow workflow staging get "$API_WORKFLOW_ID"`,
			Operation: "get-workflow-staging",
			Summary: "read what is on staging, its address, the revision in production, the one a rollback goes back to, " +
				"and what staging still needs a counterpart for",
			Args:  []Arg{arg("workflow id")},
			Run:   runWorkflowStagingGet,
			Human: printResponse,
		},
		{
			Path:      "workflow staging set",
			NotBlank:  []string{"revision"},
			Example:   `kilasflow workflow staging set "$API_WORKFLOW_ID" --credential "$CREDENTIAL_ID=$TEST_CREDENTIAL_ID" --yes`,
			Operation: "stage-workflow",
			Summary: "serve a revision's API endpoints at the staging address, with the test credentials and tables chosen for it; " +
				"production does not change (`--revision`, `--credential`, `--data-table`, `--workflow`, `--collection`, `--allow`, `--reason`, guarded)",
			Args:    []Arg{arg("workflow id")},
			Flags:   registerStagingSetFlags,
			Choices: map[string]Choice{"allow": choice("workspace", "files", "commands", "none")},
			Guarded: true,
			Scope:   "workflow:activate",
			Refusal: "puts a revision on staging, where it answers anyone who knows the address, with the credentials and data named",
			Run:     runWorkflowStagingSet,
			Human:   printResponse,
		},
		{
			Path:      "workflow staging stop",
			Example:   `kilasflow workflow staging stop "$API_WORKFLOW_ID" --yes`,
			Operation: "unstage-workflow",
			Summary:   "take a workflow off staging; its choices are kept, and production does not change (guarded)",
			Args:      []Arg{arg("workflow id")},
			Guarded:   true,
			Scope:     "workflow:activate",
			Refusal:   "stops the staging address of a workflow",
			Run:       runWorkflowStagingStop,
			Human:     printResponse,
		},
		{
			Path:      "workflow staging promote",
			NotBlank:  []string{"revision"},
			Example:   `kilasflow workflow staging promote "$API_WORKFLOW_ID" --yes`,
			Operation: "promote-workflow-staging",
			Summary:   "publish exactly the revision that is on staging, with production's own credentials and data, activating the workflow if it was not (`--revision`, `--reason`, guarded)",
			Args:      []Arg{arg("workflow id")},
			Flags:     registerMoveFlags("refuse unless this is the revision on staging, as staged.id of `workflow staging get` names it"),
			Guarded:   true,
			Scope:     "workflow:activate",
			Refusal:   "changes the version a public endpoint runs, and switches on a workflow that is off",
			Run:       runWorkflowPromote,
			Human:     humanWorkflowResource,
		},
		{
			Path:      "workflow rollback",
			NotBlank:  []string{"revision"},
			Example:   `kilasflow workflow rollback "$API_WORKFLOW_ID" --reason "wrong totals" --yes`,
			Operation: "rollback-workflow",
			Summary:   "publish the revision production ran before this one; again goes back one further (`--revision`, `--reason`, guarded)",
			Args:      []Arg{arg("workflow id")},
			Flags:     registerMoveFlags("refuse unless this is the revision to go back to, as previous.id of `workflow staging get` names it"),
			Guarded:   true,
			Scope:     "workflow:activate",
			Refusal:   "changes the version a public endpoint runs",
			Run:       runWorkflowRollback,
			Human:     humanWorkflowResource,
		},
	}
}

func runWorkflowStagingGet(ctx *Context, args []string) error {
	return stagingCall(ctx, args, http.MethodGet)
}

func runWorkflowStagingStop(ctx *Context, args []string) error {
	return stagingCall(ctx, args, http.MethodDelete)
}

func stagingCall(ctx *Context, args []string, method string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: method, path: apiPathOf("workflows", id, "staging")}, id)
}

// stagingSetFlags say which revision goes on staging and what it uses there.
type stagingSetFlags struct {
	revision    string
	credentials *pairFlags
	dataTables  *pairFlags
	workflows   *pairFlags
	collections *pairFlags
	allow       stringListFlag
	reason      string
}

func registerStagingSetFlags(fs *flag.FlagSet) any {
	flags := &stagingSetFlags{credentials: newPairFlags(), dataTables: newPairFlags(), workflows: newPairFlags(), collections: newPairFlags()}
	fs.StringVar(&flags.revision, "revision", "", "the revision id to put on staging (the latest one when left out)")
	fs.Var(flags.credentials, "credential", "what staging uses for a credential, as id=test-id; id=id shares production's, and id= takes the choice away. What is not named stays as chosen last (repeatable)")
	fs.Var(flags.dataTables, "data-table", "the same for a data table, by id (repeatable)")
	fs.Var(flags.workflows, "workflow", "the same for a workflow this one calls, by id (repeatable)")
	fs.Var(flags.collections, "collection", "the same for a collection of the built-in vector store, as name=test-name (repeatable)")
	fs.Var(&flags.allow, "allow", "let staging use something there is only one of, shared with production: workspace (the KilasFlow node), files or commands; it replaces the list chosen last, and none clears it (repeatable)")
	fs.StringVar(&flags.reason, "reason", "", "why, recorded in the workflow's publish audit trail")

	return flags
}

func runWorkflowStagingSet(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[stagingSetFlags](ctx)
	if err != nil {
		return err
	}
	for name, pairs := range map[string]*pairFlags{
		"credential": flags.credentials, "data-table": flags.dataTables, "workflow": flags.workflows, "collection": flags.collections,
	} {
		for _, from := range pairs.keys {
			if len(pairs.values[from]) > 1 {
				return usageError("--%s names %s twice: staging uses one thing in its place", name, from)
			}
		}
	}
	var allow *[]string
	if len(flags.allow) > 0 {
		chosen := []string{}
		for _, value := range flags.allow {
			if value != "none" {
				chosen = append(chosen, value)
			}
		}
		if len(chosen) > 0 && len(chosen) < len(flags.allow) {
			return usageError("--allow none clears the list: do not name anything beside it")
		}
		allow = &chosen
	}
	body, err := json.Marshal(struct {
		VersionID   string            `json:"versionId,omitempty"`
		Credentials map[string]string `json:"credentials,omitempty"`
		DataTables  map[string]string `json:"dataTables,omitempty"`
		Workflows   map[string]string `json:"workflows,omitempty"`
		Collections map[string]string `json:"collections,omitempty"`
		Allow       *[]string         `json:"allow,omitempty"`
		Reason      string            `json:"reason,omitempty"`
	}{
		strings.TrimSpace(flags.revision), flags.credentials.first(), flags.dataTables.first(), flags.workflows.first(), flags.collections.first(),
		allow, strings.TrimSpace(flags.reason),
	})
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPut, path: apiPathOf("workflows", id, "staging"), body: body}, id)
}

// moveFlags are what a promote and a rollback take.
type moveFlags struct {
	revision string
	reason   string
}

func registerMoveFlags(revision string) func(*flag.FlagSet) any {
	return func(fs *flag.FlagSet) any {
		flags := &moveFlags{}
		fs.StringVar(&flags.revision, "revision", "", revision)
		fs.StringVar(&flags.reason, "reason", "", "why, recorded in the workflow's publish audit trail")

		return flags
	}
}

func runWorkflowPromote(ctx *Context, args []string) error {
	return moveProduction(ctx, args, "staging", "promote")
}

func runWorkflowRollback(ctx *Context, args []string) error {
	return moveProduction(ctx, args, "rollback")
}

func moveProduction(ctx *Context, args []string, action ...string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[moveFlags](ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		VersionID string `json:"versionId,omitempty"`
		Reason    string `json:"reason,omitempty"`
	}{strings.TrimSpace(flags.revision), strings.TrimSpace(flags.reason)})
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: apiPathOf(append([]string{"workflows", id}, action...)...), body: body}, id)
}

// environmentFlag chooses a side of the workspace's API.
type environmentFlag struct{ environment string }

func (flags *environmentFlag) register(fs *flag.FlagSet, usage string) {
	fs.StringVar(&flags.environment, "environment", "", usage)
}

func (flags *environmentFlag) addTo(query url.Values) {
	setQuery(query, "environment", flags.environment)
}

// environments are the two sides.
var environments = []string{"production", "staging"}
