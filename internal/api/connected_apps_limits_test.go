package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/mcpoauth"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// What strangers can and can't do to the sign-in for apps, and to the people and
// apps that use it.

const elsewhere = "203.0.113.9:1"

func (server *connectable) formFrom(address, path string, values url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.RemoteAddr = address
	return server.do(request)
}

// exhaust repeats a request until it is told to wait.
func exhaust(t *testing.T, what string, try func() *httptest.ResponseRecorder) {
	t.Helper()
	for range 1000 {
		if got := try(); got.Code == http.StatusTooManyRequests {
			if got.Header().Get("Retry-After") == "" {
				t.Errorf("%s: a 429 without Retry-After", what)
			}
			return
		}
	}
	t.Fatalf("%s is never told to wait", what)
}

// Behind a proxy a stranger and an app have one address.
func TestAnAppIsNotHeldUpByStrangersAtItsAddress(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	first, second := server.connect(owner), server.connect(owner)
	client := server.register(claudeURL)
	code := server.allow(owner, server.ask(asking(client, claudeURL)))

	exhaust(t, "a stranger with refresh tokens", func() *httptest.ResponseRecorder {
		return server.form("/oauth/token", renewing(first.client, "kfr1_guess"))
	})
	for name, try := range map[string]func() *httptest.ResponseRecorder{
		"a code":   func() *httptest.ResponseRecorder { return server.form("/oauth/token", trading(client, claudeURL, "x")) },
		"nothing":  func() *httptest.ResponseRecorder { return server.form("/oauth/token", nil) },
		"a revoke": func() *httptest.ResponseRecorder { return server.form("/oauth/revoke", url.Values{"token": {"x"}}) },
	} {
		if got := try(); got.Code != http.StatusTooManyRequests {
			t.Errorf("a stranger with %s instead = %d", name, got.Code)
		}
	}

	server.holds(client, server.form("/oauth/token", trading(client, claudeURL, code)))
	first = server.holds(first.client, server.form("/oauth/token", renewing(first.client, first.refresh)))
	if got := server.form("/oauth/revoke", url.Values{"token": {first.access}}); got.Code != http.StatusOK {
		t.Errorf("signing out = %d %s", got.Code, got.Body)
	}

	// An app that asks without end is told to wait, wherever it asks from, and
	// holds up no other.
	refreshes := 0
	exhaust(t, "one app", func() *httptest.ResponseRecorder {
		got := server.formFrom(fmt.Sprintf("198.51.100.%d:1", refreshes%250), "/oauth/token", renewing(first.client, first.refresh))
		if got.Code == http.StatusOK {
			refreshes++
			first.refresh = field(t, got, "refresh_token")
		}
		return got
	})
	if refreshes < 20 {
		t.Errorf("an app got %d refreshes in a minute", refreshes)
	}
	server.holds(second.client, server.form("/oauth/token", renewing(second.client, second.refresh)))
}

func TestASignedInPersonIsCountedByTheirAccount(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	other := signInAs(t, server.authenticatedAPI, "acme", "other@acme.example")
	client := server.register(claudeURL)
	open := func(cookie *http.Cookie, address string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+asking(client, claudeURL).Encode(), nil)
		request.RemoteAddr = address
		if cookie != nil {
			request.AddCookie(cookie)
		}
		return server.do(request)
	}
	exhaust(t, "a stranger", func() *httptest.ResponseRecorder { return open(nil, elsewhere) })
	forged := *owner
	forged.Value += "x"
	if got := open(&forged, elsewhere); got.Code != http.StatusTooManyRequests {
		t.Errorf("a session that is none, at the stranger's address = %d", got.Code)
	}
	if got := open(owner, elsewhere); got.Code != http.StatusSeeOther {
		t.Errorf("a signed-in person at the stranger's address = %d %s", got.Code, got.Body)
	}
	exhaust(t, "one account", func() *httptest.ResponseRecorder { return open(owner, elsewhere) })
	if got := open(owner, "198.51.100.1:1"); got.Code != http.StatusTooManyRequests {
		t.Errorf("the same account from another address = %d", got.Code)
	}
	if got := open(other, elsewhere); got.Code != http.StatusSeeOther {
		t.Errorf("another account = %d %s", got.Code, got.Body)
	}
}

func TestTheAddressesOfOneNetworkCountTogether(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	next := 0
	exhaust(t, "one network", func() *httptest.ResponseRecorder {
		next++
		return server.registersFrom(fmt.Sprintf("[2001:db8:1:2::%x]:1", next), map[string]any{})
	})
	if got := server.registersFrom("[2001:db8:1:3::1]:1", map[string]any{}); got.Code == http.StatusTooManyRequests {
		t.Error("another network is held up")
	}
}

func TestAFloodOfAddressesDoesNotCloseTheDoor(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	for index := range 10_100 {
		if got := server.formFrom(fmt.Sprintf("10.%d.%d.1:1", index/250, index%250), "/oauth/token", nil); got.Code != http.StatusBadRequest {
			t.Fatalf("address %d = %d %s", index, got.Code, got.Body)
		}
	}
}

func TestAWorkspaceCanConnectOnlySoManyApps(t *testing.T) {
	server := newConnectable(t, nil, "acme", "globex")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	theirs := signInAs(t, server.authenticatedAPI, "globex", "owner@globex.example")
	tokens := server.connect(owner)
	// 199 more, copied from the first.
	if err := server.db.Exec(`WITH RECURSIVE more(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM more WHERE n < 199)
		INSERT INTO oauth_grants SELECT id || n, tenant_id, user_id, user_version, client_id, client_name, redirect_uri, resource, scopes,
		code_hash || n, challenge, code_expires_at, code_used_at, family_hash || n, generation, rotated_at, created_at, last_used_at, expires_at, revoked_at
		FROM oauth_grants, more`).Error; err != nil {
		t.Fatal(err)
	}
	client := server.register(claudeURL)
	request := server.ask(asking(client, claudeURL))
	yes := server.answer(owner, request, true)
	if got := server.answers(owner, flowsURL, yes); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "disconnect one in Settings first") {
		t.Errorf("one app too many = %d %s", got.Code, got.Body)
	}
	// Another workspace has room, and so has this one after it disconnected one.
	server.connect(theirs)
	items := server.callJSON(t, http.MethodGet, "/api/v1/oauth/grants", server.keys["acme"], nil, http.StatusOK)["items"].([]any)
	if len(items) != 200 {
		t.Fatalf("%d apps are listed", len(items))
	}
	server.form("/oauth/revoke", url.Values{"token": {tokens.refresh}})
	server.allow(owner, request)
}

func TestWhatIsNoTextIsRefusedBeforeTheDatabaseSeesIt(t *testing.T) {
	var log bytes.Buffer
	server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) {
		options.Logger = slog.New(slog.NewTextHandler(&log, nil))
	}, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	for _, bad := range []string{"a\x00b", "a\xffb", "a\nb", "a\x7fb", "a\u0085b"} {
		for _, name := range []string{"client_id", "state", "redirect_uri", "scope", "resource", "whatever", bad} {
			values := asking(client, claudeURL)
			values.Set(name, bad)
			if got := server.get("/oauth/authorize?" + values.Encode()); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "no text") {
				t.Errorf("authorize with %s=%q = %d %s", name, bad, got.Code, got.Body)
			}
		}
		for path, values := range map[string]url.Values{
			"/oauth/token":   {"grant_type": {"refresh_token"}, "client_id": {bad}, "refresh_token": {"x"}},
			"/oauth/token?":  {"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {bad}},
			"/oauth/token?a": {"resource": {flowsURL + "/mcp", bad}},
			"/oauth/revoke":  {"token": {"x"}, "client_id": {bad}},
		} {
			if got := server.form(path, values); got.Code != http.StatusBadRequest || field(t, got, "error") != "invalid_request" {
				t.Errorf("%s %q = %d %s", path, values, got.Code, got.Body)
			}
		}
		path := "/api/v1/oauth/grants/" + url.PathEscape(bad)
		request := httptest.NewRequest(http.MethodDelete, path, nil)
		request.AddCookie(owner)
		if got := server.do(request); got.Code != http.StatusNotFound {
			t.Errorf("DELETE %s = %d %s", path, got.Code, got.Body)
		}
	}
	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("strangers write errors to the log: %s", log.String())
	}
}

func TestAnAppWithoutItsRegistrationIsToldToRegisterAgain(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	tokens := server.connect(owner)
	server.wantInvalid("a refresh token nobody made", server.form("/oauth/token", renewing(tokens.client, "kfr1_x")))

	// An app that is connected keeps its registration, however old that is.
	for range 5 {
		server.later(59 * 24 * time.Hour)
		tokens = server.holds(tokens.client, server.form("/oauth/token", renewing(tokens.client, tokens.refresh)))
		if _, err := server.apps.Prune(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.apps.GetClient(t.Context(), tokens.client); err != nil {
		t.Errorf("the registration of a connected app = %v", err)
	}

	server.later(61 * 24 * time.Hour)
	if _, err := server.apps.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	for name, values := range map[string]url.Values{
		"its refresh token": renewing(tokens.client, tokens.refresh), "a code": trading(tokens.client, claudeURL, "kfc1_x"),
	} {
		if got := server.form("/oauth/token", values); got.Code != http.StatusUnauthorized || field(t, got, "error") != "invalid_client" {
			t.Errorf("%s = %d %s, want invalid_client", name, got.Code, got.Body)
		}
	}
}

func TestADocumentThatCannotBeReadNowMayBeReadLater(t *testing.T) {
	var mutex sync.Mutex
	arrived, release := make(chan string, 8), make(chan struct{})
	status := http.StatusOK
	documents, client := documentsAt(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/slow") {
			arrived <- r.URL.Path
			<-release
		}
		mutex.Lock()
		defer mutex.Unlock()
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"client_id":"https://%s%s","client_name":"An app","redirect_uris":["http://localhost/callback"]}`, r.Host, r.URL.Path)
	})
	server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) { options.Documents = client }, "acme")
	openAt := func(address string) *httptest.ResponseRecorder {
		return server.get("/oauth/authorize?" + asking(address, "http://localhost/callback").Encode())
	}
	open := func(path string) *httptest.ResponseRecorder { return openAt("https://app.example" + path) }
	wantLater := func(what string, got *httptest.ResponseRecorder) {
		t.Helper()
		if got.Code != http.StatusServiceUnavailable || got.Header().Get("Retry-After") == "" || !strings.Contains(got.Body.String(), "Reload this page") {
			t.Errorf("%s = %d %s", what, got.Code, got.Body)
		}
	}

	for _, code := range []int{http.StatusInternalServerError, http.StatusTooManyRequests} {
		mutex.Lock()
		status = code
		mutex.Unlock()
		wantLater(http.StatusText(code), open("/app.json"))
	}
	mutex.Lock()
	status = http.StatusNotFound
	mutex.Unlock()
	if got := open("/app.json"); got.Code != http.StatusBadRequest {
		t.Errorf("a document that isn't there = %d", got.Code)
	}
	mutex.Lock()
	status = http.StatusOK
	mutex.Unlock()
	if got := open("/app.json"); got.Code != http.StatusSeeOther {
		t.Errorf("the same document a moment later = %d %s", got.Code, got.Body)
	}

	// A site that is slow gets two readers, whatever else is asked of it, by
	// whichever of its names.
	var waiting sync.WaitGroup
	for index := range 2 {
		waiting.Go(func() {
			if got := openAt(fmt.Sprintf("https://host%d.app.example/slow", index)); got.Code != http.StatusSeeOther {
				t.Errorf("a slow document = %d %s", got.Code, got.Body)
			}
		})
		<-arrived
	}
	wantLater("a third from the slow site", open("/third.json"))
	wantLater("one from another host of it", openAt("https://host3.APP.example:443/third.json"))
	if got := openAt("https://another.example/app.json"); got.Code != http.StatusSeeOther {
		t.Errorf("another site meanwhile = %d %s", got.Code, got.Body)
	}
	close(release)
	waiting.Wait()
	if got := open("/third.json"); got.Code != http.StatusSeeOther {
		t.Errorf("the third after that = %d %s", got.Code, got.Body)
	}

	documents.Close()
	wantLater("a host that is down", open("/later.json"))
}

func TestANameHasNothingInItThatMisleads(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	index := 0
	for said, want := range map[string]string{
		"Claude":                           "Claude",
		"Visual Studio Code (Insiders)":    "Visual Studio Code (Insiders)",
		"R&D_bot 2.0 + Friends' tool-kit":  "R&D_bot 2.0 + Friends' tool-kit",
		"Asisten Ayu, v2":                  "Asisten Ayu v2",
		"クロード":                             "クロード",
		"Nguyễn":                           "Nguyễn",
		"Claude” to KilasFlow? Checked: “": "Claude to KilasFlow Checked",
		"Claude ✓ <b>verified</b>":         "Claude b verified b",
		"a" + strings.Repeat("\u0301", 40): "a\u0301\u0301",
		"\u0301\u0301Claude":               "Claude",
		"C\u20ddlaude नमस्ते":              "C laude नमस्ते",
		"Cl\u202eaude\u200b":               "Claude",
		"\u3164\u3164":                     "claude.example",
		"\u115f\uffa0\u2800":               "claude.example",
		"\u034f\ufe0f":                     "claude.example",
		"...(  )":                          "claude.example",
		"\u3164Claude\u3164":               "Claude",
	} {
		index++
		got := server.registersFrom(fmt.Sprintf("198.51.100.%d:1", index), map[string]any{"client_name": said, "redirect_uris": []string{claudeURL}})
		if name := field(t, got, "client_name"); name != want {
			t.Errorf("%q becomes %q, want %q", said, name, want)
		}
	}
	for address, want := range map[string]string{
		"https://CIAUDE.ai/cb": "ciaude.ai", "https://xn--clude-3qa.ai/cb": "xn--clude-3qa.ai", "https://[2001:DB8::1]:8443/cb": "[2001:db8::1]:8443",
	} {
		if got := mcpoauth.HostOf(address); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestOneUnusableAddressDoesNotSpoilTheOthers(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	got := server.registers(map[string]any{"client_name": "Editor", "redirect_uris": []string{"editor://callback", claudeURL}})
	var answer struct {
		ClientID     string   `json:"client_id"`
		RedirectURIs []string `json:"redirect_uris"`
		LeftOut      []struct {
			Address string `json:"redirect_uri"`
			Reason  string `json:"reason"`
		} `json:"redirect_uris_left_out"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil || got.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", got.Code, got.Body)
	}
	if len(answer.RedirectURIs) != 1 || answer.RedirectURIs[0] != claudeURL ||
		len(answer.LeftOut) != 1 || answer.LeftOut[0].Address != "editor://callback" || answer.LeftOut[0].Reason == "" {
		t.Errorf("the answer is %s", got.Body)
	}
	server.ask(asking(answer.ClientID, claudeURL))
	if got := server.get("/oauth/authorize?" + asking(answer.ClientID, "editor://callback").Encode()); got.Code != http.StatusBadRequest {
		t.Errorf("the address that was left out = %d", got.Code)
	}
}

func TestATokenRequestMayLeaveOutTheAddress(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	client := server.register(claudeURL)
	values := trading(client, claudeURL, server.allow(owner, server.ask(asking(client, claudeURL))))
	values.Set("redirect_uri", "https://claude.example/other")
	server.wantInvalid("another address", server.form("/oauth/token", values))
	values.Del("redirect_uri")
	server.wantIn("without the address", server.holds(client, server.form("/oauth/token", values)).access)
}

func TestAnAppInABrowserMayCallTheServer(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	tokens := server.connect(owner)

	request := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	request.Header.Set("Origin", "http://localhost:6274")
	request.Header.Set("Access-Control-Request-Method", http.MethodPost)
	got := server.do(request)
	allowed := strings.ToLower(got.Header().Get("Access-Control-Allow-Headers"))
	for _, want := range []string{"authorization", "content-type", "accept", "mcp-protocol-version", "mcp-session-id", "last-event-id"} {
		if !strings.Contains(allowed, want) {
			t.Errorf("%s may not be sent: %q", want, allowed)
		}
	}
	if got.Code != http.StatusNoContent || !strings.Contains(got.Header().Get("Access-Control-Allow-Methods"), http.MethodPost) {
		t.Errorf("the preflight = %d %v", got.Code, got.Header())
	}
	// Refused and answered alike, or the page could read neither.
	for name, token := range map[string]string{"nobody": "", "an app": tokens.access} {
		header := ask(server.handler, token, "tools/list", nil).Header()
		if header.Get("Access-Control-Allow-Origin") != "*" || header.Get("Access-Control-Allow-Credentials") != "" ||
			!strings.Contains(header.Get("Access-Control-Expose-Headers"), "WWW-Authenticate") {
			t.Errorf("%s: %v", name, header)
		}
	}
	// A person's own cookie opens nothing there.
	request = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(owner)
	if got := server.do(request); got.Code != http.StatusUnauthorized {
		t.Errorf("a cookie at /mcp = %d %s", got.Code, got.Body)
	}
}

func TestAnAppOfBeforeCanBeDisconnectedWhileTheSignInIsOff(t *testing.T) {
	server := newConnectable(t, nil, "acme")
	owner := signInAs(t, server.authenticatedAPI, "acme", "owner@acme.example")
	tokens := server.connect(owner)

	off, _ := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		answersAgents(deps)
		deps.AuthStore, deps.AppGrants = server.store, repository.NewOAuthStore(server.db)
	})
	if got := ask(off.handler, tokens.access, "tools/list", nil); got.Code != http.StatusUnauthorized {
		t.Errorf("/mcp with the sign-in off = %d", got.Code)
	}
	items := off.callJSON(t, http.MethodGet, "/api/v1/oauth/grants", server.keys["acme"], nil, http.StatusOK)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("connected apps = %v", items)
	}
	path := "/api/v1/oauth/grants/" + items[0].(map[string]any)["id"].(string)
	if got := off.call(t, http.MethodDelete, path, server.keys["acme"], nil); got.Code != http.StatusNoContent {
		t.Errorf("disconnect = %d %s", got.Code, got.Body)
	}
	server.wantOut("turned on again", tokens.access)
}

func TestTheIssuerIsWrittenAsClientsWriteIt(t *testing.T) {
	server := newConnectable(t, func(_ *api.Deps, options *mcpoauth.Options) { options.PublicURL = " https://Flows.Example:443/ " }, "acme")
	if got := server.get("/.well-known/oauth-authorization-server"); field(t, got, "issuer") != flowsURL {
		t.Errorf("the issuer = %s", got.Body)
	}
}

// Whoever is refused before their body was read must not keep the connection by
// never sending it.
func TestABodyThatNeverComesDoesNotHoldTheConnection(t *testing.T) {
	t.Parallel()
	server := newConnectable(t, nil, "acme")
	listening := httptest.NewServer(server.handler)
	defer listening.Close()
	var waiting sync.WaitGroup
	for name, head := range map[string]string{
		"/mcp without a key":      "POST /mcp HTTP/1.1\r\nContent-Type: application/json\r\n",
		"an address there is not": "POST /oauth/nothing HTTP/1.1\r\n",
		"another media type":      "POST /oauth/token HTTP/1.1\r\nContent-Type: text/plain\r\n",
		"another method":          "GET /oauth/register HTTP/1.1\r\n",
	} {
		waiting.Go(func() {
			connection, err := net.Dial("tcp", listening.Listener.Addr().String())
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = connection.Close() }()
			_, _ = io.WriteString(connection, head+"Host: x\r\nContent-Length: 100\r\n\r\n{")
			_ = connection.SetReadDeadline(time.Now().Add(9 * time.Second))
			if _, err := io.Copy(io.Discard, connection); errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("%s: the connection is still open", name)
			}
		})
	}
	waiting.Wait()
}
