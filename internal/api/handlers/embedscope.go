package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// This file is where a confined caller's document confinement is derived and
// enforced. Two callers are confined: an embed session, and a scoped API key
// (an agent token), which the routing middleware narrows by the same table.
//
// The routing middleware already confines a session to one workflow, one
// datastore, or one row set. That is a bound on *what it may call*, and it is
// not enough: a session holding workflow:write may save any graph into its own
// workflow, and the graph then acts with the tenant's authority. A Data table
// node can name a sibling table, list or drop every table in the tenant, and a
// node's credential reference can attach a secret the workflow never used — all
// through an endpoint the session is legitimately allowed to call.
//
// So the document itself is checked, at every point where a confined caller can
// give one to the server or make one live: a create, a save, a publish, an
// activation, a restore, a run and a retry. The check is the same one in every
// place.
//
// What it asks differs by caller, and deliberately:
//
//   - An embed session is held to the confinement minted into its token from
//     the revision the workflow's owner published — never against the document
//     being checked, which cannot be its own authority — and to the credential
//     rule below.
//   - A scoped key is held to the credential rule alone. It has no minted
//     confinement: it is the tenant's own automation, narrowed in which
//     endpoints it may call, and choosing which of the tenant's credentials a
//     workflow uses is inside that authority (§3 of the agent-surface design).
//     What is not inside it is reading a secret, which no endpoint of the
//     tenant's own does either.
//   - Both are held to the KilasFlow node's rule (nodes.ConfinedWorkspaceIssues).
//     A run carries no caller, so the node would otherwise act with the
//     tenant's whole authority for a caller with less: an embed session and
//     a key bound to one workflow may not place the node at all, and a
//     tenant-wide scoped key may place it only to read.
//   - Both are refused a document with a Coding Agent node
//     (nodes.CodingAgentIssues) or an Execute Command node
//     (nodes.ExecuteCommandIssues): each starts a program on the server's
//     machine.
//   - An embed session that was not given the whole workspace's workflows, and a
//     key bound to one workflow, may not use an event stream
//     (nodes.EventStreamIssues): its channels are the workspace's.
//   - Both may not use a document that attaches an unscoped credential, one that
//     would follow a request to any host. Either caller may edit where a request
//     goes — an HTTP node's URL, a model node's base URL — so a credential with
//     no scope is, in their hands, a way to read its secret off the wire. With a
//     scope, the credential is refused at every host outside it whatever URL
//     they type, so no finer rule about node types and target hosts is needed:
//     that one would have to predict a URL an expression decides at run time.

// confinedCaller reports whether the request comes from a caller whose document
// is checked, and the words a refusal names it by.
func confinedCaller(ctx context.Context) (embed.Session, bool, string, bool) {
	if session, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		return session, true, "this embed session", true
	}
	if principal, found := auth.PrincipalFrom(ctx); found && principal.Kind == auth.KindAPIKey && principal.Scoped() {
		return embed.Session{}, false, "this agent token", true
	}
	return embed.Session{}, false, "", false
}

// confinedDocumentProblem refuses a document that reaches outside what the
// confined caller making the request may reach.
//
// It answers 403 rather than 422: the document may be perfectly valid, and the
// caller is an integrator who needs to know the session's authority is narrower
// than their editor assumed. The detail names each offending node, because a
// refusal nobody can act on just moves the debugging into the host's logs.
//
// A request from an unconfined caller — the internal dashboard, the tenant's
// own key — is unaffected: its caller is the tenant, and the tenant may
// reference anything it owns.
func confinedDocumentProblem(ctx context.Context, store repository.CredentialRepository, tenant repository.TenantScope, document workflow.Document) error {
	issues, err := confinedDocumentIssues(ctx, store, tenant, document)
	if err != nil || len(issues) == 0 {
		return err
	}
	_, _, caller, _ := confinedCaller(ctx)
	return huma.Error403Forbidden(caller + " cannot use that workflow document: " + strings.Join(issues, "; "))
}

// confinedDocumentIssues says, one sentence each, what in a document is outside
// the authority of the confined caller making the request.
func confinedDocumentIssues(ctx context.Context, store repository.CredentialRepository, tenant repository.TenantScope, document workflow.Document) ([]string, error) {
	session, embedded, caller, confined := confinedCaller(ctx)
	if !confined {
		return nil, nil
	}
	var issues []string
	// A session is not told anything about a credential outside its grant —
	// not even whether it is scoped — so those ids answer only to the grant.
	visible := func(string) bool { return true }
	if embedded {
		// A save's body carries no id, and the check needs one to tell a
		// document naming its own workflow (settings.errorWorkflow) from one
		// naming a sibling. A session only ever writes its own workflow.
		if document.ID == "" {
			document.ID = session.WorkflowID
		}
		issues = nodes.EmbedScopeIssues(document, session.Confinement)
		visible = session.Confinement.AllowsCredential
	} else {
		issues = nodes.ConfinedWorkspaceIssues(document, keyWorkspaceConfinement(ctx), "an agent token")
		issues = append(issues, nodes.CodingAgentIssues(document, "an agent token")...)
		issues = append(issues, nodes.ExecuteCommandIssues(document, "an agent token")...)
		if keyWorkspaceConfinement(ctx) == nodes.KilasFlowRefused {
			issues = append(issues, nodes.EventStreamIssues(document, "an agent token bound to one workflow")...)
		}
	}
	unscoped, err := nodes.UnscopedCredentialIssues(document, func(credentialID string) (credentials.Record, bool, error) {
		if !visible(credentialID) {
			return credentials.Record{}, false, nil
		}
		if store == nil {
			return credentials.Record{}, false, errNoCredentialStore
		}
		record, err := store.Get(ctx, tenant, credentialID)
		if errors.Is(err, repository.ErrNotFound) {
			// Nothing stored under that id is nothing to send: the run fails
			// on the missing credential by name.
			return credentials.Record{}, false, nil
		}
		return record, err == nil, err
	})
	if errors.Is(err, errNoCredentialStore) {
		// Without the store the scope cannot be read, and an unchecked
		// credential is exactly the hole this closes.
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable: " + caller + " cannot attach a credential here")
	}
	if err != nil {
		return nil, serverProblem(ctx, "credential scope check failed", err)
	}
	return append(issues, unscoped...), nil
}

// keyWorkspaceConfinement is what a scoped key may do with the KilasFlow node.
// A key bound to one workflow is confined to that workflow's own runs, so it
// may not place a node that reaches the others; a tenant-wide key may read the
// whole tenant through the API, so the node may too, but it may not change
// activation or delete an execution, which the API keeps for the tenant-wide
// key (embed.NormalizeKeyScopes, and the execution delete route).
func keyWorkspaceConfinement(ctx context.Context) nodes.KilasFlowConfinement {
	if principal, found := auth.PrincipalFrom(ctx); found && strings.TrimSpace(principal.WorkflowID) != "" {
		return nodes.KilasFlowRefused
	}
	return nodes.KilasFlowReadOnly
}

// errNoCredentialStore marks a document check run by a handler with no
// credential store wired.
var errNoCredentialStore = errors.New("credential storage is not configured")

// confinedDocumentProblem is the handler's form of the check, bound to its
// credential store and the caller's tenant.
func (handler *Workflows) confinedDocumentProblem(ctx context.Context, document workflow.Document) error {
	return confinedDocumentProblem(ctx, handler.credentials, handler.tenant(ctx), document)
}

// embedConfinementOf derives the confinement a session for this workflow
// carries, from the revision its owner published.
//
// The active revision is the right source and the latest draft is the fallback.
// An embed session can make a revision active only with a scope its host
// minted on purpose — workflow:publish for a named revision, workflow:activate
// for the latest — and either way the revision is checked against the
// session's own confinement first (confinedVersionProblem, and
// checkedActivationRevision in Activate). So the active revision is either one the
// owner authored or one held to a confinement minted from such a revision: a
// session can narrow what the next session is minted with, never widen it
// beyond what a mint granted. And the point of minting the confinement here
// rather than deriving it per request is that a revision poisoned before this
// check existed can no longer authorise itself.
//
// The one widening is the host's own. A session minted with an allow set may
// publish a revision that uses what was declared — or, on a workflow never
// activated, merely save one, since the latest draft is then the source — and
// the next session derives it from that revision. Every declared id was checked
// against the tenant and declared by the tenant's own key, so the trust root is
// the same; but on a workflow shared between end users, a declared grant
// outlives the session it was declared for.
//
// A workflow that has never been activated confines its session to whatever its
// latest draft references. That draft predates the session, so it was authored
// by the owner.
func embedConfinementOf(stored workflow.StoredWorkflow) embed.Confinement {
	return nodes.DocumentReferences(embedRevisionOf(stored).Document)
}

// embedRevisionOf is the revision a session's derived grants are read from:
// the active one, or the latest draft of a workflow never activated.
func embedRevisionOf(stored workflow.StoredWorkflow) workflow.Version {
	revision := stored.LatestVersion
	if stored.ActiveVersion != nil {
		revision = *stored.ActiveVersion
	}
	return revision
}

// confinedVersionProblem checks a stored revision a confined caller is about to
// make the workflow's own or run: a publish, a restore that appends it as a new
// draft, or a run pinned to it.
//
// Those endpoints are inside a session's authority — a restore under
// workflow:write, a run under workflow:run, and a publish, which is how a draft
// becomes the version production traffic runs, under workflow:publish — so a
// revision saved
// before the confinement existed, or saved by an owner against broader rules,
// must be re-checked at the moment it becomes live rather than trusted because
// it is already stored.
func (handler *Workflows) confinedVersionProblem(ctx context.Context, workflowID, versionID string) error {
	if _, _, _, confined := confinedCaller(ctx); !confined {
		return nil
	}
	version, err := handler.workflows.GetVersionByID(ctx, handler.tenant(ctx), workflowID, versionID)
	if err != nil {
		return handler.problem(ctx, err)
	}
	return handler.confinedDocumentProblem(ctx, version.Document)
}

// confinedStoredProblem checks the revision a run would actually compile.
//
// A manual run queues the workflow's latest revision, so that is the document
// checked — not the active one. The distinction matters: an old, unconfined
// revision can be the latest one, and a run is exactly the moment it would
// otherwise execute with the tenant's authority. Checking here rather than in
// the engine is deliberate: an embed session and a scoped key are HTTP-layer
// identities, and this is the route by which one starts a run.
//
// It names the revision it checked, for the run to execute that one: a person
// may save another before the run is queued. It names none for an unconfined
// caller.
func (handler *Workflows) confinedStoredProblem(ctx context.Context, workflowID string) (string, error) {
	if _, _, _, confined := confinedCaller(ctx); !confined {
		return "", nil
	}
	stored, err := handler.workflows.Get(ctx, handler.tenant(ctx), workflowID)
	if err != nil {
		return "", handler.problem(ctx, err)
	}
	return stored.LatestVersion.ID, handler.confinedDocumentProblem(ctx, stored.LatestVersion.Document)
}

// checkedActivationRevision checks the revision an activation would pin, the
// latest one, and names it so that the activation can pin that one and no
// newer: a person may save between the check and the pin. It names none for an
// unconfined caller, who activates whatever is latest.
//
// An agent cannot repair a refusal here by itself: its own saves pass the same
// check, so what is refused came from somebody else. The answer says who acts.
func (handler *Workflows) checkedActivationRevision(ctx context.Context, workflowID string) (string, error) {
	_, embedded, _, confined := confinedCaller(ctx)
	if !confined {
		return "", nil
	}
	stored, err := handler.workflows.Get(ctx, handler.tenant(ctx), workflowID)
	if err != nil {
		return "", handler.problem(ctx, err)
	}
	if embedded {
		return stored.LatestVersion.ID, handler.confinedDocumentProblem(ctx, stored.LatestVersion.Document)
	}
	issues, err := confinedDocumentIssues(ctx, handler.credentials, handler.tenant(ctx), stored.LatestVersion.Document)
	if err != nil {
		return "", err
	}
	if len(issues) > 0 {
		return "", huma.Error403Forbidden("A person has to switch this workflow on. Its latest version uses what an agent token may not: " + strings.Join(issues, "; "))
	}
	return stored.LatestVersion.ID, nil
}

// workflowMaker says which API key made a workflow. A store that cannot say
// leaves a key without the workflows it made.
type workflowMaker interface {
	MakerKeyID(ctx context.Context, tenant repository.TenantScope, workflowID string) (string, error)
}

// ownActivationProblem refuses a scoped key the activation of a workflow it did
// not make, and returns the context to activate under.
//
// A key that is bound to one workflow was given that workflow by name. Any
// other holds workflow:activate for its own work: the workflows whose first
// revision it saved. The owner's own stay as the owner left them, running or
// not. An endpoint it switches on may not take over one that is already served.
func (handler *Workflows) ownActivationProblem(ctx context.Context, workflowID string) (context.Context, error) {
	principal, found := auth.PrincipalFrom(ctx)
	if !found || principal.Kind != auth.KindAPIKey || !principal.Scoped() {
		return ctx, nil
	}
	if strings.TrimSpace(principal.WorkflowID) == "" {
		var maker string
		if store, ok := handler.workflows.(workflowMaker); ok {
			var err error
			if maker, err = store.MakerKeyID(ctx, handler.tenant(ctx), workflowID); err != nil {
				return ctx, handler.problem(ctx, err)
			}
		}
		if maker == "" || maker != principal.KeyID {
			return ctx, huma.Error403Forbidden("This agent token can switch only the workflows it made itself.")
		}
	}
	return repository.WithoutEndpointOverlap(ctx), nil
}

// embedAllowsCredential reports whether an embed session may see one credential.
//
// An internal caller sees every credential in its tenant. An embed session sees
// only the ids its confinement grants — the published revision's, plus what its
// host declared at mint — so the picker offers exactly what the session's
// document may attach instead of every name the tenant stores.
func embedAllowsCredential(ctx context.Context, credentialID string) bool {
	session, embedded := middleware.EmbedSessionFrom(ctx)
	if !embedded {
		return true
	}
	return session.Confinement.AllowsCredential(credentialID)
}
