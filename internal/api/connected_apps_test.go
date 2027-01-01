package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/agentmcp"
	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/mcpoauth"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// An app that takes no key signs in to /mcp. These tests are such an app: they
// go the way Claude and ChatGPT go, from the 401 on.

const (
	flowsURL  = "https://flows.example"
	claudeURL = "https://claude.example/api/mcp/auth_callback"
	verifier  = "a-verifier-of-at-least-forty-three-characters-0"
)

// connectable is a server apps can sign in to, with a clock of its own.
type connectable struct {
	*authenticatedAPI
	t    *testing.T
	keys map[string]string
	db   *gorm.DB
	apps *repository.GORMOAuthStore
	// signedIn is the authorization server itself.
	signedIn *mcpoauth.Server
	ahead    atomic.Int64
	routed   atomic.Pointer[func()]
}

func (server *connectable) now() time.Time {
	return time.Now().Add(time.Duration(server.ahead.Load()))
}

func (server *connectable) later(by time.Duration) { server.ahead.Add(int64(by)) }

func newConnectable(t *testing.T, adjust func(*api.Deps, *mcpoauth.Options), tenants ...string) *connectable {
	t.Helper()
	server := &connectable{t: t}
	server.authenticatedAPI, server.keys = newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		server.db = deps.DB.(*database.DB).DB
		server.apps = repository.NewOAuthStore(server.db).WithClock(server.now)
		deps.Config.Server.PublicURL = flowsURL
		deps.Config.MCP.OAuth = true
		if deps.SignIn == nil {
			deps.SignIn = signin.Fixed(config.AuthOn)
		}
		deps.AppGrants = server.apps
		options := mcpoauth.Options{
			Store: server.apps, SignIn: deps.SignIn, PublicURL: flowsURL, Now: server.now,
			Sessions: middleware.NewSessionGate(middleware.AuthOptions{
				SignIn: deps.SignIn, Sessions: deps.AuthIssuer, Users: deps.AuthStore,
			}),
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		if adjust != nil {
			adjust(deps, &options)
		}
		options.SignIn = deps.SignIn
		deps.Apps = mcpoauth.New(options)
		server.signedIn = deps.Apps
		keys, signIn, apps := deps.AuthStore, deps.SignIn, deps.Apps
		deps.Agents = func(router http.Handler) http.Handler {
			watched := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				router.ServeHTTP(w, r)
				if after := server.routed.Load(); after != nil {
					(*after)()
				}
			})
			return agentmcp.New(agentmcp.Options{API: watched, SignIn: signIn, Keys: keys, Apps: apps, Version: "0.0.0-test"})
		}
	}, tenants...)
	return server
}

func (server *connectable) do(request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	server.handler.ServeHTTP(recorder, request)
	return recorder
}

func (server *connectable) get(address string) *httptest.ResponseRecorder {
	return server.do(httptest.NewRequest(http.MethodGet, address, nil))
}

func (server *connectable) form(path string, values url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return server.do(request)
}

func (server *connectable) register(redirects ...string) string {
	server.t.Helper()
	got := server.registers(map[string]any{
		"client_name": "Claude", "redirect_uris": redirects, "token_endpoint_auth_method": "client_secret_post", "software_id": "whatever",
	})
	if got.Code != http.StatusCreated {
		server.t.Fatalf("register = %d %s", got.Code, got.Body)
	}
	return field(server.t, got, "client_id")
}

func (server *connectable) registers(body any) *httptest.ResponseRecorder {
	return server.registersFrom("192.0.2.1:1234", body)
}

func (server *connectable) registersFrom(address string, body any) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	request := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(string(encoded)))
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = address
	return server.do(request)
}

func field(t *testing.T, got *httptest.ResponseRecorder, name string) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatalf("%d %s: %v", got.Code, got.Body, err)
	}
	text, _ := body[name].(string)
	return text
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func asking(client, redirect string) url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirect}, "state": {"st&te"},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"},
		"resource": {flowsURL + "/mcp"}, "scope": {"workflow:read workflow:write workflow:run"},
	}
}

// ask opens /oauth/authorize and returns the request the consent page is for.
func (server *connectable) ask(values url.Values) string {
	server.t.Helper()
	got := server.get("/oauth/authorize?" + values.Encode())
	to, err := url.Parse(got.Header().Get("Location"))
	if got.Code != http.StatusSeeOther || err != nil || !strings.HasPrefix(to.String(), flowsURL+"/connect-app?") {
		server.t.Fatalf("authorize = %d to %q: %s", got.Code, to, got.Body)
	}
	return to.Query().Get("request")
}

func (server *connectable) answers(cookie *http.Cookie, origin string, body map[string]any) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/request", strings.NewReader(string(encoded)))
	request.Header.Set("Content-Type", "application/json")
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	return server.do(request)
}

// shown is what the page of a request is told.
func (server *connectable) shown(cookie *http.Cookie, request string) map[string]any {
	server.t.Helper()
	page := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/request?request="+request, nil)
	page.AddCookie(cookie)
	got := server.do(page)
	var shown map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &shown); err != nil || got.Code != http.StatusOK {
		server.t.Fatalf("the request = %d %s", got.Code, got.Body)
	}
	return shown
}

// answer is what the page sends when the person it is shown to answers.
func (server *connectable) answer(cookie *http.Cookie, request string, allow bool, scopes ...string) map[string]any {
	server.t.Helper()
	return map[string]any{"request": request, "viewer": server.shown(cookie, request)["viewer"], "allow": allow, "scopes": scopes}
}

// allow says yes and returns the code the app is sent.
func (server *connectable) allow(cookie *http.Cookie, request string, scopes ...string) string {
	server.t.Helper()
	got := server.answers(cookie, flowsURL, server.answer(cookie, request, true, scopes...))
	if got.Code != http.StatusOK {
		server.t.Fatalf("allow = %d %s", got.Code, got.Body)
	}
	to, err := url.Parse(field(server.t, got, "redirectTo"))
	if err != nil || to.Query().Get("code") == "" {
		server.t.Fatalf("allow sends the browser to %q", to)
	}
	if to.Query().Get("state") != "st&te" || to.Query().Get("iss") != flowsURL {
		server.t.Errorf("the answer is without its state or issuer: %s", to)
	}
	return to.Query().Get("code")
}

func trading(client, redirect, code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {client}, "redirect_uri": {redirect}, "code": {code},
		"code_verifier": {verifier}, "resource": {flowsURL + "/mcp"},
	}
}

func renewing(client, refresh string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {refresh}}
}

type held struct{ client, access, refresh, scope string }

func (server *connectable) holds(client string, got *httptest.ResponseRecorder) held {
	server.t.Helper()
	if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" {
		server.t.Fatalf("tokens = %d %v %s", got.Code, got.Header(), got.Body)
	}
	return held{client, field(server.t, got, "access_token"), field(server.t, got, "refresh_token"), field(server.t, got, "scope")}
}

// connect goes the whole way.
func (server *connectable) connect(cookie *http.Cookie, scopes ...string) held {
	server.t.Helper()
	client := server.register(claudeURL)
	code := server.allow(cookie, server.ask(asking(client, claudeURL)), scopes...)
	return server.holds(client, server.form("/oauth/token", trading(client, claudeURL, code)))
}

func (server *connectable) wantInvalid(what string, got *httptest.ResponseRecorder) {
	server.t.Helper()
	if got.Code != http.StatusBadRequest || field(server.t, got, "error") != "invalid_grant" {
		server.t.Errorf("%s = %d %s, want invalid_grant", what, got.Code, got.Body)
	}
}

func (server *connectable) wantOut(what, access string) {
	server.t.Helper()
	if got := ask(server.handler, access, "tools/list", nil); got.Code != http.StatusUnauthorized {
		server.t.Errorf("%s: /mcp = %d, want 401", what, got.Code)
	}
}

func (server *connectable) wantIn(what, access string) {
	server.t.Helper()
	if got := ask(server.handler, access, "tools/list", nil); got.Code != http.StatusOK {
		server.t.Errorf("%s: /mcp = %d %s, want 200", what, got.Code, got.Body)
	}
}

func TestAnAppSignsInAndWorksWithWhatItWasAllowed(t *testing.T) {
	server := newConnectable(t, nil, "acme", "globex")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")

	// It starts without anything, and the refusal says where to go. A forged
	// Host changes none of it.
	refusal := ask(server.handler, "", "tools/list", nil)
	challenge := refusal.Header().Get("WWW-Authenticate")
	if refusal.Code != http.StatusUnauthorized ||
		!strings.Contains(challenge, `resource_metadata="`+flowsURL+`/.well-known/oauth-protected-resource/mcp"`) ||
		!strings.Contains(challenge, `scope="workflow:read workflow:write workflow:run workflow:activate"`) || strings.Contains(challenge, "error=") {
		t.Fatalf("/mcp = %d %q", refusal.Code, challenge)
	}
	for path, want := range map[string]string{
		"/.well-known/oauth-protected-resource":     `"scopes_supported":["workflow:read","workflow:write","workflow:run","workflow:activate"]`,
		"/.well-known/oauth-protected-resource/mcp": `"authorization_servers":["` + flowsURL + `"]`,
		"/.well-known/oauth-authorization-server":   `"authorization_endpoint":"` + flowsURL + `/oauth/authorize"`,
	} {
		request := httptest.NewRequest(http.MethodGet, "http://evil.example"+path, nil)
		request.Header.Set("X-Forwarded-Host", "evil.example")
		got := server.do(request)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), want) || strings.Contains(got.Body.String(), "evil") {
			t.Errorf("%s = %d %s, want %s", path, got.Code, got.Body, want)
		}
		if got.Header().Get("Access-Control-Allow-Origin") != "*" || got.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("%s: headers = %v", path, got.Header())
		}
	}
	about := server.get("/.well-known/oauth-authorization-server").Body.String()
	for _, want := range []string{
		`"code_challenge_methods_supported":["S256"]`, `"token_endpoint_auth_methods_supported":["none"]`,
		`"client_id_metadata_document_supported":true`, `"authorization_response_iss_parameter_supported":true`,
	} {
		if !strings.Contains(about, want) {
			t.Errorf("the issuer's metadata lacks %s: %s", want, about)
		}
	}

	client := server.register(claudeURL)
	request := server.ask(asking(client, claudeURL))

	// The page sees who asks, where the answer goes, and as whom.
	shown := server.shown(owner, request)
	if shown["name"] != "Claude" || shown["host"] != "claude.example" || shown["onThisComputer"] != false ||
		shown["email"] != "owner@acme.example" || shown["workspace"] != "acme" {
		t.Errorf("the page is shown %v", shown)
	}

	code := server.allow(owner, request, "workflow:write", "workflow:run", "workflow:activate")
	tokens := server.holds(client, server.form("/oauth/token", trading(client, claudeURL, code)))
	if tokens.scope != "workflow:read workflow:write workflow:run workflow:activate" {
		t.Errorf("scope = %q", tokens.scope)
	}
	server.wantIn("a new token", tokens.access)
	if got := askAt(server.handler, mcp.HTTPPath+"?tools=all", tokens.access, "tools/list", nil); got.Code != http.StatusForbidden {
		t.Errorf("an app asked for every tool = %d, want 403: it reaches the API through its tools only", got.Code)
	}

	// It is a caller of its own workspace, with its own name on what it does.
	document := workflowDraft(documentReferencing("Daily post"))
	created, failed := use(t, server.handler, tokens.access, "workflow_create", map[string]any{"document": document})
	var answer struct{ Data struct{ ID string } }
	if err := json.Unmarshal([]byte(created), &answer); err != nil || failed || answer.Data.ID == "" {
		t.Fatalf("workflow_create = %s", created)
	}
	if history := server.call(t, http.MethodGet, "/api/v1/workflows/"+answer.Data.ID+"/versions", server.keys["acme"], nil); !strings.Contains(history.Body.String(), `"actorLabel":"Claude"`) {
		t.Errorf("nothing says that the app made the workflow: %s", history.Body)
	}
	if got := server.call(t, http.MethodGet, "/api/v1/workflows/"+answer.Data.ID, server.keys["globex"], nil); got.Code != http.StatusNotFound {
		t.Errorf("another workspace has the app's workflow: %d", got.Code)
	}

	// It keeps what it made when its tokens change, and gets no more than that.
	tokens = server.holds(client, server.form("/oauth/token", renewing(client, tokens.refresh)))
	if got, failed := use(t, server.handler, tokens.access, "workflow_activate", map[string]any{"workflow_id": answer.Data.ID, "confirm": true}); failed {
		t.Errorf("the app can't switch its own workflow on after a refresh: %s", got)
	}
	theirs := server.createWorkflowAs(t, server.keys["acme"], "The owner's")
	if got, failed := use(t, server.handler, tokens.access, "workflow_activate", map[string]any{"workflow_id": theirs, "confirm": true}); !failed {
		t.Errorf("the app switched on a workflow it did not make: %s", got)
	}

	// Its token is for /mcp, and the API knows nothing of it.
	for _, token := range []string{tokens.access, tokens.refresh} {
		for _, path := range []string{"/api/v1/workflows", "/api/v1/auth/me", "/api/v1/oauth/grants"} {
			if got := server.call(t, http.MethodGet, path, token, nil); got.Code != http.StatusUnauthorized {
				t.Errorf("%s with a token of /mcp = %d %s, want 401", path, got.Code, got.Body)
			}
		}
	}
	server.wantOut("a refresh token", tokens.refresh)
}

func TestAnAppMayDoOnlyWhatThePersonTicked(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")

	// It asked for more; nothing ticked leaves reading.
	reader := server.connect(owner)
	if reader.scope != "workflow:read" {
		t.Errorf("scope = %q, want reading alone", reader.scope)
	}
	document := workflowDraft(documentReferencing("Daily post"))
	if got, failed := use(t, server.handler, reader.access, "workflow_create", map[string]any{"document": document}); !failed {
		t.Errorf("a reader made a workflow: %s", got)
	}
	// Asking again on refreshing gets it no further, and doesn't cost it the
	// connection either.
	again := renewing(reader.client, reader.refresh)
	again.Set("scope", "workflow:read workflow:write workflow:run")
	if renewed := server.holds(reader.client, server.form("/oauth/token", again)); renewed.scope != "workflow:read" {
		t.Errorf("scope after a refresh = %q", renewed.scope)
	}
	// Something that isn't on offer isn't to be had.
	client := server.register(claudeURL)
	got := server.answers(owner, flowsURL, server.answer(owner, server.ask(asking(client, claudeURL)), true, "datastore:write"))
	if got.Code != http.StatusUnprocessableEntity {
		t.Errorf("a scope that isn't offered = %d %s", got.Code, got.Body)
	}
}

func TestTheOperatorsAppIsNoOperator(t *testing.T) {
	server := newConnectable(t, nil, repository.OperatorTenantID, "acme")
	operator := signInAs(t, server.authenticatedAPI, repository.OperatorTenantID, "operator@flows.example")
	tokens := server.connect(operator, "workflow:write", "workflow:run", "workflow:activate")
	// No tool goes there, so this asks as one would that did.
	principal, err := server.signedIn.Principal(t.Context(), tokens.access)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/tenants", "/api/v1/tenants/acme", "/api/v1/api-keys", "/api/v1/oauth/grants"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if got := server.do(request.WithContext(auth.WithAdmitted(t.Context(), principal))); got.Code != http.StatusForbidden {
			t.Errorf("the operator's app at %s = %d %s, want 403", path, got.Code, got.Body)
		}
	}
}

func TestAnAppIsSentNowhereItDidNotRegister(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	client := server.register(claudeURL, "http://127.0.0.1/callback", "http://localhost:3000/callback", "http://[::1]/callback?a=1")
	other := server.register("https://other.example/callback")

	for name, test := range map[string]struct {
		change url.Values
		status int
		link   string
	}{
		"an unknown app":                    {url.Values{"client_id": {"app_nobody"}}, 400, ""},
		"no app":                            {url.Values{"client_id": nil}, 400, ""},
		"another address":                   {url.Values{"redirect_uri": {"https://evil.example/"}}, 400, ""},
		"the address and more":              {url.Values{"redirect_uri": {claudeURL + "/x"}}, 400, ""},
		"the address with a query":          {url.Values{"redirect_uri": {claudeURL + "?x=1"}}, 400, ""},
		"the address on another port":       {url.Values{"redirect_uri": {"https://claude.example:444/api/mcp/auth_callback"}}, 400, ""},
		"no address":                        {url.Values{"redirect_uri": nil}, 400, ""},
		"another app's address":             {url.Values{"client_id": {other}}, 400, ""},
		"this computer, another path":       {url.Values{"redirect_uri": {"http://127.0.0.1:9/other"}}, 400, ""},
		"this computer by another name":     {url.Values{"redirect_uri": {"http://127.0.0.2:9/callback"}}, 400, ""},
		"a name that begins like localhost": {url.Values{"redirect_uri": {"http://localhost.evil.example/callback"}}, 400, ""},
		"no PKCE":                           {url.Values{"code_challenge": nil, "code_challenge_method": nil}, 400, "invalid_request"},
		"PKCE in plain":                     {url.Values{"code_challenge_method": {"plain"}}, 400, "invalid_request"},
		"PKCE without its method":           {url.Values{"code_challenge_method": nil}, 400, "invalid_request"},
		"a challenge that is none":          {url.Values{"code_challenge": {"short"}}, 400, "invalid_request"},
		"an implicit grant":                 {url.Values{"response_type": {"token"}}, 400, "unsupported_response_type"},
		"another server's address":          {url.Values{"resource": {"https://other.example/mcp"}}, 400, "invalid_target"},
		"another path of this server":       {url.Values{"resource": {flowsURL + "/api"}}, 400, "invalid_target"},
		"a parameter twice":                 {url.Values{"state": {"a", "b"}}, 400, ""},
		"a state without end":               {url.Values{"state": {strings.Repeat("x", 3000)}}, 400, ""},

		"any port of this computer": {url.Values{"redirect_uri": {"http://127.0.0.1:51234/callback"}}, 303, ""},
		"any port of localhost":     {url.Values{"redirect_uri": {"http://localhost:51234/callback"}}, 303, ""},
		"any port over IPv6":        {url.Values{"redirect_uri": {"http://[::1]:51234/callback?a=1"}}, 303, ""},
		"the address with a slash":  {url.Values{"resource": {"HTTPS://Flows.example:443/mcp/"}}, 303, ""},
		"no resource":               {url.Values{"resource": nil}, 303, ""},
		"scopes nobody knows":       {url.Values{"scope": {"openid offline_access"}}, 303, ""},
	} {
		values := asking(client, claudeURL)
		for key, value := range test.change {
			values[key] = value
		}
		got := server.get("/oauth/authorize?" + values.Encode())
		location := got.Header().Get("Location")
		if got.Code != test.status || (test.status == 303) != strings.HasPrefix(location, flowsURL+"/connect-app?request=") {
			t.Errorf("%s = %d to %q: %s", name, got.Code, location, got.Body)
		}
		if test.status != 400 {
			continue
		}
		if location != "" || strings.Contains(got.Body.String(), "evil") || got.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: headers %v, page %s", name, got.Header(), got.Body)
		}
		if linked := strings.Contains(got.Body.String(), "<a href="); linked != (test.link != "") || !strings.Contains(got.Body.String(), test.link) {
			t.Errorf("%s: the way back is not as it should be: %s", name, got.Body)
		}
	}
}

func TestOnlyAPersonAtThisServersPageLetsAnAppIn(t *testing.T) {
	server := newConnectable(t, func(deps *api.Deps, _ *mcpoauth.Options) {
		deps.Config.Embed.AllowedOrigins = []string{embedOrigin}
	}, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	request := server.ask(asking(client, claudeURL))
	yes := server.answer(owner, request, true, "workflow:write")

	for name, origin := range map[string]string{
		"another site": "https://evil.example", "a sibling host": "https://evil.flows.example", "plain http": "http://flows.example",
		"a page without an origin": "null", "no browser at all": "", "a host page of the embedded editor": embedOrigin,
	} {
		if got := server.answers(owner, origin, yes); got.Code != http.StatusForbidden || got.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s = %d %v, want 403 and no CORS", name, got.Code, got.Header())
		}
	}
	if got := server.answers(nil, flowsURL, yes); got.Code != http.StatusUnauthorized {
		t.Errorf("nobody = %d", got.Code)
	}
	scoped := mintScopedKey(t, server.authenticatedAPI, server.keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	workflowID := server.createWorkflowAs(t, server.keys["acme"], "Embedded")
	embedded := server.callJSON(t, http.MethodPost, "/api/v1/embed-sessions", server.keys["acme"],
		map[string]any{"workflowId": workflowID, "origin": embedOrigin, "scopes": []string{"workflow:read", "workflow:write"}}, http.StatusCreated)["token"].(string)
	for name, header := range map[string][2]string{
		"the workspace's key": {"Authorization", "Bearer " + server.keys["acme"]},
		"a key with scopes":   {"Authorization", "Bearer " + scoped},
		"an embedded editor":  {"X-KilasFlow-Embed", embedded},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			body, _ := json.Marshal(yes)
			try := httptest.NewRequest(method, "/api/v1/oauth/request?request="+request, strings.NewReader(string(body)))
			try.Header.Set("Content-Type", "application/json")
			try.Header.Set("Origin", flowsURL)
			try.Header.Set(header[0], header[1])
			if got := server.do(try); got.Code != http.StatusForbidden {
				t.Errorf("%s: %s = %d %s, want 403", name, method, got.Code, got.Body)
			}
		}
	}
	for _, path := range []string{"/connect-app", "/connect-app/", "/x/../connect-app"} {
		page := server.get(path + "?request=" + request)
		if page.Header().Get("Content-Security-Policy") != "frame-ancestors 'none'" || page.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s can be framed: %v", path, page.Header())
		}
	}

	// All of that used nothing up. A yes is good for one.
	server.allow(owner, request)
	if got := server.answers(owner, flowsURL, yes); got.Code != http.StatusNotFound {
		t.Errorf("a second answer = %d %s", got.Code, got.Body)
	}

	// A no is told to the app.
	got := server.answers(owner, flowsURL, server.answer(owner, server.ask(asking(client, claudeURL)), false))
	to, _ := url.Parse(field(t, got, "redirectTo"))
	if to.Host != "claude.example" || to.Query().Get("error") != "access_denied" || to.Query().Get("state") != "st&te" || to.Query().Get("code") != "" {
		t.Errorf("a no = %d %s", got.Code, got.Body)
	}

	// A request doesn't wait for ever.
	yes = server.answer(owner, server.ask(asking(client, claudeURL)), true)
	server.later(11 * time.Minute)
	if got := server.answers(owner, flowsURL, yes); got.Code != http.StatusNotFound {
		t.Errorf("an old request = %d %s", got.Code, got.Body)
	}
}

// The page can stay open while another tab signs in to another account. What it
// says is then not what an answer would do.
func TestAnAnswerIsThatOfWhomThePageWasShownTo(t *testing.T) {
	server := newConnectable(t, nil, "acme", "globex")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	request, another := server.ask(asking(client, claudeURL)), server.ask(asking(client, claudeURL))
	seen := map[string]bool{}
	for name, other := range map[string]*http.Cookie{
		"a colleague":       signInAs(t, server.authenticatedAPI, "acme", "other@acme.example"),
		"another workspace": signInAs(t, server.authenticatedAPI, "globex", "owner@globex.example"),
	} {
		for _, allow := range []bool{true, false} {
			answer := server.answer(owner, request, allow)
			seen[answer["viewer"].(string)] = true
			if got := server.answers(other, flowsURL, answer); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), `"location":"body.viewer"`) {
				t.Errorf("%s, allow %t = %d %s", name, allow, got.Code, got.Body)
			}
		}
		seen[server.shown(other, request)["viewer"].(string)] = true
	}
	if len(seen) != 3 {
		t.Errorf("three accounts are told apart by %v", seen)
	}
	swapped := server.answer(owner, request, true)
	swapped["request"] = another
	if got := server.answers(owner, flowsURL, swapped); got.Code != http.StatusConflict {
		t.Errorf("the page of another request = %d %s", got.Code, got.Body)
	}
	without := server.answer(owner, request, true)
	delete(without, "viewer")
	if got := server.answers(owner, flowsURL, without); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("an answer that doesn't say = %d %s", got.Code, got.Body)
	}
	server.allow(owner, request)
}

func TestACodeIsGoodOnceForItsOwnApp(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL, "http://localhost/callback")
	other := server.register(claudeURL)
	code := server.allow(owner, server.ask(asking(client, claudeURL)))

	with := func(change url.Values) url.Values {
		values := trading(client, claudeURL, code)
		for key, value := range change {
			values[key] = value
		}
		return values
	}
	server.wantInvalid("another app", server.form("/oauth/token", with(url.Values{"client_id": {other}})))
	server.wantInvalid("another address", server.form("/oauth/token", with(url.Values{"redirect_uri": {"http://localhost/callback"}})))
	server.wantInvalid("another verifier", server.form("/oauth/token", with(url.Values{"code_verifier": {strings.Repeat("x", 43)}})))
	server.wantInvalid("the challenge as the verifier", server.form("/oauth/token", with(url.Values{"code_verifier": {challengeOf(verifier)}})))
	server.wantInvalid("a code nobody made", server.form("/oauth/token", with(url.Values{"code": {code + "x"}})))
	for name, change := range map[string]url.Values{
		"no verifier": {"code_verifier": nil}, "no app": {"client_id": nil},
		"a parameter twice": {"code": {code, code}},
	} {
		if got := server.form("/oauth/token", with(change)); got.Code != http.StatusBadRequest || field(t, got, "error") != "invalid_request" {
			t.Errorf("%s = %d %s", name, got.Code, got.Body)
		}
	}
	if got := server.form("/oauth/token", with(url.Values{"resource": {"https://other.example/mcp"}})); field(t, got, "error") != "invalid_target" {
		t.Errorf("another server = %d %s", got.Code, got.Body)
	}
	if got := server.form("/oauth/token", with(url.Values{"grant_type": {"password"}})); field(t, got, "error") != "unsupported_grant_type" {
		t.Errorf("another grant type = %d %s", got.Code, got.Body)
	}
	if got := server.form("/oauth/token?"+with(nil).Encode(), nil); got.Code != http.StatusBadRequest {
		t.Errorf("a code in the address = %d %s", got.Code, got.Body)
	}

	// None of those used it up. The second use of it takes back what the first
	// one got, even when it comes from somebody without the verifier.
	tokens := server.holds(client, server.form("/oauth/token", with(nil)))
	server.wantIn("the first use", tokens.access)
	server.wantInvalid("a second use", server.form("/oauth/token", with(url.Values{"code_verifier": {strings.Repeat("x", 43)}})))
	server.wantOut("after a second use", tokens.access)
	server.wantInvalid("the refresh token after it", server.form("/oauth/token", renewing(client, tokens.refresh)))

	code = server.allow(owner, server.ask(asking(client, claudeURL)))
	server.later(61 * time.Second)
	server.wantInvalid("an old code", server.form("/oauth/token", trading(client, claudeURL, code)))
}

func TestTwoAtOnceDoNotBothUseACode(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	code := server.allow(owner, server.ask(asking(client, claudeURL)))
	var got atomic.Int32
	var waiting sync.WaitGroup
	for range 8 {
		waiting.Go(func() {
			if server.form("/oauth/token", trading(client, claudeURL, code)).Code == http.StatusOK {
				got.Add(1)
			}
		})
	}
	waiting.Wait()
	if got.Load() > 1 {
		t.Errorf("%d of them got tokens", got.Load())
	}
}

func TestARefreshTokenIsReplacedAndOneUsedBeforeEndsItAll(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	first := server.connect(owner)
	client := first.client
	renew := func(refresh string) *httptest.ResponseRecorder {
		return server.form("/oauth/token", renewing(client, refresh))
	}

	server.wantInvalid("another app's refresh", server.form("/oauth/token", renewing(server.register(claudeURL), first.refresh)))
	server.wantInvalid("an access token", renew(first.access))

	server.later(time.Hour + time.Second)
	server.wantOut("an access token after an hour", first.access)
	second := server.holds(client, renew(first.refresh))
	server.wantIn("the second access token", second.access)

	// The answer got lost, and the app asks again.
	server.later(20 * time.Second)
	retried := server.holds(client, renew(first.refresh))
	server.wantIn("after a retry", retried.access)

	// Much later the replaced one turns up: somebody has a copy.
	third := server.holds(client, renew(retried.refresh))
	server.later(time.Minute)
	server.wantInvalid("a refresh token used before", renew(first.refresh))
	server.wantOut("after that", third.access)
	server.wantInvalid("the newest refresh token after that", renew(third.refresh))

	// The same with a copy that was used within the time for retries: it goes
	// on until the app and the other one have both come back.
	mine := server.connect(owner)
	client = mine.client
	kept := server.holds(client, renew(mine.refresh))
	stolen := server.holds(client, renew(mine.refresh))
	server.later(time.Hour)
	server.holds(client, renew(stolen.refresh))
	server.later(time.Hour)
	server.wantInvalid("the app itself, after its copy was used", renew(kept.refresh))

	// It lasts sixty days from its last use.
	idle := server.connect(owner)
	client = idle.client
	server.later(59 * 24 * time.Hour)
	idle = server.holds(client, renew(idle.refresh))
	server.later(59 * 24 * time.Hour)
	idle = server.holds(client, renew(idle.refresh))
	server.later(61 * 24 * time.Hour)
	server.wantInvalid("a refresh token nobody used for sixty days", renew(idle.refresh))
}

// Whoever has a copy may refresh it any number of times, and use up the
// allowance too: the app that comes back with the token it has is still seen.
func TestAnyRefreshTokenUsedBeforeEndsItAll(t *testing.T) {
	for name, turns := range map[string]int{"a few turns ago": 2, "long forgotten": 9} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) {
				options.Logger = slog.New(slog.NewTextHandler(&log, nil))
			}, "acme")
			owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
			mine, other := server.connect(owner), server.connect(owner)
			copied := mine
			for range turns {
				server.later(time.Minute)
				copied = server.holds(mine.client, server.form("/oauth/token", renewing(mine.client, copied.refresh)))
			}
			if strings.Contains(copied.access, ".") {
				t.Errorf("an access token has the family of its refresh token: %s", copied.access)
			}
			exhaust(t, "the copy", func() *httptest.ResponseRecorder {
				return server.form("/oauth/token", renewing(mine.client, copied.access))
			})

			// None of these is a token of either app that was used.
			family, _, _ := strings.Cut(mine.refresh, ".")
			_, secret, _ := strings.Cut(other.refresh, ".")
			stranger, _, err := auth.MintOAuthRefresh("")
			if err != nil {
				t.Fatal(err)
			}
			for what, token := range map[string]string{
				"a family nobody has": stranger, "a family alone": family, "a family cut short": family[:20] + "." + secret,
				"a family as another token": "kfo1" + family[4:] + "." + secret,
			} {
				server.wantInvalid(what, server.form("/oauth/token", renewing(mine.client, token)))
			}
			server.wantIn("after strangers tried", copied.access)

			server.wantInvalid("the app itself", server.form("/oauth/token", renewing(mine.client, mine.refresh)))
			server.wantOut("the copy after that", copied.access)
			server.wantIn("the other app", other.access)
			if lines := strings.Count(log.String(), "its code or refresh token was used twice"); lines != 1 {
				t.Errorf("the log says so %d times: %s", lines, log.String())
			}
			// It counts like any other call once there is nothing left to end.
			if got := server.form("/oauth/token", renewing(mine.client, mine.refresh)); got.Code != http.StatusTooManyRequests {
				t.Errorf("the same once more = %d %s", got.Code, got.Body)
			}
		})
	}
}

func TestACodeUsedBeforeEndsItAllWithTheAllowanceSpent(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	code := server.allow(owner, server.ask(asking(client, claudeURL)))
	tokens := server.holds(client, server.form("/oauth/token", trading(client, claudeURL, code)))
	exhaust(t, "whoever used the code", func() *httptest.ResponseRecorder {
		return server.form("/oauth/token", renewing(client, tokens.access))
	})
	server.wantInvalid("the code again", server.form("/oauth/token", trading(client, claudeURL, code)))
	server.wantOut("after that", tokens.access)
}

func TestAForgottenRefreshTokenStillSignsTheAppOut(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	first := server.connect(signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example"))
	last := first
	for range 9 {
		last = server.holds(first.client, server.form("/oauth/token", renewing(first.client, last.refresh)))
	}
	if got := server.form("/oauth/revoke", url.Values{"token": {first.refresh}}); got.Code != http.StatusOK {
		t.Errorf("revoke = %d %s", got.Code, got.Body)
	}
	server.wantOut("after it signed itself out", last.access)
}

func TestAnAppSignsItselfOut(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	tokens := server.connect(owner)

	if got := server.form("/oauth/revoke", url.Values{"token": {"kfr1_nothing"}}); got.Code != http.StatusOK {
		t.Errorf("a token there never was = %d %s", got.Code, got.Body)
	}
	other := server.register(claudeURL)
	if got := server.form("/oauth/revoke", url.Values{"token": {tokens.refresh}, "client_id": {other}}); got.Code != http.StatusBadRequest {
		t.Errorf("another app = %d %s", got.Code, got.Body)
	}
	server.wantIn("after another app tried", tokens.access)

	server.form("/oauth/revoke", url.Values{"token": {tokens.access}, "client_id": {tokens.client}})
	server.wantOut("a revoked access token", tokens.access)
	tokens = server.holds(tokens.client, server.form("/oauth/token", renewing(tokens.client, tokens.refresh)))
	server.wantIn("the next one", tokens.access)
	server.form("/oauth/revoke", url.Values{"token": {tokens.refresh}, "client_id": {tokens.client}})
	server.wantOut("after the refresh token was revoked", tokens.access)
}

func TestAnAppIsOutTheMomentItsAccountOrItsWorkspaceIs(t *testing.T) {
	server := newConnectable(t, nil, "acme", "globex")
	acme := repository.TenantScope{ID: "acme"}
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	user, err := server.store.FindUserForLogin(t.Context(), "owner@acme.example")
	if err != nil {
		t.Fatal(err)
	}
	tokens := server.connect(owner)

	if _, err := server.store.SetUserDisabled(t.Context(), acme, user.ID, true); err != nil {
		t.Fatal(err)
	}
	server.wantOut("a disabled account", tokens.access)
	server.wantInvalid("its refresh token", server.form("/oauth/token", renewing(tokens.client, tokens.refresh)))
	if _, err := server.store.SetUserDisabled(t.Context(), acme, user.ID, false); err != nil {
		t.Fatal(err)
	}
	server.wantOut("an account that was enabled again", tokens.access)
	server.wantInvalid("its refresh token after that", server.form("/oauth/token", renewing(tokens.client, tokens.refresh)))
	tokens = server.connect(owner)
	server.wantIn("an app that the enabled account let in", tokens.access)

	// The browser still holds the session it had, and the cache of sessions
	// still takes it for good. What it allows now is for nobody.
	hash, err := auth.HashPassword("another one")
	if err != nil {
		t.Fatal(err)
	}
	client := server.register(claudeURL)
	yes := server.answer(owner, server.ask(asking(client, claudeURL)), true)
	if _, err := server.store.SetUserPassword(t.Context(), acme, user.ID, hash); err != nil {
		t.Fatal(err)
	}
	server.wantOut("a changed password", tokens.access)
	if got := server.answers(owner, flowsURL, yes); got.Code == http.StatusOK {
		to, _ := url.Parse(field(t, got, "redirectTo"))
		server.wantInvalid("a code of an ended session", server.form("/oauth/token", trading(client, claudeURL, to.Query().Get("code"))))
	}

	theirs := signInAs(t, server.authenticatedAPI, "globex", "owner@globex.example")
	tokens = server.connect(theirs)
	purger := repository.NewTenantPurger(server.db)
	globex := repository.TenantScope{ID: "globex"}
	if _, err := purger.LockOut(t.Context(), globex); err != nil {
		t.Fatal(err)
	}
	server.wantOut("a workspace that is being deleted", tokens.access)
}

func TestDisconnectingAnAppEndsACallUnderWay(t *testing.T) {
	server := newConnectable(t, nil, "acme", "globex")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	tokens := server.connect(owner, "workflow:write")

	listed := func(key string) []any {
		return server.callJSON(t, http.MethodGet, "/api/v1/oauth/grants", key, nil, http.StatusOK)["items"].([]any)
	}
	server.wantIn("a connected app", tokens.access)
	items := listed(server.keys["acme"])
	if len(items) != 1 {
		t.Fatalf("connected apps = %v", items)
	}
	app := items[0].(map[string]any)
	if app["name"] != "Claude" || app["host"] != "claude.example" || app["email"] != "owner@acme.example" ||
		app["lastUsedAt"] == nil || !slices.Equal(app["scopes"].([]any), []any{"workflow:read", "workflow:write"}) {
		t.Errorf("the app = %v", app)
	}
	if others := listed(server.keys["globex"]); len(others) != 0 {
		t.Errorf("another workspace lists %v", others)
	}
	path := "/api/v1/oauth/grants/" + app["id"].(string)
	scoped := mintScopedKey(t, server.authenticatedAPI, server.keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	for name, try := range map[string]struct {
		method, path, key string
		want              int
	}{
		"another workspace":           {http.MethodDelete, path, server.keys["globex"], http.StatusNotFound},
		"a key with scopes":           {http.MethodDelete, path, scoped, http.StatusForbidden},
		"a key with scopes, the list": {http.MethodGet, "/api/v1/oauth/grants", scoped, http.StatusForbidden},
		"the app itself":              {http.MethodDelete, path, tokens.access, http.StatusUnauthorized},
	} {
		if got := server.call(t, try.method, try.path, try.key, nil); got.Code != try.want {
			t.Errorf("%s = %d %s, want %d", name, got.Code, got.Body, try.want)
		}
	}

	// context reads several things, one request each.
	var requests atomic.Int32
	disconnect := func() {
		if requests.Add(1) == 1 {
			if got := server.call(t, http.MethodDelete, path, server.keys["acme"], nil); got.Code != http.StatusNoContent {
				t.Errorf("disconnect = %d %s", got.Code, got.Body)
			}
		}
	}
	server.routed.Store(&disconnect)
	got, _ := use(t, server.handler, tokens.access, "context", nil)
	server.routed.Store(nil)
	if requests.Load() != 1 || !strings.Contains(got, "revoked or has expired") {
		t.Errorf("after %d requests: %s", requests.Load(), got)
	}
	server.wantOut("a disconnected app", tokens.access)
	if items := listed(server.keys["acme"]); len(items) != 0 {
		t.Errorf("a disconnected app is still listed: %v", items)
	}
}

// documentsAt serves the documents of every https address there is.
func documentsAt(t *testing.T, serve http.HandlerFunc) (*httptest.Server, *http.Client) {
	t.Helper()
	documents := httptest.NewTLSServer(serve)
	t.Cleanup(documents.Close)
	client := documents.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, documents.Listener.Addr().String())
	}
	return documents, client
}

func TestAnAppIsKnownByItsOwnDocument(t *testing.T) {
	var says atomic.Value
	var reads atomic.Int32
	_, client := documentsAt(t, func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/app.json", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, says.Load().(string))
	})

	server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) { options.Documents = client }, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	const site = "https://app.example"
	address := site + "/app.json"
	says.Store(`{"client_id":"` + address + `","client_name":"Claude Code\u202e","redirect_uris":["http://localhost/callback","custom:/x"]}`)

	redirect := "http://localhost:3118/callback"
	request := server.ask(asking(address, redirect))
	code := server.allow(owner, request, "workflow:run")
	tokens := server.holds(address, server.form("/oauth/token", trading(address, redirect, code)))
	server.wantIn("an app known by a document", tokens.access)
	server.ask(asking(address, redirect))
	if reads.Load() != 1 {
		t.Errorf("the document was read %d times", reads.Load())
	}

	for name, try := range map[string]struct{ path, says string }{
		"a document that names another address": {"/other.json", `{"client_id":"` + address + `","redirect_uris":["http://localhost/callback"]}`},
		"a document that is none":               {"/none.json", `<html>`},
		"a document without an address":         {"/empty.json", `{"client_id":"` + site + `/empty.json"}`},
		"a document without end":                {"/large.json", `{"client_id":"` + site + `/large.json","redirect_uris":["http://localhost/callback"],"x":"` + strings.Repeat("x", 40<<10) + `"}`},
		"a document that moved":                 {"/moved", `{"client_id":"` + site + `/moved","redirect_uris":["http://localhost/callback"]}`},
	} {
		says.Store(try.says)
		if got := server.get("/oauth/authorize?" + asking(site+try.path, redirect).Encode()); got.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", name, got.Code, got.Body)
		}
	}

	// A document has no port but the usual one, or a stranger could have the
	// server try them all.
	before := reads.Load()
	for _, port := range []string{":8443", ":80", ":22"} {
		address := site + port + "/app.json"
		says.Store(`{"client_id":"` + address + `","redirect_uris":["http://localhost/callback"]}`)
		if got := server.get("/oauth/authorize?" + asking(address, redirect).Encode()); got.Code != http.StatusBadRequest {
			t.Errorf("a document at %s = %d %s", address, got.Code, got.Body)
		}
	}
	if reads.Load() != before {
		t.Errorf("%d documents at other ports were read", reads.Load()-before)
	}
	address = site + ":443/app.json"
	says.Store(`{"client_id":"` + address + `","redirect_uris":["http://localhost/callback"]}`)
	server.ask(asking(address, redirect))
}

func TestADocumentIsNeverReadFromAPrivateNetwork(t *testing.T) {
	var reads atomic.Int32
	inside := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reads.Add(1) }))
	t.Cleanup(inside.Close)
	port := inside.URL[strings.LastIndex(inside.URL, ":"):]
	server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) {
		// What its workflows may reach makes no difference.
		options.HTTPPolicy.AllowPrivateNetworks = true
		options.HTTPPolicy.AllowedPrivateEndpoints = []string{"127.0.0.1" + port}
	}, "acme")
	for _, address := range []string{
		inside.URL + "/app.json", "https://localhost" + port + "/app.json", "https://[::1]" + port + "/app.json",
		"https://localhost/app.json", "https://127.0.0.1/app.json", "https://[::1]/app.json", "https://169.254.169.254/latest/meta-data", "https://10.0.0.1/app.json", "https://127.0.0.1" + port,
		"https://user@127.0.0.1" + port + "/app.json", "https://claude.example/../app.json",
	} {
		if got := server.get("/oauth/authorize?" + asking(address, "http://localhost/callback").Encode()); got.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", address, got.Code, got.Body)
		}
	}
	if reads.Load() != 0 {
		t.Errorf("%d requests reached the private network", reads.Load())
	}
}

func TestAServerThatReachesOnlyListedHostsHasAppsRegister(t *testing.T) {
	server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) {
		options.HTTPPolicy.AllowedHosts = []string{"api.example"}
	}, "acme")
	if about := server.get("/.well-known/oauth-authorization-server").Body.String(); !strings.Contains(about, `"client_id_metadata_document_supported":false`) {
		t.Errorf("metadata = %s", about)
	}
	if got := server.get("/oauth/authorize?" + asking("https://api.example/app.json", "http://localhost/callback").Encode()); got.Code != http.StatusBadRequest {
		t.Errorf("a document = %d", got.Code)
	}
}

func TestWhatAnAppRegistersIsBounded(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	from, many := 0, make([]string, 21)
	for index := range many {
		many[index] = fmt.Sprintf("https://claude.example/%d", index)
	}
	for name, redirects := range map[string][]string{
		"none": {}, "too many": many, "a scheme of its own": {"cursor://callback"}, "http elsewhere": {"http://claude.example/callback"},
		"a fragment": {claudeURL + "#x"}, "an empty fragment": {claudeURL + "#"}, "a user": {"https://claude.example@evil.example/"},
		"a wildcard": {"https://*.example/callback"}, "a script": {"javascript:alert(1)"}, "no host": {"https:///callback"},
		"a dot that only looks like one": {"https://claude.example%E3%80%82evil.example/"}, "letters turned around": {"https://claude.example%E2%80%AE/"},
		"a backslash": {`https://evil.example\@claude.example/`}, "a line break": {"https://claude.example/\r\nx"},
		"a relative one": {"/callback"}, "one that is long": {"https://claude.example/" + strings.Repeat("x", 1100)},
		"a user name without a name": {"https://@claude.example/"}, "a host with a comma": {"https://claude.example,evil.example/"},
		"a host with a semicolon": {"https://claude.example;evil.example/"}, "a host without its port": {"https://claude.example:/"},
		"a host longer than a name can be": {"https://" + strings.Repeat("a.", 126) + "ab/"}, "a host with a long part": {"https://" + strings.Repeat("a", 64) + ".example/"},
		"a port that is a word": {"https://claude.example:https/"}, "an IPv6 address with a zone": {"https://[fe80::1%25eth0]/"},
	} {
		// Each from an address of its own, or the allowance would answer.
		from++
		got := server.registersFrom(fmt.Sprintf("198.51.100.%d:1", from), map[string]any{"client_name": "x", "redirect_uris": redirects})
		if got.Code != http.StatusBadRequest || field(t, got, "error") != "invalid_redirect_uri" {
			t.Errorf("%s = %d %s", name, got.Code, got.Body)
		}
	}
	if got := server.registers(map[string]any{"client_name": strings.Repeat("x", 70<<10), "redirect_uris": []string{claudeURL}}); got.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a large body = %d %s", got.Code, got.Body)
	}
	got := server.registers(map[string]any{"client_name": "  Cl\u202eau\nde\u200b " + strings.Repeat("y", 300), "redirect_uris": []string{claudeURL}})
	if name := field(t, got, "client_name"); !strings.HasPrefix(name, "Clau de yyy") || len(name) > 100 {
		t.Errorf("name = %q", name)
	}
	if got := server.registers(map[string]any{"redirect_uris": []string{claudeURL}}); field(t, got, "client_name") != "claude.example" {
		t.Errorf("an app without a name = %s", got.Body)
	}
	// 253 characters and a port, where PostgreSQL keeps 255 of a name.
	long := strings.Repeat("a.", 126) + "a"
	if got := server.registers(map[string]any{"redirect_uris": []string{"https://" + long + ":65535/callback"}}); field(t, got, "client_name") != long[:100] {
		t.Errorf("an app without a name at a long address = %s", got.Body)
	}
}

func TestAStrangerCannotAskWithoutEnd(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	client := server.register(claudeURL)
	for name, try := range map[string]func(*http.Request) *http.Request{
		"/oauth/register": func(r *http.Request) *http.Request { r.Header.Set("Content-Type", "application/json"); return r },
		"/oauth/authorize?" + asking(client, claudeURL).Encode(): func(r *http.Request) *http.Request { r.Method = http.MethodGet; return r },
		"/oauth/token": func(r *http.Request) *http.Request {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return r
		},
	} {
		var last *httptest.ResponseRecorder
		for range 400 {
			if last = server.do(try(httptest.NewRequest(http.MethodPost, name, strings.NewReader("{}")))); last.Code == http.StatusTooManyRequests {
				break
			}
		}
		if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
			t.Errorf("%s never says to wait: %d", name, last.Code)
		}
		// Somebody else is not held up by it.
		request := try(httptest.NewRequest(http.MethodPost, name, strings.NewReader("{}")))
		request.RemoteAddr = "203.0.113.9:1"
		if got := server.do(request); got.Code == http.StatusTooManyRequests {
			t.Errorf("%s holds up another address", name)
		}
	}
}

func TestABrowserClientMayAskFromItsOwnPage(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	for _, path := range []string{"/oauth/token", "/oauth/register", "/.well-known/oauth-protected-resource/mcp"} {
		request := httptest.NewRequest(http.MethodOptions, path, nil)
		request.Header.Set("Origin", "http://localhost:6274")
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)
		got := server.do(request)
		if got.Code != http.StatusNoContent || got.Header().Get("Access-Control-Allow-Origin") != "*" || got.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("%s = %d %v", path, got.Code, got.Header())
		}
	}
	// The page a person decides on is no such client's business.
	if got := server.get("/oauth/authorize"); got.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("authorize = %v", got.Header())
	}
}

func TestWithoutTheSettingThereIsNoAppSignIn(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, answersAgents, "acme")
	for _, try := range [][2]string{
		{http.MethodGet, "/.well-known/oauth-protected-resource"}, {http.MethodGet, "/.well-known/oauth-protected-resource/mcp"},
		{http.MethodGet, "/.well-known/oauth-authorization-server"}, {http.MethodGet, "/.well-known/openid-configuration"},
		{http.MethodGet, "/oauth/authorize"}, {http.MethodPost, "/oauth/token"}, {http.MethodPost, "/oauth/register"}, {http.MethodPost, "/oauth/revoke"},
	} {
		if got := server.call(t, try[0], try[1], "", nil); got.Code != http.StatusNotFound || !strings.Contains(got.Header().Get("Content-Type"), "problem+json") {
			t.Errorf("%s %s = %d %s", try[0], try[1], got.Code, got.Header())
		}
	}
	if got := server.call(t, http.MethodGet, "/api/v1/oauth/request?request=x", keys["acme"], nil); got.Code != http.StatusNotFound {
		t.Errorf("a request = %d %s", got.Code, got.Body)
	}
	if got := ask(server.handler, "", "tools/list", nil); got.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("/mcp is open to other sites: %v", got.Header())
	}
	if got := ask(server.handler, "", "tools/list", nil); got.Header().Get("WWW-Authenticate") != `Bearer realm="kilasflow"` {
		t.Errorf("the challenge changed: %q", got.Header().Get("WWW-Authenticate"))
	}
	if got := ask(server.handler, "kfo1_anything", "tools/list", nil); got.Code != http.StatusUnauthorized {
		t.Errorf("a token = %d", got.Code)
	}
}

func TestAServerThatAsksNobodyToSignInTakesNoApp(t *testing.T) {
	server := newConnectable(t, func(deps *api.Deps, _ *mcpoauth.Options) { deps.SignIn = signin.Fixed(config.AuthOff) }, "acme")
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/oauth/authorize?client_id=x"} {
		if got := server.get(path); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "owner account") {
			t.Errorf("%s = %d %s", path, got.Code, got.Body)
		}
	}
	if got := server.registers(map[string]any{"redirect_uris": []string{claudeURL}}); got.Code != http.StatusForbidden {
		t.Errorf("register = %d %s", got.Code, got.Body)
	}
	if got := server.answers(nil, flowsURL, map[string]any{"request": "x", "viewer": "x", "allow": true}); got.Code != http.StatusForbidden {
		t.Errorf("an answer from nobody = %d %s", got.Code, got.Body)
	}
}

func TestNoSecretOfAnAppIsStored(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	request := server.ask(asking(client, claudeURL))
	waiting := server.ask(asking(client, claudeURL))
	code := server.allow(owner, request)
	tokens := server.holds(client, server.form("/oauth/token", trading(client, claudeURL, code)))
	var dump strings.Builder
	for _, table := range []string{"oauth_clients", "oauth_requests", "oauth_grants", "oauth_tokens"} {
		var rows []map[string]any
		if err := server.db.WithContext(context.Background()).Table(table).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			t.Errorf("%s is empty", table)
		}
		fmt.Fprint(&dump, rows)
	}
	for name, secret := range map[string]string{"code": code, "access token": tokens.access, "refresh token": tokens.refresh, "request": waiting} {
		if strings.Contains(dump.String(), secret) || strings.Contains(dump.String(), secret[5:]) {
			t.Errorf("the %s is in the database", name)
		}
	}
}
