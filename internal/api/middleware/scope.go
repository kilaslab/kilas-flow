// The authority gate: what a narrowed credential may do, asked of the request
// rather than of the handler.
//
// Two credentials are confined this way and they answer the same questions
// about the same path shapes, so the table below is one table. An embed session
// is confined to a single subject — one workflow, one datastore, or one
// workspace folder, which answers to a table of its own (workspacePermits) —
// and is minted by a host page. A scoped API key (§3 of the agent-surface design) is
// the tenant's own key with a scope list, optionally bound to one workflow. The
// difference between them is where the subject comes from and the handful of
// arms where the answer genuinely differs, each marked with the kind it asks.
//
// Design §3.2 is the contract: the refusals below apply to scoped keys and
// leave a legacy tenant-wide key untouched, because that is what keeps an
// operator's existing automation working. Design §3.3 is why this is a
// middleware arm rather than a check in each handler: the rule is about what
// the request targets, and a route added later is refused by the default arm
// rather than by an author remembering to add a check.
package middleware

import (
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
)

// subjectKind separates the two credentials the table below confines.
type subjectKind int

const (
	kindEmbed subjectKind = iota
	kindKey
)

// subject is what one request is confined to.
type subject interface {
	// Allows reports whether the subject carries a scope, with the embed
	// vocabulary's implication rules.
	Allows(scope embed.Scope) bool
	// Kind names the credential, for the arms where the two differ rather than
	// merely being asked of a different holder.
	Kind() subjectKind
	// BoundWorkflow is the workflow the subject may address, empty when it may
	// address any workflow in its tenant.
	BoundWorkflow() string
	// BoundWorkspace is the folder a workspace session is confined to, and
	// false for every other subject. A workspace session has no bound
	// workflow, so the arms below that read an empty BoundWorkflow as "any
	// workflow in the tenant" must never see one: permits hands it to its own
	// table before they are reached.
	BoundWorkspace() (embed.Workspace, bool)
	// Denial renders a refusal in the subject's own words, so a caller reads
	// which credential refused it.
	Denial(reason string) string
}

// sessionSubject is an embed session as the table sees it.
type sessionSubject struct{ session embed.Session }

func (subject sessionSubject) Allows(scope embed.Scope) bool { return subject.session.Allows(scope) }
func (subject sessionSubject) Kind() subjectKind             { return kindEmbed }
func (subject sessionSubject) BoundWorkflow() string         { return subject.session.WorkflowID }

func (subject sessionSubject) BoundWorkspace() (embed.Workspace, bool) {
	if subject.session.Workspace == nil {
		return embed.Workspace{}, false
	}
	return *subject.session.Workspace, true
}

func (subject sessionSubject) Denial(reason string) string {
	return "This embed session " + reason + "."
}

// keySubject is a scoped API key as the table sees it.
//
// Only a scoped key reaches this type: the tenant-wide key that carries no
// scopes is the legacy credential and is not confined by this arm at all.
type keySubject struct{ principal auth.Principal }

func (subject keySubject) Allows(scope embed.Scope) bool {
	// The same implication rules the embed vocabulary uses: a key that can
	// write must be able to read, or it could save a document it cannot load.
	for _, held := range subject.principal.Scopes {
		if held == scope {
			return true
		}
		if scope == embed.ScopeRead && (held == embed.ScopeWrite || held == embed.ScopeRun || held == embed.ScopeActivate) {
			return true
		}
		if scope == embed.ScopeDatastoreRead && held == embed.ScopeDatastoreWrite {
			return true
		}
	}
	return false
}

func (subject keySubject) Kind() subjectKind     { return kindKey }
func (subject keySubject) BoundWorkflow() string { return subject.principal.WorkflowID }

// BoundWorkspace is always false: a key is never minted for a folder.
func (subject keySubject) BoundWorkspace() (embed.Workspace, bool) { return embed.Workspace{}, false }

func (subject keySubject) Denial(reason string) string {
	return "This agent token " + reason + "."
}

// ScopeAuth confines a scoped API key to its scope list and its binding.
//
// Mounted in the same chain position as EmbedAuth, and inert for every other
// caller: a session, a tenant-wide key and an unauthenticated request all pass
// through untouched, so nothing that worked before scopes existed changes.
func ScopeAuth() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, found := auth.PrincipalFrom(r.Context())
			if !found || principal.Kind != auth.KindAPIKey || !principal.Scoped() {
				next.ServeHTTP(w, r)
				return
			}
			if status, detail := permits(keySubject{principal: principal}, r); status != 0 {
				deny(w, status, detail)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// EmbedPermit is what the authority gate answers an embed session making this
// request: a status of zero when the request is inside the session's authority,
// otherwise the refusal's status and the sentence a host page reads back.
//
// EmbedAuth enforces exactly this answer, and the docs generator
// (scripts/embed-permits) prints it, so the embed-session reference states the
// verdicts of the code that runs rather than a copy of its rules. Only the
// method, the path and the query of the request are read; the token and the
// origin are checked before this and are not part of the table.
func EmbedPermit(session embed.Session, r *http.Request) (int, string) {
	return permits(sessionSubject{session: session}, r)
}

// KeyPermit is the same answer for a scoped API key. The tools an agent is
// offered at /mcp?tools=all are held to it (internal/agentmcp).
func KeyPermit(principal auth.Principal, r *http.Request) (int, string) {
	return permits(keySubject{principal: principal}, r)
}

// permits decides whether one request is inside a subject's authority.
//
// The rule is deliberately about *what the request targets*, not about which
// handler will run, and a refusal carries the status the caller should see: 403
// where the subject is told it may not, 404 where the subject must not learn
// whether the resource exists. A status of zero means the request is inside the
// subject's authority.
func permits(subject subject, r *http.Request) (int, string) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if _, workspace := subject.BoundWorkspace(); workspace {
		return workspacePermits(subject, r, path)
	}
	bound := subject.BoundWorkflow()

	switch {
	case path == "/auth/me" && r.Method == http.MethodGet:
		// A scoped key has to be able to describe itself: `kilasflow auth
		// whoami` is how the CLI learns its own scopes before a guarded verb,
		// and the answer is the caller's own identity rather than tenant data.
		// An embed session has no such need.
		if subject.Kind() != kindKey {
			return http.StatusForbidden, subject.Denial("cannot use this endpoint")
		}
		return 0, ""

	case path == "/node-types" || strings.HasPrefix(path, "/node-types/"):
		// The editor cannot render without the node catalogue, and the
		// catalogue handler narrows itself to the session's tenant, so it
		// carries only what that tenant may see.
		//
		// The load-options endpoint under this prefix does, so it is not
		// covered by that reasoning: it can reach a customer's service, and an
		// internal loader reads this process's own state. The handler bounds it
		// by the session's WorkflowID rather than only its tenant, because
		// nothing here checks a workflow — see LoadOptions.
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/expression-grammar" && r.Method == http.MethodGet && subject.Kind() == kindKey:
		// The functions and operators an expression may use, the same for
		// everybody. An agent that writes expressions reads it beside the
		// node catalogue.
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/credential-types" || strings.HasPrefix(path, "/credential-types/"):
		// A node references a credential by id, so building that reference
		// needs the type catalogue — and the payload validator that goes with
		// it spends a live call against the customer's service, so it is part
		// of credential mutation rather than of reading.
		//
		// The catalogue is schemas, never values, and the embedded editor
		// reads it on every load to render a node's credential field, so an
		// embed session reads it on the same scope as the node catalogue. The
		// validator stays refused to it by kind, as the whole prefix was.
		if r.Method != http.MethodGet {
			if subject.Kind() != kindKey {
				return http.StatusForbidden, subject.Denial("cannot use this endpoint")
			}
			return http.StatusForbidden, subject.Denial("cannot manage credentials")
		}
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/credentials" || strings.HasPrefix(path, "/credentials/"):
		if r.Method != http.MethodGet {
			return http.StatusForbidden, subject.Denial("cannot manage credentials")
		}
		if path == "/credentials" {
			// Credential *names* are needed to render a node's credential
			// picker. Values are never returned by this endpoint.
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}

		// Reading one credential is the other half of the same need, and it
		// returns the public half only. Everything else under this prefix —
		// create, update, delete, and the test that spends a stored secret —
		// is credential mutation and stays with a human (§3.2). Only a scoped
		// key reaches this arm: an embed session is refused the whole prefix by
		// the kind check, the way the default arm refused it before scopes
		// existed.
		if subject.Kind() != kindKey {
			// An embed session was refused this prefix before scopes existed,
			// and keeps the sentence the default arm gave it.
			return http.StatusForbidden, subject.Denial("cannot use this endpoint")
		}
		if strings.HasSuffix(path, "/test") {
			return http.StatusForbidden, subject.Denial("cannot manage credentials")
		}
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/workflows/import", path == "/workflows/import-all":
		// Importing creates a *new* workflow, which is outside any session's
		// single-workflow authority and outside a scoped key's list (§3.2).
		return http.StatusForbidden, subject.Denial("cannot import workflows")

	case path == "/workflows/convert":
		// Translating pasted n8n JSON saves nothing and reads only the
		// catalogue, like validate below; what the paste becomes is saved, if
		// at all, through the draft write the subject's scopes already govern.
		// Matched before the prefix arm, which would read "convert" as a
		// workflow id and refuse a bound key for naming another workflow.
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/workflows/validate":
		// A dry run: it compiles a document the caller supplies and saves
		// nothing, so it is a read of the catalogue rather than a write of a
		// workflow. It is matched before the prefix arm below, where "validate"
		// would otherwise be read as a workflow id and the request refused as a
		// write — which is how a scoped key that may read the catalogue would
		// lose the one verb that answers "would this run".
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/workflows":
		// Listing the tenant's workflows is only meaningful for a credential
		// that is not confined to one. An embed session always is, and so is a
		// workflow-bound key: its subject is one workflow, and the listing
		// would show it every sibling name.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot list workflows")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")

	case strings.HasPrefix(path, "/workflows/"):
		rest := strings.TrimPrefix(path, "/workflows/")
		workflowID, action, _ := strings.Cut(rest, "/")
		if bound != "" && workflowID != bound {
			if subject.Kind() == kindKey {
				// A bound token is told the workflow does not exist rather
				// than that it may not read it: a 403 would confirm the id is
				// real, which is exactly what a token confined to one workflow
				// must not be able to ask (§3.2, criterion 4).
				return http.StatusNotFound, "Workflow not found."
			}
			return http.StatusForbidden, subject.Denial("is scoped to a different workflow")
		}
		switch {
		case action == "run":
			return refused(subject, subject.Allows(embed.ScopeRun), "cannot run workflows")
		case action == "run-draft":
			// A run of a document the caller sends rather than of a saved
			// revision. It does what a save followed by a run does, without
			// leaving a revision, so it needs what both need: the run scope
			// to execute anything, and the write scope to decide what the
			// graph is. With the run scope alone a credential that may only
			// run what its owner saved could run a graph of its own.
			if !subject.Allows(embed.ScopeRun) {
				return http.StatusForbidden, subject.Denial("cannot run workflows")
			}
			return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")
		case action == "duplicate":
			// A copy is a *new* workflow, which is outside any session's
			// single-workflow authority and outside a bound key's: neither may
			// bring a workflow into existence, exactly as neither may import
			// one. A key that is not bound may, with the write scope every
			// other create needs.
			if subject.Kind() != kindKey || bound != "" {
				return http.StatusForbidden, subject.Denial("cannot duplicate workflows")
			}
			return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")
		case action == "activate" || action == "deactivate":
			// Activation registers the workflow's triggers — a webhook endpoint
			// for the whole deployment among them — and is an owner action by
			// default. A host may hand it to its own customers by minting
			// workflow:activate; the request then reaches the same Activate
			// handler the dashboard does, compiler and catalogue checks
			// included, so this arm only decides who may ask. A scoped key
			// minted with it is held to the workflows it made; the handler
			// asks that, because it takes the workflow's history to know.
			return refused(subject, subject.Allows(embed.ScopeActivate), "cannot change activation")
		case strings.HasPrefix(action, "webhooks/") && r.Method != http.MethodGet:
			// Waiting for one test request at a trigger's address. It changes
			// nothing in the workflow and starts nothing, and it is part of
			// trying a workflow out, so it needs what a test run needs.
			return refused(subject, subject.Allows(embed.ScopeRun), "cannot run workflows")
		case action == "metadata":
			// Host metadata is the host's own labelling of its workflows, and
			// a host may route its traffic by it ("this workflow takes over
			// the reply"). It is set with the tenant-wide key, like
			// activation, so no confined credential may write it whatever it
			// holds: not an embed session, whose holder is the host's
			// customer, and not a scoped key, which acts for the tenant in
			// what it builds but not in how the host files it. The handler
			// refuses the same write in depth, and also refuses metadata in a
			// create body, which this gate cannot read.
			return http.StatusForbidden, subject.Denial("cannot set host metadata")
		case action == "staging" || action == "staging/promote" || action == "rollback":
			// Staging is what publishing is, at an address of its own, and what
			// it may reach is chosen from every credential and data table of
			// the workspace. Promoting and going back change what production
			// runs. An embed session, whose holder is the host's customer, has
			// none of it, and neither has a key bound to one workflow, which
			// is not shown the workspace's credentials. Another key reads it
			// with what reads a workflow, and changes it with what switches one
			// on; the handler holds it to the workflows it made, and keeps
			// production's own credentials and data from it.
			if subject.Kind() != kindKey {
				return http.StatusForbidden, subject.Denial("cannot use staging")
			}
			if bound != "" {
				return http.StatusForbidden, subject.Denial("cannot use staging: a person does it in the editor, or a key for the whole workspace")
			}
			if r.Method == http.MethodGet {
				return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
			}
			return refused(subject, subject.Allows(embed.ScopeActivate), "cannot use staging: a person does it in the editor, a key for the whole workspace, "+
				"or a key with workflow:activate for the workflows it made itself")
		case strings.HasSuffix(action, "publish"):
			// Publishing a revision is activation by another name: it pins the
			// revision production traffic runs. A scoped key is refused it the
			// way it is refused activation. An embed session needs
			// workflow:publish — a scope of its own, so the write scope every
			// editor carries does not also put a draft in front of production
			// traffic — and the refusal names it, so a host reads what it
			// would have to grant.
			if subject.Kind() == kindKey {
				return http.StatusForbidden, subject.Denial("cannot change activation")
			}
			return refused(subject, subject.Allows(embed.ScopePublish), "cannot publish a revision without the workflow:publish scope")
		case r.Method == http.MethodDelete:
			return http.StatusForbidden, subject.Denial("cannot delete a workflow")
		case r.Method == http.MethodGet:
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		default:
			return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")
		}

	case path == "/executions":
		// A listing must be narrowed to the subject's own workflow. Without
		// this, an embedded editor could page through every execution in the
		// tenant, including workflows it was never granted.
		if !subject.Allows(embed.ScopeRead) {
			return http.StatusForbidden, subject.Denial("cannot read executions")
		}
		if bound != "" && r.URL.Query().Get("workflowId") != bound {
			return http.StatusForbidden, subject.Denial("must list executions of its own workflow")
		}
		return 0, ""

	case strings.HasPrefix(path, "/executions/"):
		// Which workflow a single execution belongs to is only knowable by
		// loading it, so the ownership check lives in the handler. This gate
		// covers the scope; ownsExecution covers the identity.
		//
		// One action is not a read: a retry queues a run of the execution's own
		// revision, which is work, and it is held to the scope that work needs
		// rather than to the read the rest of this prefix takes. Evaluating an
		// expression stays a read — it is the same data `GET
		// /executions/{id}` returns, re-read.
		//
		// Cancelling is not a read either: it stops work, and whoever may not
		// start a run may not stop one. It is held to the run scope too.
		switch _, action, _ := strings.Cut(strings.TrimPrefix(path, "/executions/"), "/"); action {
		case "retry":
			return refused(subject, subject.Allows(embed.ScopeRun), "cannot run workflows")
		case "cancel":
			return refused(subject, subject.Allows(embed.ScopeRun), "cannot cancel executions")
		case "chat-reply":
			// The next message of a chat the session itself began, so it needs
			// the scope that began it. Whose run it is, and that it waits on
			// the chat and not on an approval, only the record says: the
			// handler checks both. A key has no chat to answer from, and a run
			// it queued never waits on one.
			if subject.Kind() != kindEmbed {
				return http.StatusForbidden, subject.Denial("cannot answer the editor's chat")
			}
			return refused(subject, subject.Allows(embed.ScopeRun), "cannot answer the editor's chat")
		}
		// Deleting an execution destroys the record of what a run did, and
		// no scope grants that: it is refused the way deleting a workflow is,
		// whatever the subject holds. Run history is the tenant's evidence of
		// what a session or an agent token did with its authority, so the one
		// caller that must not be able to erase it is that session or token.
		// The tenant's own key and the signed-in dashboard never reach this
		// gate and delete as the tenant.
		if r.Method == http.MethodDelete {
			return http.StatusForbidden, subject.Denial("cannot delete an execution")
		}
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read executions")

	case path == "/datastores":
		// Listing every table in the tenant leaks sibling names, and creating
		// one is schema work — the datastore equivalent of the workflow import
		// refused above. A key that is not bound to a workflow may read the
		// list; nothing may create one here.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot manage datastores")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeDatastoreRead), "cannot read")
		}
		return http.StatusForbidden, subject.Denial("cannot manage datastores")

	case strings.HasPrefix(path, "/datastores/"):
		rest := strings.TrimPrefix(path, "/datastores/")
		if rest == "" {
			return http.StatusForbidden, subject.Denial("cannot use this endpoint")
		}
		// The session's datastore identity is checked in the handler, not
		// here: a request naming another datastore must read as unknown
		// (404) rather than as forbidden (403), so this gate covers only
		// the scope and ownsDatastore covers the identity.
		datastoreID, remainder, _ := strings.Cut(rest, "/")
		if datastoreID == "" {
			return http.StatusForbidden, subject.Denial("cannot use this endpoint")
		}
		action, _, _ := strings.Cut(remainder, "/")
		switch {
		case action == "":
			// Reading one table's definition is data-plane; renaming or
			// dropping it is schema work, refused like import and
			// activation above.
			if r.Method == http.MethodGet {
				return refused(subject, subject.Allows(embed.ScopeDatastoreRead), "cannot read")
			}
			return http.StatusForbidden, subject.Denial("cannot manage datastores")
		case action == "endpoint-workflow":
			// The REST API draft is written from the table's definition and
			// saves nothing, so it reads like the definition itself. Creating
			// the workflow it describes is a workflow write, gated there.
			if r.Method == http.MethodGet {
				return refused(subject, subject.Allows(embed.ScopeDatastoreRead), "cannot read")
			}
			return http.StatusForbidden, subject.Denial("cannot use this endpoint")
		case action == "clear" || action == "columns":
			// Clearing every row and editing columns reshape the table
			// itself, not its contents.
			return http.StatusForbidden, subject.Denial("cannot manage datastores")
		case action == "rows":
			// Row reads, the single-row read, the CSV export, the filtered
			// update and delete, the upsert, and the CSV import all address
			// contents under one datastore id, so the method alone decides
			// the family: GET reads, the mutating verbs write.
			//
			// The one GET that is not a read is an import job's status: it
			// reports what an import wrote and why rows were refused, values
			// quoted, so it carries the import's own confinement. A
			// credential that could not have started the import cannot
			// watch one.
			if r.Method == http.MethodGet && strings.HasPrefix(remainder, "rows/import/") {
				return refused(subject, subject.Allows(embed.ScopeDatastoreWrite), "cannot read import jobs")
			}
			if r.Method == http.MethodGet {
				return refused(subject, subject.Allows(embed.ScopeDatastoreRead), "cannot read")
			}
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodDelete:
				return refused(subject, subject.Allows(embed.ScopeDatastoreWrite), "is read-only")
			default:
				return http.StatusForbidden, subject.Denial("cannot use this endpoint")
			}
		default:
			return http.StatusForbidden, subject.Denial("cannot use this endpoint")
		}

	case path == "/schedules" || strings.HasPrefix(path, "/schedules/"):
		// A schedule names the workflow it starts in its body, which a path
		// gate cannot read, so a confined credential is refused the whole
		// surface: an embed session because scheduling is backend work, and a
		// workflow-bound key because it could name a sibling workflow.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot manage schedules")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")

	case path == "/variables" || strings.HasPrefix(path, "/variables/"):
		// Variables are tenant-wide: every workflow of the tenant reads them.
		// An embed session is confined to one workflow and a workflow-bound
		// key to its one subject, so neither may read the tenant's set or
		// change what its siblings read; an unbound scoped key reads with
		// workflow:read and writes with workflow:write, like schedules.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot manage variables")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")

	case path == "/overview":
		// The overview counts every workflow, schedule, credential and
		// execution of the tenant: a tenant-level read, refused to an embed
		// session and a workflow-bound key exactly like the schedules above.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot read the workspace overview")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return http.StatusForbidden, subject.Denial("cannot use this endpoint")

	case path == "/usage":
		// Usage is metered for the whole tenant, so it is a tenant-level read
		// like the overview: refused to an embed session and a workflow-bound
		// key, allowed to an unbound key that may read.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot read usage")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return http.StatusForbidden, subject.Denial("cannot use this endpoint")

	case path == "/endpoint-keys" || strings.HasPrefix(path, "/endpoint-keys/"):
		// Endpoint keys open every endpoint of the tenant that takes one: a
		// tenant-level credential that outlives whoever minted it. Minting
		// and revoking are credential mutation and stay with a human or the
		// tenant-wide key (§3.2), as management keys do: a write-scoped agent
		// key with an expiry must not leave behind a key without one. An
		// unbound scoped key may list them with read; an embed session and a
		// workflow-bound key may not even do that.
		if subject.Kind() != kindKey || bound != "" || r.Method != http.MethodGet {
			return http.StatusForbidden, subject.Denial("cannot manage endpoint keys")
		}
		return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")

	case path == "/endpoints" || path == "/endpoints/openapi.json" || path == "/endpoints/docs" ||
		path == "/endpoints/stats" || path == "/endpoints/requests":
		// The endpoint list, the OpenAPI document built from it and its
		// reference page, and the
		// request log's stats and listing name every workflow of the tenant
		// that serves an API endpoint: a tenant-level read like the overview. An embedded
		// editor learns its own workflow's address from that workflow's
		// webhooks listing, which its session already reaches.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot list the workspace's endpoints")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return http.StatusForbidden, subject.Denial("cannot use this endpoint")

	case path == "/endpoints/host":
		// The workspace's own host is where every caller of its API is sent:
		// a tenant-level setting that outlives whoever set it, like an
		// endpoint key. Setting and clearing it stay with a human or the
		// tenant-wide key; a scoped key reads it, and the DNS record it needs,
		// so an agent can tell its user what to do.
		if r.Method == http.MethodGet && subject.Kind() == kindKey && bound == "" {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return http.StatusForbidden, subject.Denial("cannot change the workspace's host")

	case path == "/tools" || strings.HasPrefix(path, "/tools/"):
		// The list names every workflow of the tenant that publishes a tool,
		// and a call runs one of them on the host's word about who it is for:
		// both belong to the host's own backend. An embed session's holder is
		// the host's customer, and a workflow-bound key is confined to one
		// workflow a tool's name does not reveal, so neither is served.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot use the workspace's tools")
		}
		if path == "/tools" && r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		if r.Method == http.MethodPost {
			return refused(subject, subject.Allows(embed.ScopeRun), "cannot run workflows")
		}
		return http.StatusForbidden, subject.Denial("cannot use this endpoint")

	case path == "/notifications" || strings.HasPrefix(path, "/notifications/"):
		// The delivery log covers every workflow of the tenant, and its
		// payloads name executions and workflows a confined credential was
		// never given: a tenant-level surface, refused to an embed session and
		// a workflow-bound key exactly like the schedules above.
		if subject.Kind() != kindKey || bound != "" {
			return http.StatusForbidden, subject.Denial("cannot read notification deliveries")
		}
		if r.Method == http.MethodGet {
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		}
		return http.StatusForbidden, subject.Denial("cannot use this endpoint")

	case path == "/resume" || strings.HasPrefix(path, "/resume/"):
		// Approval resume is never available to a confined credential:
		// resuming someone else's approval is the confused-deputy shape the
		// restriction exists to stop. The resume handler and the service
		// repeat this denial in depth, so a denied call never consumes its
		// token either way.
		return http.StatusForbidden, subject.Denial("cannot answer an approval")

	default:
		// Listing every workflow, minting another session or another key,
		// managing tenants, streaming an execution's events, installing a
		// pack: none of that belongs to a confined credential, and a route
		// added later lands here rather than in an allow list somebody has to
		// remember to update.
		return http.StatusForbidden, subject.Denial("cannot use this endpoint")
	}
}

// workspacePermits is the whole authority of a workspace session
// (FEAT-7t0xks): list the folder's workflows, read one, create one in the
// folder, and duplicate one of them into it. Nothing else.
//
// It is a table of its own, and an allow list rather than the refusals above,
// because a workspace session is the one embed subject with workflow scopes
// and no bound workflow. The shared table reads an empty bound workflow as a
// credential confined to nothing narrower than its tenant — an unbound key —
// and would hand this session every workflow's save, run and execution list.
// A route added later therefore lands in the refusal at the bottom here, not
// in an arm written for keys.
//
// Which workflows are in the folder is only knowable by loading them, so this
// gate covers the scope and the kind, and the handlers cover membership: the
// list forces the folder's filter, a read or a duplicate of a workflow outside
// the folder answers 404 rather than 403 so the session cannot probe ids, and
// a create is labelled with the folder server-side.
//
// Editing, running, publishing and activating a folder workflow stay with a
// workflow session the host mints for that one workflow. A workspace session
// that could also save would carry a whole folder's write authority in one
// browser token, and the confinement each save is checked against is minted
// per workflow, from that workflow's own revision.
func workspacePermits(subject subject, r *http.Request, path string) (int, string) {
	const outside = "is a workspace session: it may list, read, create and duplicate the workflows in its folder, and nothing else"
	switch {
	case path == "/workflows":
		switch r.Method {
		case http.MethodGet:
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		case http.MethodPost:
			return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")
		}
		return http.StatusForbidden, subject.Denial(outside)

	case path == "/workflows/import", path == "/workflows/import-all":
		// A paste of another product's JSON carries its own credentials and
		// sub-workflow references, which nothing at mint checked; a create
		// carries a document held to the session's confinement instead.
		return http.StatusForbidden, subject.Denial("cannot import workflows")

	case strings.HasPrefix(path, "/workflows/"):
		workflowID, action, _ := strings.Cut(strings.TrimPrefix(path, "/workflows/"), "/")
		switch {
		case workflowID == "":
			return http.StatusForbidden, subject.Denial(outside)
		case action == "" && r.Method == http.MethodGet:
			return refused(subject, subject.Allows(embed.ScopeRead), "cannot read")
		case action == "duplicate" && r.Method == http.MethodPost:
			return refused(subject, subject.Allows(embed.ScopeWrite), "is read-only")
		case action == "metadata":
			// The folder is the host's metadata; a session that could
			// rewrite it could move a workflow out of its folder or into
			// another customer's.
			return http.StatusForbidden, subject.Denial("cannot set host metadata")
		}
		return http.StatusForbidden, subject.Denial(outside)
	}
	return http.StatusForbidden, subject.Denial(outside)
}

// refused turns a scope answer into a refusal, so an allowed arm reads as one
// line rather than a status and an empty detail.
func refused(subject subject, allowed bool, reason string) (int, string) {
	if allowed {
		return 0, ""
	}
	return http.StatusForbidden, subject.Denial(reason)
}
