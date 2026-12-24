// Package mcpoauth lets an app sign in to /mcp, for the ones that take no key:
// Claude, ChatGPT and other clients that connect to a remote MCP server with
// OAuth and nothing else.
//
// It is an authorization server for one resource, this server's /mcp, as the
// Model Context Protocol asks for it (revision 2025-11-25): OAuth 2.1 with the
// authorization code flow, PKCE with S256, and public clients only. An app
// finds the way here from the 401 of /mcp, says who it is, and sends the person
// to /oauth/authorize. They sign in as they always do and choose on a page of
// the web app what the app may do. What it gets then is good at /mcp and
// nowhere else, and counts there as an API key with those scopes (Principal).
//
// What an app says about itself is not checked and can't be: anybody may call
// themselves Claude. The one thing that is known is where the answer goes, so
// that is what the page shows a person in plain sight, and an address that was
// not registered is never sent anything.
//
// Everything is addressed from server.public_url, never from a request's Host
// header: a client that is told another issuer by a forged one would take its
// answer there.
package mcpoauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const (
	// WellKnownPrefix and Prefix are what this package answers under.
	WellKnownPrefix = "/.well-known"
	Prefix          = "/oauth"
	// ConsentPath is the web app's page that asks the person. It is not under
	// Prefix, which the server answers itself.
	ConsentPath = "/connect-app"

	resourcePath    = WellKnownPrefix + "/oauth-protected-resource"
	issuerPath      = WellKnownPrefix + "/oauth-authorization-server"
	authorizePath   = Prefix + "/authorize"
	tokenPath       = Prefix + "/token"
	registerPath    = Prefix + "/register"
	revokePath      = Prefix + "/revoke"
	requestLife     = 10 * time.Minute
	codeLife        = 60 * time.Second
	accessLife      = time.Hour
	refreshLife     = 60 * 24 * time.Hour
	refreshGrace    = 30 * time.Second
	maxBody         = 64 << 10
	bodyReadTimeout = 5 * time.Second
	maxQuery        = 16 << 10
	maxAddress      = 1024
	maxState        = 2048
	maxRedirects    = 20
	maxName         = 100

	// What one caller may do in a minute. Hosted clients come from a few
	// addresses for everybody who uses them, and a proxy in front of this server
	// makes everybody one address. So an address is only counted where nothing
	// better is known: a signed-in person counts by their account, and an app
	// that holds a code or a token that exists by its grant.
	registersAMinute  = 20
	authorizesAMinute = 60
	failuresAMinute   = 300
	grantAMinute      = 30
)

// Offered is what a person can allow an app. Tables of data are not on it: no
// tool of /mcp works on them.
//
// A client is told all of it, also the switching on of workflows, which the page
// never ticks by itself: some clients break off when they get a scope that they
// did not ask for, and a person may add this one.
var Offered = []embed.Scope{embed.ScopeRead, embed.ScopeWrite, embed.ScopeRun, embed.ScopeActivate}

// Sessions knows the person a browser is signed in as. middleware.SessionGate is
// the one in production.
type Sessions interface {
	Principal(r *http.Request) (auth.Principal, error)
}

// Options wires the server.
type Options struct {
	Store *repository.GORMOAuthStore
	// SignIn says whether this server asks for a sign-in.
	SignIn middleware.SignIn
	// Sessions tells the people apart that apps send here. Nil counts everybody
	// by their address.
	Sessions Sessions
	// PublicURL is server.public_url; config.Validate has made sure that it is
	// an origin and nothing more.
	PublicURL string
	// HTTPPolicy is the deployment's egress policy. The documents apps describe
	// themselves in are read under it, without what it allows on private
	// networks.
	HTTPPolicy safehttp.Policy
	// Documents replaces the client those are read with, in a test.
	Documents *http.Client
	Logger    *slog.Logger
	Now       func() time.Time
}

// Server is the authorization server of /mcp.
type Server struct {
	options   Options
	issuer    string
	resource  string
	documents *http.Client
	described *freshcache.Cache[repository.OAuthClient]
	reading   reading

	registers, authorizes, failures, grants *middleware.LoginLimiter
}

// New builds the server.
func New(options Options) *Server {
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	// A client compares the issuer letter for letter with where it came from,
	// and takes that from an address in its canonical form.
	issuer := embed.CanonicalOrigin(options.PublicURL)
	server := &Server{
		options: options, issuer: issuer, resource: issuer + mcp.HTTPPath,
		documents:  options.Documents,
		described:  freshcache.New[repository.OAuthClient](documentAge, 256),
		reading:    reading{sites: map[string]int{}},
		registers:  middleware.NewLoginLimiter(registersAMinute).EvictingOldest(),
		authorizes: middleware.NewLoginLimiter(authorizesAMinute).EvictingOldest(),
		failures:   middleware.NewLoginLimiter(failuresAMinute).EvictingOldest(),
		grants:     middleware.NewLoginLimiter(grantAMinute).EvictingOldest(),
	}
	if server.documents == nil {
		server.documents = documentClient(options.HTTPPolicy)
	}
	return server
}

// readsDocuments says whether an app may be known by the address of a document.
// Not on a server that may only reach the hosts its operator listed: the app
// would prefer that way, and it would fail where registering works.
func (s *Server) readsDocuments() bool { return len(s.options.HTTPPolicy.AllowedHosts) == 0 }

// Challenge is the WWW-Authenticate header of a 401 from /mcp, where a client
// learns how to sign in. refused says that it did send a token.
func (s *Server) Challenge(refused bool) string {
	challenge := `Bearer realm="kilasflow"`
	if refused {
		challenge += `, error="invalid_token"`
	}
	return challenge + fmt.Sprintf(`, resource_metadata="%s", scope="%s"`, s.issuer+resourcePath+mcp.HTTPPath, scopeText(Offered))
}

// ServeHTTP answers everything under WellKnownPrefix and Prefix that no other
// route does.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")

	var method string
	var answer http.HandlerFunc
	switch r.URL.Path {
	case resourcePath, resourcePath + mcp.HTTPPath:
		method, answer = http.MethodGet, s.describeResource
	case issuerPath:
		method, answer = http.MethodGet, s.describeIssuer
	case registerPath:
		method, answer = http.MethodPost, s.register
	case tokenPath:
		method, answer = http.MethodPost, s.token
	case revokePath:
		method, answer = http.MethodPost, s.revoke
	case authorizePath:
		// The one a browser is sent to rather than a script.
		s.authorize(w, r)
		return
	default:
		NotFound(w, r)
		return
	}

	// A client that runs in a browser reads these from another origin. No cookie
	// plays a part in any of them, and none is allowed along.
	header.Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodOptions {
		header.Set("Access-Control-Allow-Methods", method+", OPTIONS")
		header.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
		header.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != method && (r.Method != http.MethodHead || method != http.MethodGet) {
		header.Set("Allow", method+", OPTIONS")
		refuse(w, http.StatusMethodNotAllowed, "invalid_request", "use "+method)
		return
	}
	if problem := s.closed(r.Context()); problem != nil {
		problem.write(w)
		return
	}
	answer(w, r)
}

// NotFound is what the addresses of this package answer where there is nothing,
// and all of them while signing in is switched off. Without it they would get
// the web app's page and a 200, which a client takes for an answer.
func NotFound(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"There is nothing at this address."}`))
}

// closed says why nobody can sign in right now: the server asks nobody to, so
// there is no account an app could be let in by.
func (s *Server) closed(ctx context.Context) *problem {
	if s.options.SignIn == nil {
		return nil
	}
	required, err := s.options.SignIn.Check(ctx)
	switch {
	case err != nil:
		return s.unavailable(ctx, err)
	case !required:
		return &problem{http.StatusForbidden, "access_denied",
			"this server asks nobody to sign in, so no app can sign in to it: create its owner account in the editor first"}
	}
	return nil
}

func (s *Server) describeResource(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.resource,
		"authorization_servers":    []string{s.issuer},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         Offered,
		"resource_name":            "KilasFlow",
	})
}

func (s *Server) describeIssuer(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         s.issuer,
		"authorization_endpoint":                         s.issuer + authorizePath,
		"token_endpoint":                                 s.issuer + tokenPath,
		"registration_endpoint":                          s.issuer + registerPath,
		"revocation_endpoint":                            s.issuer + revokePath,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"scopes_supported":                               Offered,
		"authorization_response_iss_parameter_supported": true,
		"client_id_metadata_document_supported":          s.readsDocuments(),
	})
}

// isResource says whether an app means this server's /mcp. The scheme and host
// of an address may be written in any case.
func (s *Server) isResource(named string) bool {
	parsed, err := url.Parse(named)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || strings.Contains(named, "#") {
		return false
	}
	return embed.CanonicalOrigin(named) == s.issuer && strings.TrimSuffix(parsed.EscapedPath(), "/") == mcp.HTTPPath
}

// problem is a refusal in the shape RFC 6749 gives it.
type problem struct {
	status      int
	code        string
	description string
}

func (p *problem) write(w http.ResponseWriter) {
	if p.status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "5")
	}
	refuse(w, p.status, p.code, p.description)
}

func (s *Server) unavailable(ctx context.Context, err error) *problem {
	if ctx.Err() == nil {
		s.options.Logger.ErrorContext(ctx, "an app's sign-in could not go on", "error", err)
	}
	return &problem{http.StatusServiceUnavailable, "temporarily_unavailable", "try again in a moment"}
}

func refuse(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// network is what a caller nobody knows is counted by.
func network(r *http.Request) string {
	return "address:" + ratelimit.CallerNetwork(middleware.ClientIPFrom(middleware.WithClientIP(r.Context(), r.RemoteAddr)))
}

// visitor is what a browser is counted by: the account it is signed in with, or
// its network.
func (s *Server) visitor(r *http.Request) string {
	if s.options.Sessions != nil {
		if person, err := s.options.Sessions.Principal(r); err == nil && person.UserID != "" {
			return "account:" + person.UserID
		}
	}
	return network(r)
}

// allow takes one call out of a caller's allowance, or answers that it is used
// up.
func allow(w http.ResponseWriter, limiter *middleware.LoginLimiter, caller string) bool {
	allowed, wait := limiter.Allow(caller)
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)))
	}
	return allowed
}

func tooMany(w http.ResponseWriter) {
	refuse(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many requests: wait and try again")
}

// readBody reads a body of one media type, of no more than maxBody and no
// slower than bodyReadTimeout.
func readBody(w http.ResponseWriter, r *http.Request, mediaType string) ([]byte, *problem) {
	if got, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || got != mediaType {
		return nil, &problem{http.StatusBadRequest, "invalid_request", "send the body as " + mediaType}
	}
	controller := http.NewResponseController(w)
	// A writer that can't keep time is one in a test.
	_ = controller.SetReadDeadline(time.Now().Add(bodyReadTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, &problem{http.StatusRequestEntityTooLarge, "invalid_request", "the body is too large"}
		}
		return nil, &problem{http.StatusBadRequest, "invalid_request", "the body could not be read"}
	}
	_ = controller.SetReadDeadline(time.Time{})
	return body, nil
}

// single returns the parameters of a request, none of which may be there twice:
// which of the two counts would be a guess. resource may, as RFC 8707 has it.
//
// Nor may one hold what isn't text. PostgreSQL refuses to be asked for it, and
// that would read as the database being down.
func single(values url.Values) (map[string]string, *problem) {
	parameters := make(map[string]string, len(values))
	for name, given := range values {
		if !IsText(name) || !IsText(strings.Join(given, "")) {
			return nil, &problem{http.StatusBadRequest, "invalid_request", "a parameter has characters in it that are no text"}
		}
		if len(given) > 1 && name != "resource" {
			return nil, &problem{http.StatusBadRequest, "invalid_request", "a parameter was sent twice"}
		}
		parameters[name] = given[0]
	}
	return parameters, nil
}

// IsText says whether a value is UTF-8 without control characters.
func IsText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

func scopeText(scopes []embed.Scope) string {
	words := make([]string, len(scopes))
	for index, scope := range scopes {
		words[index] = string(scope)
	}
	return strings.Join(words, " ")
}

// offeredOf keeps of scopes what can be allowed at all, in the order offered.
// Reading is always among them: every other scope needs it.
func offeredOf(scopes []embed.Scope) []embed.Scope {
	kept := []embed.Scope{embed.ScopeRead}
	for _, scope := range Offered[1:] {
		if slices.Contains(scopes, scope) {
			kept = append(kept, scope)
		}
	}
	return kept
}
