package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// folders answers a workflow's metadata, for the workspace-session cases.
type folders map[string]map[string]string

func (stored folders) Get(_ context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error) {
	metadata, found := stored[tenant.ID+"/"+workflowID]
	if !found {
		return workflow.StoredWorkflow{}, repository.ErrNotFound
	}
	return workflow.StoredWorkflow{ID: workflowID, Metadata: metadata}, nil
}

// refusingVerifier answers every token as forged.
type refusingVerifier struct{}

func (refusingVerifier) Verify(string) (embed.Session, error) {
	return embed.Session{}, embed.ErrInvalidSession
}

func chatRequest(method string) *http.Request {
	return httptest.NewRequest(method, "/webhook/route-1", nil)
}

// A signed-in user of the chat's own tenant is admitted, and named; a session
// of another tenant, a disabled or changed account, a gate with sign-in off,
// and a post from another origin are not.
func TestChatCallersAdmitASignedInUserOfTheChatsTenantOnly(t *testing.T) {
	issuer := middlewareIssuer(t)
	user := account()
	disabled := account()
	at := time.Now()
	disabled.DisabledAt = &at
	changed := account()
	changed.PasswordHash = "pbkdf2-sha256$600000$c2FsdA$b3RoZXI"

	for _, c := range []struct {
		name   string
		signIn config.AuthMode
		stored repository.User
		tenant string
		origin string
		method string
		want   bool
	}{
		{name: "signed in, same tenant, the page itself", signIn: config.AuthOn, stored: user, tenant: "tenant-a", method: http.MethodGet, want: true},
		{name: "signed in, a post from the page's own origin", signIn: config.AuthOn, stored: user, tenant: "tenant-a", origin: "http://example.com", method: http.MethodPost, want: true},
		{name: "another tenant's chat", signIn: config.AuthOn, stored: user, tenant: "tenant-b", method: http.MethodPost},
		{name: "a disabled account", signIn: config.AuthOn, stored: disabled, tenant: "tenant-a", method: http.MethodPost},
		{name: "a password changed since sign-in", signIn: config.AuthOn, stored: changed, tenant: "tenant-a", method: http.MethodPost},
		{name: "a post from a sibling site", signIn: config.AuthOn, stored: user, tenant: "tenant-a", origin: "https://evil.example.com", method: http.MethodPost},
		{name: "a post from an opaque origin", signIn: config.AuthOn, stored: user, tenant: "tenant-a", origin: "null", method: http.MethodPost},
		{name: "sign-in is off on this instance", signIn: config.AuthOff, stored: user, tenant: "tenant-a", method: http.MethodPost},
	} {
		t.Run(c.name, func(t *testing.T) {
			gate := NewSessionGate(AuthOptions{SignIn: signin.Fixed(c.signIn), Sessions: issuer, Users: &accounts{user: c.stored}})
			callers := NewChatCallers(gate, nil, "", nil)
			request := chatRequest(c.method)
			request.AddCookie(sessionCookie(t, issuer, user))
			if c.origin != "" {
				request.Header.Set("Origin", c.origin)
			}
			caller, admitted, err := callers.Identify(request, c.tenant, "wf-1")
			if admitted != c.want || err != nil {
				t.Fatalf("admitted = %v, %v, want %v", admitted, err, c.want)
			}
			if admitted && (caller.UserID != user.ID || caller.Email != user.Email) {
				t.Errorf("caller = %+v, want the signed-in user", caller)
			}
		})
	}
}

// No cookie, a forged cookie, and no gate at all are refusals.
func TestChatCallersRefuseARequestWithNoSession(t *testing.T) {
	issuer := middlewareIssuer(t)
	gate := NewSessionGate(AuthOptions{SignIn: signin.Fixed(config.AuthOn), Sessions: issuer, Users: &accounts{user: account()}})

	if _, admitted, err := NewChatCallers(gate, nil, "", nil).Identify(chatRequest(http.MethodPost), "tenant-a", "wf-1"); admitted || err != nil {
		t.Error("a request with no session was admitted")
	}
	forged := chatRequest(http.MethodPost)
	forged.AddCookie(&http.Cookie{Name: "kilasflow_session", Value: "not-a-session"})
	if _, admitted, err := NewChatCallers(gate, nil, "", nil).Identify(forged, "tenant-a", "wf-1"); admitted || err != nil {
		t.Error("a forged session was admitted")
	}
	signed := chatRequest(http.MethodPost)
	signed.AddCookie(sessionCookie(t, issuer, account()))
	if _, admitted, err := NewChatCallers(nil, nil, "", nil).Identify(signed, "tenant-a", "wf-1"); admitted || err != nil {
		t.Error("a session was admitted with no gate to check it")
	}
	var callers *ChatCallers
	if _, admitted, err := callers.Identify(signed, "tenant-a", "wf-1"); admitted || err != nil {
		t.Error("a nil check admitted a caller")
	}
}

// An embed token admits its holder only to a chat of the workflow it is bound
// to (or of a workflow in its folder), of its tenant, from its origin, and
// only when it may run workflows. It is never named as a user.
func TestChatCallersHoldAnEmbedTokenToItsWorkflow(t *testing.T) {
	workflowSession := embed.Session{
		TenantID: "tenant-a", WorkflowID: "wf-1", Origin: "https://host.example",
		Scopes: []embed.Scope{embed.ScopeRun},
	}
	readOnly := workflowSession
	readOnly.Scopes = []embed.Scope{embed.ScopeRead, embed.ScopeWrite}
	folder := embed.Session{
		TenantID: "tenant-a", Origin: "https://host.example", Scopes: []embed.Scope{embed.ScopeRun},
		Workspace: &embed.Workspace{Key: "folder", Value: "support"},
	}
	datastore := embed.Session{
		TenantID: "tenant-a", DatastoreID: "ds-1", Origin: "https://host.example",
		Scopes: []embed.Scope{embed.ScopeDatastoreWrite},
	}
	metadata := folders{
		"tenant-a/wf-1": {"folder": "support"},
		"tenant-a/wf-2": {"folder": "sales"},
	}

	for _, c := range []struct {
		name      string
		session   embed.Session
		tenant    string
		workflow  string
		origin    string
		workflows WorkflowReader
		want      bool
	}{
		{name: "its own workflow", session: workflowSession, tenant: "tenant-a", workflow: "wf-1", origin: "https://host.example", want: true},
		{name: "another workflow", session: workflowSession, tenant: "tenant-a", workflow: "wf-2", origin: "https://host.example"},
		{name: "another tenant", session: workflowSession, tenant: "tenant-b", workflow: "wf-1", origin: "https://host.example"},
		{name: "another origin", session: workflowSession, tenant: "tenant-a", workflow: "wf-1", origin: "https://elsewhere.example"},
		{name: "a session that cannot run", session: readOnly, tenant: "tenant-a", workflow: "wf-1", origin: "https://host.example"},
		{name: "a folder that holds the workflow", session: folder, tenant: "tenant-a", workflow: "wf-1", origin: "https://host.example", workflows: metadata, want: true},
		{name: "a folder that does not", session: folder, tenant: "tenant-a", workflow: "wf-2", origin: "https://host.example", workflows: metadata},
		{name: "a folder with nothing to check it against", session: folder, tenant: "tenant-a", workflow: "wf-1", origin: "https://host.example"},
		{name: "a datastore session", session: datastore, tenant: "tenant-a", workflow: "wf-1", origin: "https://host.example", workflows: metadata},
	} {
		t.Run(c.name, func(t *testing.T) {
			callers := NewChatCallers(nil, fixedVerifier{session: c.session}, "", c.workflows)
			request := chatRequest(http.MethodPost)
			request.Header.Set("Authorization", "Bearer kfe1.token")
			request.Header.Set("Origin", c.origin)
			caller, admitted, err := callers.Identify(request, c.tenant, c.workflow)
			if admitted != c.want || err != nil {
				t.Fatalf("admitted = %v, %v, want %v", admitted, err, c.want)
			}
			if caller.UserID != "" || caller.Email != "" {
				t.Errorf("caller = %+v, want no user: an embed session's holder is not an account here", caller)
			}
			if admitted && caller.Subject == "" {
				t.Errorf("caller = %+v, want the embed session's end user as its subject", caller)
			}
		})
	}
}

// Each embed end user chats as a subject of its own: the host's actor when
// it named one, whatever token it holds, and the embed session otherwise; an
// actor id never reads as a session id.
func TestChatCallersNameEachEmbedEndUser(t *testing.T) {
	base := embed.Session{
		ID: "embed-session-1", TenantID: "tenant-a", WorkflowID: "wf-1", Origin: "https://host.example",
		Scopes: []embed.Scope{embed.ScopeRun},
	}
	subject := func(session embed.Session) string {
		t.Helper()
		request := chatRequest(http.MethodPost)
		request.Header.Set("Authorization", "Bearer kfe1.token")
		request.Header.Set("Origin", "https://host.example")
		caller, admitted, _ := NewChatCallers(nil, fixedVerifier{session: session}, "", nil).Identify(request, "tenant-a", "wf-1")
		if !admitted {
			t.Fatalf("session %+v was refused", session)
		}
		return caller.Subject
	}
	alice, aliceAgain, bob := base, base, base
	alice.Actor = &embed.Actor{ID: "alice"}
	aliceAgain.ID, aliceAgain.Actor = "embed-session-2", &embed.Actor{ID: "alice"}
	bob.Actor = &embed.Actor{ID: "bob"}
	anonymous := base
	other := base
	other.ID = "embed-session-3"
	tricky := base
	tricky.Actor = &embed.Actor{ID: "session:embed-session-1"}

	if subject(alice) != subject(aliceAgain) {
		t.Error("one host user holding two tokens chats as two subjects")
	}
	if subject(alice) == subject(bob) {
		t.Error("two host users chat as one subject")
	}
	if subject(anonymous) == subject(other) || subject(anonymous) == subject(alice) {
		t.Error("an embed session without an actor shares a subject with another end user")
	}
	if subject(tricky) == subject(anonymous) {
		t.Error("an actor id spelled like a session id reads as that session")
	}
}

// A request carrying an embed token is that token's: a token that does not
// admit it is not rescued by a session cookie the same browser holds, and a
// deployment with no embed key admits no token at all.
func TestChatCallersNeverFallBackFromARefusedEmbedToken(t *testing.T) {
	issuer := middlewareIssuer(t)
	gate := NewSessionGate(AuthOptions{SignIn: signin.Fixed(config.AuthOn), Sessions: issuer, Users: &accounts{user: account()}})
	for name, verifier := range map[string]EmbedVerifier{"forged token": refusingVerifier{}, "no embed key": nil} {
		t.Run(name, func(t *testing.T) {
			request := chatRequest(http.MethodPost)
			request.AddCookie(sessionCookie(t, issuer, account()))
			request.Header.Set("Authorization", "Bearer kfe1.token")
			if _, admitted, err := NewChatCallers(gate, verifier, "", nil).Identify(request, "tenant-a", "wf-1"); admitted || err != nil {
				t.Error("a refused embed token fell back to the session cookie")
			}
		})
	}
}

// The gate is the API's own check: a lookup that fails refuses the session.
func TestSessionGateRefusesWhenTheAccountCannotBeRead(t *testing.T) {
	issuer := middlewareIssuer(t)
	request := chatRequest(http.MethodGet)
	request.AddCookie(sessionCookie(t, issuer, account()))
	gate := NewSessionGate(AuthOptions{SignIn: signin.Fixed(config.AuthOn), Sessions: issuer, Users: &accounts{err: errors.New("database down")}})
	if _, err := gate.Principal(request); err == nil {
		t.Error("a session whose account could not be read was admitted")
	}
	var missing *SessionGate
	if _, err := missing.Principal(request); err == nil {
		t.Error("a nil gate admitted a session")
	}
}

// A database that is away says nothing about who is signed in, so the check
// reports that it could not be made instead of a refusal.
func TestChatCallersReportACheckThatCouldNotBeMade(t *testing.T) {
	away := fmt.Errorf("read: %w", repository.ErrUnavailable)
	issuer := middlewareIssuer(t)
	gate := NewSessionGate(AuthOptions{SignIn: signin.Fixed(config.AuthOn), Sessions: issuer, Users: &accounts{user: account(), err: away}})
	signed := chatRequest(http.MethodPost)
	signed.AddCookie(sessionCookie(t, issuer, account()))
	if _, admitted, err := NewChatCallers(gate, nil, "", nil).Identify(signed, "tenant-a", "wf-1"); admitted || !errors.Is(err, repository.ErrUnavailable) {
		t.Errorf("a session that could not be looked up = %v, %v", admitted, err)
	}
	gone := NewSessionGate(AuthOptions{SignIn: signin.Fixed(config.AuthOn), Sessions: issuer, Users: &accounts{err: repository.ErrNotFound}})
	if _, admitted, err := NewChatCallers(gone, nil, "", nil).Identify(signed, "tenant-a", "wf-1"); admitted || err != nil {
		t.Errorf("a session of a deleted account = %v, %v, want a refusal", admitted, err)
	}
}
