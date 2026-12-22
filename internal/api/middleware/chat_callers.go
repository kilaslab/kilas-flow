package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// WorkflowReader reads one workflow of a tenant, for the folder a workspace
// embed session is confined to.
type WorkflowReader interface {
	Get(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error)
}

// ChatCallers decides who may use a public chat whose authentication is
// KilasFlow user auth: a person signed in to the chat's own tenant, or the
// holder of an embed session that may run the chat's workflow.
//
// It asks the questions the API asks, with the API's own machinery: the
// session is revalidated by SessionGate, which is Authenticate's check, and an
// embed token is verified, held to its origin and confined to its subject as
// EmbedAuth holds it. A chat is therefore never more open than the dashboard
// and the embedded editor are.
type ChatCallers struct {
	sessions  *SessionGate
	embeds    EmbedVerifier
	publicURL string
	workflows WorkflowReader
}

// NewChatCallers composes the check. sessions may be nil (no session is
// admitted), embeds may be nil (no embed token is), and workflows may be nil
// (no workspace session is: its folder cannot be checked without them).
func NewChatCallers(sessions *SessionGate, embeds EmbedVerifier, publicURL string, workflows WorkflowReader) *ChatCallers {
	return &ChatCallers{sessions: sessions, embeds: embeds, publicURL: publicURL, workflows: workflows}
}

// Identify reports who a request to a chat of tenantID's workflowID is, and
// whether it may use the chat. Its signature is webhook.ChatIdentityFunc's, so
// composition hands it to the boundary as it is: the caller type is the
// boundary's own (this package may import internal/webhook; the boundary
// imports nothing of the API).
//
// A request that carries an embed token is that token's and nothing else's,
// as on the API: a token that does not admit it is a refusal, never a fall
// back to a cookie the same browser happens to hold.
//
// An error means the question could not be answered, because the database did
// not: nobody is admitted, and nobody is told that they are not signed in.
func (callers *ChatCallers) Identify(r *http.Request, tenantID, workflowID string) (webhook.ChatCaller, bool, error) {
	if callers == nil {
		return webhook.ChatCaller{}, false, nil
	}
	if token := embedToken(r); token != "" {
		session, admitted, err := callers.embedAdmits(r, token, tenantID, workflowID)
		if !admitted || err != nil {
			return webhook.ChatCaller{}, false, err
		}
		return webhook.ChatCaller{Subject: embedSubject(session)}, true, nil
	}
	principal, err := callers.sessions.Principal(r)
	if errors.Is(err, repository.ErrUnavailable) {
		return webhook.ChatCaller{}, false, err
	}
	if err != nil || principal.TenantID != tenantID {
		return webhook.ChatCaller{}, false, nil
	}
	// The session cookie is SameSite=Lax, which keeps another site's posts
	// from carrying it but not a sibling subdomain's. A request that says
	// where it comes from must come from this instance, where the hosted chat
	// page is — embed.IsSelfOrigin, the same rule the chat's own origin check
	// (webhook refuseChatOrigin) applies; a navigation to the page sends no
	// Origin and is let through, since opening the page runs nothing.
	if origin := r.Header.Get("Origin"); origin != "" && !embed.IsSelfOrigin(r, callers.publicURL, origin) {
		return webhook.ChatCaller{}, false, nil
	}
	return webhook.ChatCaller{UserID: principal.UserID, Email: principal.Label}, true, nil
}

// embedAdmits checks an embed token for a chat: valid, used from the origin it
// was minted for, of the chat's tenant, allowed to run workflows, and bound to
// this workflow — or to a workspace folder that holds it. A datastore session
// reaches no workflow at all.
//
// Run is the scope asked for because a chat message is a run: a session that
// may only read or edit the workflow cannot start it through the editor, and
// must not through its chat either.
func (callers *ChatCallers) embedAdmits(r *http.Request, token, tenantID, workflowID string) (embed.Session, bool, error) {
	if callers.embeds == nil {
		return embed.Session{}, false, nil
	}
	session, err := callers.embeds.Verify(token)
	if err != nil || session.TenantID != tenantID {
		return embed.Session{}, false, nil
	}
	if !originPermitted(r, session, callers.publicURL) || !session.Allows(embed.ScopeRun) {
		return embed.Session{}, false, nil
	}
	switch {
	case session.WorkflowID != "":
		return session, session.WorkflowID == workflowID, nil
	case session.Workspace != nil:
		if callers.workflows == nil {
			return embed.Session{}, false, nil
		}
		stored, err := callers.workflows.Get(r.Context(), repository.TenantScope{ID: tenantID}, workflowID)
		if errors.Is(err, repository.ErrNotFound) {
			return embed.Session{}, false, nil
		}
		if err != nil {
			return embed.Session{}, false, fmt.Errorf("read the chat's workflow: %w", err)
		}
		return session, session.Workspace.Contains(stored.Metadata), nil
	default:
		return embed.Session{}, false, nil
	}
}

// embedSubject names the end user an embed session chats for, so two of a
// host's users who pick the same chat session id hold two conversations: the
// host's actor when it named one (stable across the tokens it mints for that
// user), and otherwise the embed session itself (a conversation then lasts as
// long as the token it began under). The kind prefix keeps an actor id from
// ever reading as a session id.
func embedSubject(session embed.Session) string {
	if session.Actor != nil && session.Actor.ID != "" {
		return "actor:" + session.Actor.ID
	}
	return "session:" + session.ID
}
