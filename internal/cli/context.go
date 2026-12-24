package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/skills"
)

// contextBulletinLimit caps each listing the briefing carries. An agent's first
// turn wants to know what exists, not to download a tenant's whole catalogue;
// every listing says whether it was cut short and the verbs that page exist.
const contextBulletinLimit = 20

// contextVerbs is the verb an agent runs first.
//
// It is local: it reads seven operations rather than driving one, so it names no
// operation id — the same rule the other local verbs follow — and meta.operation
// falls back to the verb path "context".
func contextVerbs() []Verb {
	return []Verb{
		{
			Path:    "context",
			Example: `kilasflow context`,
			Summary: "read-only briefing for a first turn: server, identity, workflows, datastores, credentials, node types, skills",
			Run:     runContext,
			Human:   humanContext,
		},
	}
}

// contextPayload is the briefing.
//
// The shape is deliberately flat and always carries every section: a section
// that failed says so under its own `error` rather than disappearing, because
// an agent that cannot tell "there are no workflows" from "listing workflows
// was refused" will plan the wrong next step.
type contextPayload struct {
	CLI        contextCLI      `json:"cli"`
	Server     contextServer   `json:"server"`
	Identity   contextIdentity `json:"identity"`
	Workflows  contextListing  `json:"workflows"`
	Datastores contextListing  `json:"datastores"`
	// Credentials lists names and types only; no listing carries a secret.
	Credentials contextListing `json:"credentials"`
	NodeTypes   contextCount   `json:"nodeTypes"`
	Skills      contextSkills  `json:"skills"`
}

// contextCLI is what the binary itself is.
type contextCLI struct {
	Version string `json:"version"`
}

// contextServer is the instance the CLI reached.
type contextServer struct {
	URL    string `json:"url"`
	Ready  bool   `json:"ready"`
	Health any    `json:"health"`
	// AuthEnabled lifts the health answer's flag to the top of the section:
	// an instance with authentication off accepts every call without a key,
	// which changes what an agent should expect from every other section.
	// Nil when the health answer did not say.
	AuthEnabled *bool `json:"authEnabled"`
}

// contextListing is one capped, paged listing.
type contextListing struct {
	// Count is how many items this section lists, not how many exist: the API
	// has no total, so a listing that was cut short says so twice over.
	Count     int              `json:"count"`
	Items     []map[string]any `json:"items"`
	Truncated bool             `json:"truncated"`
	// Approximate says Count is a lower bound: the server had more than the
	// page this section read. False means Count is the total.
	Approximate bool          `json:"approximate"`
	Error       *contextError `json:"error,omitempty"`
}

// contextSkills is whether the skills bundle this binary ships is installed
// where a harness reads it, and whether an installed copy has drifted.
type contextSkills struct {
	// BundleVersion is the version of the bundle inside this binary.
	BundleVersion int `json:"bundleVersion"`
	// Installed is whether any harness directory holds the bundle.
	Installed bool `json:"installed"`
	// Drift is whether any installed copy differs from this binary's bundle.
	Drift bool `json:"drift"`
	// Installations is every harness directory that holds the bundle.
	Installations []contextSkillsInstallation `json:"installations"`
	Error         *contextError               `json:"error,omitempty"`
}

// contextSkillsInstallation is one installed copy of the bundle.
type contextSkillsInstallation struct {
	Target string `json:"target"`
	Scope  string `json:"scope"`
	Path   string `json:"path"`
	// OK is `skills check`'s verdict for this copy.
	OK bool `json:"ok"`
	// Differences is how many files differ; `skills check` names each.
	Differences int `json:"differences"`
}

// contextCount is a listing only the size of which matters.
type contextCount struct {
	Count int           `json:"count"`
	Error *contextError `json:"error,omitempty"`
}

// contextError is one section's failure.
type contextError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// contextIdentity is the caller's identity, projected onto the fields an agent
// can act on. The credential itself has no field here and never will, and a
// failure to read it is recorded under `error` the way every other section's is.
type contextIdentity struct {
	TenantID string `json:"tenantId,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Label    string `json:"label,omitempty"`
	KeyID    string `json:"keyId,omitempty"`
	UserID   string `json:"userId,omitempty"`
	// AuthDisabled is set when the instance runs with authentication off:
	// there is no caller to describe, and no login would produce one.
	AuthDisabled bool `json:"authDisabled,omitempty"`
	// Scopes are the caller's permissions when it is a scoped key; empty
	// means a tenant-wide key or a signed-in user, which hold every scope.
	Scopes []string `json:"scopes,omitempty"`
	// WorkflowID is set when the key is bound to one workflow.
	WorkflowID string        `json:"workflowId,omitempty"`
	Error      *contextError `json:"error,omitempty"`
}

// runContext composes the briefing from seven read operations and a look at the
// directories a harness reads skills from.
//
// Readiness is the one section that fails the verb: every other answer is about
// a server that is serving, and reporting a briefing full of section errors for
// an instance that cannot serve would only hide the reason. The rest fail
// independently.
func runContext(ctx *Context, _ []string) error {
	if err := requireServerURL(ctx); err != nil {
		return err
	}

	payload := contextPayload{CLI: contextCLI{Version: ctx.Env.Version}}
	payload.Server.URL = ctx.Client.BaseURL

	if _, err := ctx.get(apiPath("/ready")); err != nil {
		return err
	}
	payload.Server.Ready = true
	payload.Server.Health = ctx.sectionJSON("/health")
	if raw, ok := payload.Server.Health.(json.RawMessage); ok {
		var health struct {
			AuthEnabled *bool `json:"authEnabled"`
		}
		if json.Unmarshal(raw, &health) == nil {
			payload.Server.AuthEnabled = health.AuthEnabled
		}
	}

	identity, err := ctx.get(apiPath("/auth/me"))
	// An auth-disabled instance genuinely has no identity, so a refused or
	// unreadable principal is a section failure and not a failure of the
	// briefing.
	switch {
	case err != nil && payload.Server.AuthEnabled != nil && !*payload.Server.AuthEnabled:
		// The refusal is what an instance with authentication off answers to
		// everyone. Reporting it as an error reads as "sign in", which nothing
		// can do here, so the section says what is true instead.
		payload.Identity = contextIdentity{AuthDisabled: true}
	case err != nil:
		payload.Identity = contextIdentity{Error: sectionError(err)}
	default:
		principal, err := projectIdentity(identity)
		if err != nil {
			payload.Identity = contextIdentity{Error: sectionError(err)}
		} else {
			payload.Identity = principal
		}
	}

	payload.Workflows = ctx.listSection("/workflows", func(body []byte) ([]map[string]any, error) {
		var items []map[string]any
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("workflow list is not an array: %w", err)
		}

		return project(items, "id", "name", "active"), nil
	})

	payload.Datastores = ctx.listSection("/datastores", func(body []byte) ([]map[string]any, error) {
		var page struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("datastore page is not an object: %w", err)
		}

		return project(page.Items, "id", "name"), nil
	})

	payload.Credentials = ctx.listSection("/credentials", func(body []byte) ([]map[string]any, error) {
		var items []map[string]any
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("credential list is not an array: %w", err)
		}

		return project(items, "id", "name", "type"), nil
	})

	payload.Skills = installedSkills(ctx)

	nodeTypes, err := ctx.get(apiPath("/node-types"))
	if err != nil {
		payload.NodeTypes = contextCount{Error: sectionError(err)}
	} else {
		var definitions []json.RawMessage
		if err := json.Unmarshal(nodeTypes, &definitions); err != nil {
			payload.NodeTypes = contextCount{Error: sectionError(fmt.Errorf("node catalogue is not a list: %w", err))}
		} else {
			payload.NodeTypes = contextCount{Count: len(definitions)}
		}
	}

	ctx.Data = payload

	return nil
}

// get performs one read of the briefing.
func (ctx *Context) get(path string) ([]byte, error) {
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, path, nil, nil, nil)
	if err != nil {
		return nil, err
	}

	return resp.Body, nil
}

// sectionJSON reads one section that is its own payload, falling back to a
// recorded section error rather than failing the briefing.
func (ctx *Context) sectionJSON(path string) any {
	body, err := ctx.get(apiPath(path))
	if err != nil {
		return sectionError(err)
	}

	return jsonOrText(body)
}

// listSection reads one capped listing and records its page size and whether
// the server had more to give.
//
// A payload the collector cannot read is a section failure rather than an empty
// list: "nothing exists" and "this answer made no sense" are different facts,
// and only one of them means the agent should stop looking.
func (ctx *Context) listSection(path string, collect func([]byte) ([]map[string]any, error)) contextListing {
	query := url.Values{"limit": {strconv.Itoa(contextBulletinLimit)}}

	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(path), query, nil, nil)
	if err != nil {
		return contextListing{Items: []map[string]any{}, Error: sectionError(err)}
	}

	items, err := collect(resp.Body)
	if err != nil {
		return contextListing{Items: []map[string]any{}, Error: sectionError(err)}
	}
	if items == nil {
		items = []map[string]any{}
	}

	// The cursor is what the server sends to say "there is another page";
	// counting the page instead would call a full final page truncated.
	more := resp.Header.Get("X-Next-Cursor") != ""

	return contextListing{Count: len(items), Items: items, Truncated: more, Approximate: more}
}

// installedSkills looks in every directory a harness reads skills from, under
// the checkout and under the home directory, and reports each that holds this
// bundle with `skills check`'s verdict for it.
//
// `skills check` answers for one destination the caller names; a first-turn
// briefing has none to name, so it looks in all of them. A directory that does
// not exist, or that holds only other tools' skills, is not an installation:
// reporting it as drift would tell an agent to repair something nobody
// installed.
func installedSkills(ctx *Context) contextSkills {
	section := contextSkills{BundleVersion: skills.SkillsVersion, Installations: []contextSkillsInstallation{}}

	for _, scope := range []string{skillsScopeProject, skillsScopeUser} {
		for _, target := range []string{skillsTargetClaude, skillsTargetAgents, skillsOldCodexTarget} {
			destination, err := resolveSkillsDestination(ctx, target, scope)
			if err != nil {
				// No HOME means no user scope to look in, which is a place
				// without an installation rather than a failure.
				continue
			}

			report, err := inspectSkills(ctx.Env.localFS(), destination)
			if err != nil {
				section.Error = sectionError(err)

				return section
			}
			if !holdsBundle(report) {
				continue
			}

			section.Installed = true
			section.Drift = section.Drift || !report.OK
			section.Installations = append(section.Installations, contextSkillsInstallation{
				Target: destination.Target, Scope: destination.Scope, Path: destination.Dir,
				OK: report.OK, Differences: len(report.Drift),
			})
		}
	}

	return section
}

// holdsBundle reports whether a checked directory holds any of the bundle: it
// does unless the directory is absent, or every one of the bundle's files is
// missing from it and nothing of KilasFlow's is there instead.
func holdsBundle(report skillsCheck) bool {
	if report.Files == 0 {
		return false
	}
	if len(report.Drift) != report.Files {
		return true
	}
	for _, drift := range report.Drift {
		if drift.Kind != "missing" {
			return true
		}
	}

	return false
}

// projectIdentity keeps the fields an agent can act on out of the principal
// resource. A principal the response does not carry is an error rather than an
// empty identity, so "nobody is signed in" cannot be read as a caller with no
// tenant.
func projectIdentity(principal []byte) (contextIdentity, error) {
	var resource struct {
		TenantID   string   `json:"tenantId"`
		Kind       string   `json:"kind"`
		Label      string   `json:"label"`
		KeyID      string   `json:"keyId"`
		UserID     string   `json:"userId"`
		Scopes     []string `json:"scopes"`
		WorkflowID string   `json:"workflowId"`
	}
	if err := json.Unmarshal(principal, &resource); err != nil {
		return contextIdentity{}, fmt.Errorf("principal is not an object: %w", err)
	}

	return contextIdentity{
		TenantID:   resource.TenantID,
		Kind:       resource.Kind,
		Label:      resource.Label,
		KeyID:      resource.KeyID,
		UserID:     resource.UserID,
		Scopes:     resource.Scopes,
		WorkflowID: resource.WorkflowID,
	}, nil
}

// project narrows each item to the named fields, so a briefing does not grow
// every time the API's resource grows a field.
func project(items []map[string]any, fields ...string) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		narrowed := make(map[string]any, len(fields))
		for _, field := range fields {
			if value, present := item[field]; present {
				narrowed[field] = value
			}
		}
		out = append(out, narrowed)
	}

	return out
}

// sectionError turns a section's failure into the value the section carries.
func sectionError(err error) *contextError {
	failure := asExitError(err)

	return &contextError{Code: failure.ErrCode, Message: failure.Message}
}

// humanContext prints the briefing as headings and lines.
func humanContext(w io.Writer, data any) {
	payload, ok := data.(contextPayload)
	if !ok {
		printJSONValue(w, data)

		return
	}

	pairs := [][2]string{
		{"cli", payload.CLI.Version},
		{"server", payload.Server.URL},
		{"ready", strconv.FormatBool(payload.Server.Ready)},
	}
	if payload.Server.AuthEnabled != nil {
		pairs = append(pairs, [2]string{"auth", map[bool]string{true: "on", false: "off"}[*payload.Server.AuthEnabled]})
	}

	switch {
	case payload.Identity.AuthDisabled:
		pairs = append(pairs, [2]string{"identity", "none: authentication is off, so every call is served without a key"})
	case payload.Identity.Error != nil:
		pairs = append(pairs, [2]string{"identity", payload.Identity.Error.Code + ": " + payload.Identity.Error.Message})
	default:
		pairs = append(pairs,
			[2]string{"identity", payload.Identity.Kind + " " + payload.Identity.Label},
			[2]string{"tenant", payload.Identity.TenantID},
		)
		if len(payload.Identity.Scopes) > 0 {
			pairs = append(pairs, [2]string{"scopes", strings.Join(payload.Identity.Scopes, ", ")})
		}
		if payload.Identity.WorkflowID != "" {
			pairs = append(pairs, [2]string{"bound to", payload.Identity.WorkflowID})
		}
	}

	pairs = append(pairs,
		[2]string{"workflows", listingSummary(payload.Workflows, "workflow list")},
		[2]string{"datastores", listingSummary(payload.Datastores, "datastore list")},
		[2]string{"credentials", listingSummary(payload.Credentials, "credential list")},
		[2]string{"nodeTypes", countSummary(payload.NodeTypes.Count, payload.NodeTypes.Error)},
		[2]string{"skills", skillsSummary(payload.Skills)},
	)
	printKV(w, pairs)

	printListing(w, "workflows", payload.Workflows, "id", "name", "active")
	printListing(w, "datastores", payload.Datastores, "id", "name")
	printListing(w, "credentials", payload.Credentials, "id", "name", "type")
}

// printListing prints one listing's items under its name, so the briefing
// names what exists rather than only counting it.
func printListing(w io.Writer, title string, listing contextListing, fields ...string) {
	if len(listing.Items) == 0 {
		return
	}

	rows := make([][]string, 0, len(listing.Items))
	for _, item := range listing.Items {
		row := make([]string, 0, len(fields))
		for _, field := range fields {
			row = append(row, cellText(item[field]))
		}
		rows = append(rows, row)
	}

	fmt.Fprintf(w, "\n%s\n", title)
	printTable(w, fields, rows)
}

// skillsSummary renders the skills section for a terminal.
func skillsSummary(section contextSkills) string {
	bundle := bundleStamp(section.BundleVersion)
	switch {
	case section.Error != nil:
		return section.Error.Code + ": " + section.Error.Message
	case !section.Installed:
		return bundle + " not installed; install it with `kilasflow skills install`"
	}

	places := make([]string, 0, len(section.Installations))
	for _, installation := range section.Installations {
		place := installation.Path
		if !installation.OK {
			place += " (" + strconv.Itoa(installation.Differences) + " differences)"
		}
		places = append(places, place)
	}
	summary := bundle + " installed at " + strings.Join(places, ", ")
	if section.Drift {
		summary += "; an installed copy differs from this binary's, see `kilasflow skills check`"
	}

	return summary
}

// listingSummary renders one listing for a terminal: the total when the
// section holds it, and otherwise a lower bound with the verb that pages on.
func listingSummary(listing contextListing, pager string) string {
	if listing.Error != nil {
		return listing.Error.Code + ": " + listing.Error.Message
	}
	if listing.Approximate {
		return "at least " + strconv.Itoa(listing.Count) + "; the first " + strconv.Itoa(listing.Count) +
			" are below, `kilasflow " + pager + "` pages through the rest"
	}

	return strconv.Itoa(listing.Count)
}

// countSummary renders a count-only section for a terminal.
func countSummary(count int, failure *contextError) string {
	if failure != nil {
		return failure.Code + ": " + failure.Message
	}

	return strconv.Itoa(count)
}
