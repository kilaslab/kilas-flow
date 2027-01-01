// Package agentmcp serves the Model Context Protocol on the server itself, at
// /mcp, for AI agents.
//
// An agent needs an address and a key, and nothing installed beside it. An app
// that takes no key signs in instead (internal/mcpoauth), and is a caller like
// one with a key from there on. The
// tools are the agent set of the command line (internal/cli), or with
// ?tools=all every command a scoped key may run, and a call runs
// the same command it would there. What differs is how the command reaches the
// API: the request is handed to the server's own router in this process, as the
// caller the key stands for. So a tool can do what that key can do over
// /api/v1 and nothing more: the scope gate, the document checks, a tenant's
// limits and its turned-off nodes all sit behind the same router.
//
// What it refuses beyond that:
//
//   - a server that asks nobody to sign in, because there everyone who reaches
//     the port is the owner, and an agent would be too;
//   - a key without scopes, which is the workspace's own and can do everything
//     in it. An agent reads mail and web pages, and what it reads can talk it
//     into things, so it gets a key that says what it may do.
package agentmcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/cli"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	// callTimeout bounds one tool call. Clients commonly give up after a
	// minute, and an answer that says a run is still going is worth more than
	// no answer.
	callTimeout = 50 * time.Second
	// How many calls may be open: of one key, of one workspace, and of all.
	// An agent makes one at a time, or a handful side by side. The other two
	// are there because a workspace can make any number of keys, and because
	// an answer is held in memory while it is cut to size.
	callsPerKey    = 8
	callsPerTenant = 16
	callsInAll     = 64
	// Once callsBeforeSharing are open, a workspace that has callsWhenBusy of
	// them gets no more, so a few busy ones can't shut out the others.
	callsBeforeSharing = 48
	callsWhenBusy      = 4
	// maxBody bounds a message: a workflow as large as the API takes, and what
	// a tool call puts around it.
	maxBody = 1<<20 + 64<<10
	// retryAfter is what a caller past that is told to wait, in seconds.
	retryAfter = 5
)

// Options wires the endpoint.
type Options struct {
	// API is the server's router, which every tool call goes through.
	API http.Handler
	// SignIn says whether this server asks for a sign-in.
	SignIn middleware.SignIn
	// Keys resolves the API key a request carries.
	Keys middleware.KeyAuthenticator
	// Apps resolves the token of an app that signed in. Nil takes keys alone.
	Apps SignedInApps
	// Version is the server's version.
	Version string
	// PublicURL is where the server is reached, for links to the editor. Empty
	// takes it from the request.
	PublicURL string
	Logger    *slog.Logger
}

// SignedInApps knows the apps somebody let in (internal/mcpoauth).
type SignedInApps interface {
	// Principal is the caller an access token stands for. Its error is a
	// refusal, except repository.ErrUnavailable.
	Principal(ctx context.Context, token string) (auth.Principal, error)
	// Challenge is the WWW-Authenticate header that tells a client how to sign
	// in. refused says that it sent a token.
	Challenge(refused bool) string
}

// New returns the handler for mcp.HTTPPath.
func New(options Options) http.Handler {
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	endpoint := &endpoint{options: options, keys: map[string]int{}, tenants: map[string]int{}}

	handler := mcp.NewHTTPHandler(endpoint.admit, maxBody)
	if options.Apps != nil {
		return forBrowsers(handler)
	}
	return handler
}

// forBrowsers lets an app that runs in a browser call from its own page, once it
// can sign in like any other.
//
// It is safe for every origin. What another site could borrow from a person's
// browser is their cookie, and none is read here nor allowed along: each request
// needs a bearer token, which a page only has if the app behind it was let in.
func forBrowsers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Access-Control-Allow-Origin", "*")
		// Where the refusal says how to sign in, and how long to wait.
		header.Set("Access-Control-Expose-Headers", "WWW-Authenticate, Retry-After")
		if r.Method == http.MethodOptions {
			// A browser asks this before it sends the token, so it comes without.
			header.Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
			header.Set("Access-Control-Allow-Headers",
				"Authorization, Content-Type, Accept, Mcp-Protocol-Version, Mcp-Session-Id, Last-Event-ID")
			header.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)

			return
		}
		next.ServeHTTP(w, r)
	})
}

type endpoint struct {
	options Options

	mutex sync.Mutex
	// The calls in progress: by key, by workspace, and all of them.
	keys    map[string]int
	tenants map[string]int
	all     int
}

const challenge = `Bearer realm="kilasflow"`

func (e *endpoint) admit(r *http.Request) (*mcp.Server, func(), *mcp.Refusal) {
	principal, refusal := e.caller(r)
	if refusal != nil {
		return nil, nil, refusal
	}
	all, refusal := allTools(r)
	if refusal != nil {
		return nil, nil, refusal
	}
	if refusal := e.enter(principal); refusal != nil {
		return nil, nil, refusal
	}

	server, err := cli.NewAgentMCPServer(cli.AgentMCP{
		Version:   e.options.Version,
		EditorURL: embed.SelfURL(e.options.PublicURL, r.Header.Get("X-Forwarded-Proto"), r.Host, r.TLS != nil),
		Transport: inProcess{api: e.options.API, caller: r, principal: func(ctx context.Context) (auth.Principal, error) {
			return e.stillAdmitted(ctx, r)
		}},
		Context:  r.Context(),
		Timeout:  callTimeout,
		AllTools: all,
	})
	if err != nil {
		e.leave(principal)
		e.options.Logger.ErrorContext(r.Context(), "the tools for agents could not be built", "error", err)

		return nil, nil, &mcp.Refusal{Status: http.StatusInternalServerError, Message: "the tools could not be built"}
	}

	return server, func() { e.leave(principal) }, nil
}

// allTools says whether the address asks for every tool: /mcp?tools=all. Only a
// key gets them, because it can call the API with the same scopes anyway. An
// app that signed in can't: these tools are all it reaches.
func allTools(r *http.Request) (bool, *mcp.Refusal) {
	token, _ := mcp.BearerToken(r)
	switch asked := r.URL.Query().Get("tools"); {
	case asked == "" || asked == "agent":
		return false, nil
	case asked != "all":
		return false, &mcp.Refusal{Status: http.StatusBadRequest, Message: "tools is agent or all"}
	case !auth.LooksLikeKey(token):
		return false, &mcp.Refusal{Status: http.StatusForbidden, Message: "tools=all is for an API key: leave it out of the address to sign in"}
	default:
		return true, nil
	}
}

// caller is who a request is from, or why it is not answered.
func (e *endpoint) caller(r *http.Request) (auth.Principal, *mcp.Refusal) {
	required, err := e.signInRequired(r.Context())
	if err != nil {
		return auth.Principal{}, unavailable()
	}
	if !required {
		return auth.Principal{}, &mcp.Refusal{
			Status:  http.StatusForbidden,
			Message: "this server asks nobody to sign in, so it does not answer agents: create its owner account in the editor first, then a key for the agent",
		}
	}

	token, found := mcp.BearerToken(r)
	principal, err := e.resolve(r.Context(), token)
	switch {
	case errors.Is(err, repository.ErrUnavailable):
		if r.Context().Err() == nil {
			e.options.Logger.ErrorContext(r.Context(), "an agent's key could not be checked", "error", err)
		}

		return auth.Principal{}, unavailable()
	case err != nil:
		return auth.Principal{}, e.unauthorized(found)
	case !principal.Scoped():
		return auth.Principal{}, &mcp.Refusal{
			Status: http.StatusForbidden,
			Message: "this key can do everything in its workspace, which is too much for an agent: make one with scopes, " +
				"such as workflow:read, workflow:write and workflow:run",
		}
	}

	return principal, nil
}

// resolve is who a token stands for: a key, or an app that signed in. Its error
// is a refusal, except repository.ErrUnavailable.
func (e *endpoint) resolve(ctx context.Context, token string) (auth.Principal, error) {
	switch {
	case auth.LooksLikeKey(token) && e.options.Keys != nil:
		return middleware.KeyPrincipal(ctx, e.options.Keys, token)
	case auth.LooksLikeOAuthAccess(token) && e.options.Apps != nil:
		return e.options.Apps.Principal(ctx, token)
	default:
		return auth.Principal{}, auth.ErrUnauthenticated
	}
}

// errRefused is a key that was good when the call began and isn't any more.
var errRefused = errors.New("the key is no longer accepted")

// stillAdmitted asks again who the caller is, before each request a call makes
// of the API. A key that is revoked or runs out ends there, as it does for a
// caller of the API itself, however long the call has been going. So does the
// access of an app that is disconnected.
func (e *endpoint) stillAdmitted(ctx context.Context, r *http.Request) (auth.Principal, error) {
	token, _ := mcp.BearerToken(r)
	principal, err := e.resolve(ctx, token)
	switch {
	case errors.Is(err, repository.ErrUnavailable):
		return auth.Principal{}, err
	case err != nil, !principal.Scoped():
		return auth.Principal{}, errRefused
	default:
		return principal, nil
	}
}

func (e *endpoint) signInRequired(ctx context.Context) (bool, error) {
	if e.options.SignIn == nil {
		return true, nil
	}

	return e.options.SignIn.Check(ctx)
}

func (e *endpoint) unauthorized(sent bool) *mcp.Refusal {
	refusal := &mcp.Refusal{
		Status: http.StatusUnauthorized, Challenge: challenge,
		Message: "send a KilasFlow API key as Authorization: Bearer <key>",
	}
	if e.options.Apps != nil {
		refusal.Challenge = e.options.Apps.Challenge(sent)
		refusal.Message += ", or sign in as the WWW-Authenticate header says"
	}
	return refusal
}

func unavailable() *mcp.Refusal {
	return &mcp.Refusal{Status: http.StatusServiceUnavailable, RetryAfter: retryAfter, Message: "the key could not be checked: try again"}
}

func (e *endpoint) enter(caller auth.Principal) *mcp.Refusal {
	e.mutex.Lock()
	defer e.mutex.Unlock()

	busy := func(status int, message string) *mcp.Refusal {
		return &mcp.Refusal{Status: status, RetryAfter: retryAfter, Message: message}
	}
	switch {
	case e.keys[caller.KeyID] >= callsPerKey:
		return busy(http.StatusTooManyRequests, "this key has too many calls open: wait for one to finish")
	case e.tenants[caller.TenantID] >= callsPerTenant:
		return busy(http.StatusTooManyRequests, "this workspace has too many calls open: wait for one to finish")
	case e.all >= callsInAll, e.all >= callsBeforeSharing && e.tenants[caller.TenantID] >= callsWhenBusy:
		return busy(http.StatusServiceUnavailable, "the server has too many calls open: try again")
	}
	e.keys[caller.KeyID]++
	e.tenants[caller.TenantID]++
	e.all++

	return nil
}

func (e *endpoint) leave(caller auth.Principal) {
	e.mutex.Lock()
	defer e.mutex.Unlock()

	for _, open := range []struct {
		calls map[string]int
		of    string
	}{{e.keys, caller.KeyID}, {e.tenants, caller.TenantID}} {
		if open.calls[open.of]--; open.calls[open.of] <= 0 {
			delete(open.calls, open.of)
		}
	}
	e.all--
}
