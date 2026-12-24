// Package agentmcp serves the Model Context Protocol on the server itself, at
// /mcp, for AI agents.
//
// An agent needs an address and a key, and nothing installed beside it. The
// tools are the agent set of the command line (internal/cli), and a call runs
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
	// Version is the server's version.
	Version string
	// PublicURL is where the server is reached, for links to the editor. Empty
	// takes it from the request.
	PublicURL string
	Logger    *slog.Logger
}

// New returns the handler for mcp.HTTPPath.
func New(options Options) http.Handler {
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	endpoint := &endpoint{options: options, keys: map[string]int{}, tenants: map[string]int{}}

	return mcp.NewHTTPHandler(endpoint.admit, maxBody)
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
	if refusal := e.enter(principal); refusal != nil {
		return nil, nil, refusal
	}

	server, err := cli.NewAgentMCPServer(cli.AgentMCP{
		Version:   e.options.Version,
		EditorURL: embed.SelfURL(e.options.PublicURL, r.Header.Get("X-Forwarded-Proto"), r.Host, r.TLS != nil),
		Transport: inProcess{api: e.options.API, caller: r, principal: func(ctx context.Context) (auth.Principal, error) {
			return e.stillAdmitted(ctx, r)
		}},
		Context: r.Context(),
		Timeout: callTimeout,
	})
	if err != nil {
		e.leave(principal)
		e.options.Logger.ErrorContext(r.Context(), "the tools for agents could not be built", "error", err)

		return nil, nil, &mcp.Refusal{Status: http.StatusInternalServerError, Message: "the tools could not be built"}
	}

	return server, func() { e.leave(principal) }, nil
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
	if !found || !auth.LooksLikeKey(token) || e.options.Keys == nil {
		return auth.Principal{}, unauthorized()
	}
	principal, err := middleware.KeyPrincipal(r.Context(), e.options.Keys, token)
	switch {
	case errors.Is(err, repository.ErrUnavailable):
		if r.Context().Err() == nil {
			e.options.Logger.ErrorContext(r.Context(), "an agent's key could not be checked", "error", err)
		}

		return auth.Principal{}, unavailable()
	case err != nil:
		return auth.Principal{}, unauthorized()
	case !principal.Scoped():
		return auth.Principal{}, &mcp.Refusal{
			Status: http.StatusForbidden,
			Message: "this key can do everything in its workspace, which is too much for an agent: make one with scopes, " +
				"such as workflow:read, workflow:write and workflow:run",
		}
	}

	return principal, nil
}

// errRefused is a key that was good when the call began and isn't any more.
var errRefused = errors.New("the key is no longer accepted")

// stillAdmitted asks again who the caller is, before each request a call makes
// of the API. A key that is revoked or runs out ends there, as it does for a
// caller of the API itself, however long the call has been going.
func (e *endpoint) stillAdmitted(ctx context.Context, r *http.Request) (auth.Principal, error) {
	token, _ := mcp.BearerToken(r)
	principal, err := middleware.KeyPrincipal(ctx, e.options.Keys, token)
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

func unauthorized() *mcp.Refusal {
	return &mcp.Refusal{
		Status: http.StatusUnauthorized, Challenge: challenge,
		Message: "send a KilasFlow API key as Authorization: Bearer <key>",
	}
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
