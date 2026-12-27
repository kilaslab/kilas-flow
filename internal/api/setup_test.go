package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

const ownerPassword = "correct horse battery"

// ownerlessServer is a server that listens on loopback and has no owner. A
// state of "open" is one that was in use before it could have one.
type ownerlessServer struct {
	*httptest.Server
	store *repository.GORMAuthStore
	db    *database.DB
	code  string
}

func newOwnerlessServer(t *testing.T, state repository.SignInState, mode config.AuthMode, adjust func(*config.Config)) *ownerlessServer {
	t.Helper()
	server := &ownerlessServer{}
	built, _ := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		server.store = deps.AuthStore.(*repository.GORMAuthStore)
		server.db = deps.DB.(*database.DB)
		if _, err := server.store.EnsureTenant(t.Context(), "acme", "acme"); err != nil {
			t.Fatal(err)
		}
		if state == repository.SignInOpen {
			if err := server.db.Exec("UPDATE installations SET sign_in = 'open'").Error; err != nil {
				t.Fatal(err)
			}
		}
		code, err := signin.NewCode()
		if err != nil {
			t.Fatal(err)
		}
		if server.code, err = server.store.EnsureSetupCode(t.Context(), code); err != nil {
			t.Fatal(err)
		}
		deps.Config.Auth.Enabled = mode
		if adjust != nil {
			adjust(&deps.Config)
		}
		gate := signin.New(mode, server.store)
		deps.SignIn, deps.Owners = gate, server.store
		deps.Tenants = handlers.NewSignInTenants(gate)
	})
	server.Server = httptest.NewServer(built.handler)
	t.Cleanup(server.Close)
	return server
}

// visitor is one browser: it keeps its cookies.
type visitor struct {
	client  *http.Client
	server  *ownerlessServer
	headers map[string]string
}

func (server *ownerlessServer) visit(t *testing.T, headers map[string]string) *visitor {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &visitor{client: &http.Client{Jar: jar}, server: server, headers: headers}
}

// fromElsewhere is a visitor whose request a proxy passed on.
var fromElsewhere = map[string]string{"X-Forwarded-For": "203.0.113.9"}

func (v *visitor) send(t *testing.T, method, path string, body any) (int, http.Header, map[string]any) {
	t.Helper()
	status, header, contents := v.sendRaw(t, method, path, body)
	var decoded map[string]any
	_ = json.Unmarshal([]byte(contents), &decoded)
	return status, header, decoded
}

func (v *visitor) sendRaw(t *testing.T, method, path string, body any) (int, http.Header, string) {
	t.Helper()
	encoded := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		encoded = string(raw)
	}
	request, err := http.NewRequestWithContext(t.Context(), method, v.server.URL+path, strings.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	// As every browser says it, and no proxy passes it on.
	request.Header.Set("Connection", "keep-alive")
	for name, value := range v.headers {
		request.Header.Set(name, value)
	}
	response, err := v.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	contents, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header, string(contents)
}

func (v *visitor) expect(t *testing.T, method, path string, body any, want int) map[string]any {
	t.Helper()
	status, _, decoded := v.send(t, method, path, body)
	if status != want {
		t.Fatalf("%s %s status = %d, want %d (body: %v)", method, path, status, want, decoded)
	}
	return decoded
}

func ownerBody(email, code string) map[string]any {
	body := map[string]any{"name": "Ayu", "email": email, "password": ownerPassword}
	if code != "" {
		body["code"] = code
	}
	return body
}

// Until a new server has an owner, it answers its health, the setup page and
// nothing else: not to a visitor, and not to somebody who tries to sign in.
func TestANewServerAnswersNothingButItsSetup(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, nil)
	visitor := server.visit(t, nil)

	for _, path := range []string{"/api/v1/health", "/api/v1/ready"} {
		visitor.expect(t, http.MethodGet, path, nil, http.StatusOK)
	}
	setup := visitor.expect(t, http.MethodGet, "/api/v1/setup", nil, http.StatusOK)
	if setup["state"] != "new" || setup["codeRequired"] != false {
		t.Errorf("GET /setup = %v, want a new server that spares this computer the code", setup)
	}
	for path, method := range map[string]string{
		"/api/v1/workflows":     http.MethodGet,
		"/api/v1/credentials":   http.MethodGet,
		"/api/v1/executions":    http.MethodGet,
		"/api/v1/api-keys":      http.MethodGet,
		"/api/v1/users":         http.MethodGet,
		"/api/v1/auth/me":       http.MethodGet,
		"/api/v1/admin/tenants": http.MethodGet,
	} {
		visitor.expect(t, method, path, nil, http.StatusUnauthorized)
	}
	visitor.expect(t, http.MethodPost, "/api/v1/workflows", map[string]any{"name": "w"}, http.StatusUnauthorized)
	visitor.expect(t, http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "a@example.com", "password": ownerPassword}, http.StatusUnauthorized)
}

func TestTheFirstVisitorBecomesTheOwnerAndIsSignedIn(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, nil)
	first := server.visit(t, nil)

	for field, body := range map[string]map[string]any{
		"password": {"email": "ayu@example.com", "password": "short"},
		"email":    {"email": "not an address", "password": ownerPassword},
	} {
		if status, _, decoded := first.send(t, http.MethodPost, "/api/v1/setup/owner", body); status != http.StatusUnprocessableEntity {
			t.Errorf("a bad %s: status = %d (%v), want 422", field, status, decoded)
		}
	}

	first.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("Ayu@Example.com", ""), http.StatusOK)
	me := first.expect(t, http.MethodGet, "/api/v1/auth/me", nil, http.StatusOK)
	if me["email"] != "ayu@example.com" || me["tenantId"] != repository.DefaultTenantID {
		t.Errorf("signed in as %v, want the owner in the default workspace", me)
	}
	first.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)
	if setup := first.expect(t, http.MethodGet, "/api/v1/setup", nil, http.StatusOK); setup["state"] != "done" {
		t.Errorf("GET /setup after the claim = %v, want done", setup)
	}

	second := server.visit(t, nil)
	second.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusUnauthorized)
	second.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("budi@example.com", server.code), http.StatusConflict)
	second.expect(t, http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "ayu@example.com", "password": ownerPassword}, http.StatusOK)
	second.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)
}

// Somebody who reaches the server from anywhere else needs the code that only
// its operator can read.
func TestAVisitorFromElsewhereNeedsTheCode(t *testing.T) {
	for name, headers := range map[string]map[string]string{
		"through a proxy":                   fromElsewhere,
		"from another web page":             {"Origin": "https://attacker.example"},
		"through a proxy that hides itself": {"Connection": ""},
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, nil)
			visitor := server.visit(t, headers)
			if setup := visitor.expect(t, http.MethodGet, "/api/v1/setup", nil, http.StatusOK); setup["codeRequired"] != true {
				t.Errorf("GET /setup = %v, want the code to be required", setup)
			}
			for _, code := range []string{"", "AAAA-AAAA-AAAA-AAAA", server.code[:len(server.code)-1]} {
				refusal := visitor.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", code), http.StatusForbidden)
				encoded, _ := json.Marshal(refusal)
				if !strings.Contains(string(encoded), `"location":"body.code"`) || strings.Contains(string(encoded), server.code) {
					t.Errorf("the refusal is %s, want one that names the field and not the code", encoded)
				}
			}
			visitor.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusUnauthorized)
			// As somebody types it.
			typed := strings.ToLower(strings.ReplaceAll(server.code, "-", " "))
			visitor.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", typed), http.StatusOK)
			visitor.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)
		})
	}
}

// Guessing is slowed down, and that must not lock out who has the code.
func TestGuessingTheCodeIsLimited(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, nil)
	stranger := server.visit(t, fromElsewhere)
	limited := false
	for range 60 {
		status, header, _ := stranger.send(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("x@example.com", "AAAA-AAAA-AAAA-AAAA"))
		if status == http.StatusTooManyRequests {
			limited = header.Get("Retry-After") != ""
			break
		}
		if status != http.StatusForbidden {
			t.Fatalf("a wrong code: status = %d, want 403 or 429", status)
		}
	}
	if !limited {
		t.Error("60 wrong codes were never told to wait")
	}
	stranger.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", server.code), http.StatusOK)
}

func TestTwoVisitorsAtOnceMakeOneOwner(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, nil)
	statuses := make([]int, 6)
	var visitors sync.WaitGroup
	for index := range statuses {
		v := server.visit(t, nil)
		visitors.Go(func() {
			raw, _ := json.Marshal(ownerBody(fmt.Sprintf("racer-%d@example.com", index), server.code))
			response, err := v.client.Post(server.URL+"/api/v1/setup/owner", "application/json", strings.NewReader(string(raw)))
			if err != nil {
				t.Error(err)
				return
			}
			_ = response.Body.Close()
			statuses[index] = response.StatusCode
		})
	}
	visitors.Wait()
	won := 0
	for _, status := range statuses {
		switch status {
		case http.StatusOK:
			won++
		case http.StatusConflict, http.StatusServiceUnavailable, http.StatusTooManyRequests:
		default:
			t.Errorf("a visitor got %d", status)
		}
	}
	if count, err := server.store.CountUsers(t.Context()); won != 1 || count != 1 || err != nil {
		t.Errorf("%v made %d accounts (%v), want one", statuses, count, err)
	}
}

// A server that people already use goes on as it was, until its owner says so.
func TestAnOpenServerKeepsWorkingUntilItHasAnOwner(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInOpen, config.AuthAuto, nil)
	client := server.visit(t, nil)

	created := client.expect(t, http.MethodPost, "/api/v1/workflows", workflowDraft(validManualWorkflow("kept")), http.StatusCreated)
	if health := client.expect(t, http.MethodGet, "/api/v1/health", nil, http.StatusOK); health["authEnabled"] != false {
		t.Errorf("health = %v, want authEnabled false", health)
	}
	for _, extension := range []string{".json", ".yaml"} {
		if _, _, document := client.sendRaw(t, http.MethodGet, "/api/openapi"+extension, nil); rootRequiresSignIn(t, extension, document) {
			t.Errorf("openapi%s asks for a credential on a server that does not", extension)
		}
	}
	// Even on this computer: the server was in use, so its owner is not
	// whoever comes first.
	if setup := client.expect(t, http.MethodGet, "/api/v1/setup", nil, http.StatusOK); setup["state"] != "open" || setup["codeRequired"] != true {
		t.Errorf("GET /setup = %v, want open with a code", setup)
	}
	client.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", ""), http.StatusForbidden)
	client.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)

	owner := server.visit(t, nil)
	owner.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", server.code), http.StatusOK)
	// What was made without a sign-in is the owner's.
	owner.expect(t, http.MethodGet, "/api/v1/workflows/"+created["id"].(string), nil, http.StatusOK)
	client.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusUnauthorized)
	if health := client.expect(t, http.MethodGet, "/api/v1/health", nil, http.StatusOK); health["authEnabled"] != true {
		t.Errorf("health = %v, want authEnabled true", health)
	}
	for _, extension := range []string{".json", ".yaml"} {
		if _, _, document := client.sendRaw(t, http.MethodGet, "/api/openapi"+extension, nil); !rootRequiresSignIn(t, extension, document) {
			t.Errorf("openapi%s does not say that the server asks for a credential now", extension)
		}
	}
}

// Somebody made an account while the server was open, and is its owner now.
func TestAnExistingAccountCanBecomeTheOwner(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInOpen, config.AuthAuto, nil)
	hash, err := auth.HashPassword(ownerPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "ayu@example.com", "Ayu", hash); err != nil {
		t.Fatal(err)
	}
	owner := server.visit(t, nil)
	wrong := ownerBody("ayu@example.com", server.code)
	wrong["password"] = "some other password"
	owner.expect(t, http.MethodPost, "/api/v1/setup/owner", wrong, http.StatusConflict)
	owner.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)
	owner.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("AYU@example.com", server.code), http.StatusOK)
	if count, _ := server.store.CountUsers(t.Context()); count != 1 {
		t.Errorf("the server has %d accounts, want the one it had", count)
	}
	server.visit(t, nil).expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusUnauthorized)
}

// A server that ran with sign-in switched off, and one that has been waiting for
// a while, are not offered to whoever is on the same computer.
func TestOnlyANewServerSparesThisComputerTheCode(t *testing.T) {
	for name, change := range map[string]string{
		"used":                  "UPDATE installations SET used = true",
		"waiting":               "UPDATE installations SET created_at = '2026-01-02 03:04:05'",
		"made by a wrong clock": "UPDATE installations SET created_at = '2199-01-02 03:04:05'",
	} {
		t.Run(name, func(t *testing.T) {
			server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, func(cfg *config.Config) { cfg.Auth.BootstrapTenant = "acme" })
			if err := server.db.Exec(change).Error; err != nil {
				t.Fatal(err)
			}
			// What the server read when it was built is a second old at most.
			time.Sleep(1100 * time.Millisecond)
			visitor := server.visit(t, nil)
			if setup := visitor.expect(t, http.MethodGet, "/api/v1/setup", nil, http.StatusOK); setup["codeRequired"] != true {
				t.Errorf("GET /setup = %v, want the code to be required", setup)
			}
			visitor.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", ""), http.StatusForbidden)
			visitor.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", server.code), http.StatusOK)
			// What was made without a sign-in is the default tenant's, so its
			// owner has to be too.
			want := "acme"
			if name == "used" {
				want = repository.DefaultTenantID
			}
			if me := visitor.expect(t, http.MethodGet, "/api/v1/auth/me", nil, http.StatusOK); me["tenantId"] != want {
				t.Errorf("the owner is in %v, want %s", me["tenantId"], want)
			}
		})
	}
}

// The way to own a server with an account that exists is no faster way to guess
// its password than signing in.
func TestSetupIsNoFasterWayToGuessAPassword(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInOpen, config.AuthAuto, nil)
	hash, err := auth.HashPassword(ownerPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "ayu@example.com", "", hash); err != nil {
		t.Fatal(err)
	}
	guesser := server.visit(t, nil)
	guess := ownerBody("ayu@example.com", server.code)
	guess["password"] = "not the password"
	for range 30 {
		status, _, _ := guesser.send(t, http.MethodPost, "/api/v1/setup/owner", guess)
		if status == http.StatusTooManyRequests {
			return
		}
		if status != http.StatusConflict {
			t.Fatalf("a wrong password: status = %d, want 409 or 429", status)
		}
	}
	t.Error("30 wrong passwords were never told to wait")
}

// Failed sign-ins of a stranger do not hold up the person with the code.
func TestAStrangerCannotHoldUpTheOwner(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInOpen, config.AuthAuto, nil)
	hash, err := auth.HashPassword(ownerPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "ayu@example.com", "", hash); err != nil {
		t.Fatal(err)
	}
	visitor := server.visit(t, nil)
	for range 15 {
		visitor.send(t, http.MethodPost, "/api/v1/auth/login", map[string]any{"email": "ayu@example.com", "password": "not the password"})
	}
	visitor.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", server.code), http.StatusOK)
}

// An explicit setting wins over what the database says.
func TestSignInSwitchedOffStaysOff(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInSetup, config.AuthOff, nil)
	visitor := server.visit(t, nil)
	visitor.expect(t, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK)
	if setup := visitor.expect(t, http.MethodGet, "/api/v1/setup", nil, http.StatusOK); setup["state"] != "done" {
		t.Errorf("GET /setup = %v, want done: there is nothing to set up", setup)
	}
	visitor.expect(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", server.code), http.StatusConflict)
}

// Plain http on a home network has to work without a setting, and a server
// behind TLS must not hand out a cookie that plain http would carry.
func TestTheOwnersCookieFitsTheConnection(t *testing.T) {
	for _, c := range []struct {
		name    string
		public  string
		origin  func(*ownerlessServer) string
		cookie  string
		secured bool
	}{
		{"plain http", "", func(s *ownerlessServer) string { return s.URL }, "kilasflow_session", false},
		{"https in front", "https://flow.example.com", func(*ownerlessServer) string { return "https://flow.example.com" }, "__Host-kilasflow_session", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, func(cfg *config.Config) { cfg.Server.PublicURL = c.public })
			visitor := server.visit(t, map[string]string{"Origin": c.origin(server)})
			status, header, body := visitor.send(t, http.MethodPost, "/api/v1/setup/owner", ownerBody("ayu@example.com", server.code))
			if status != http.StatusOK {
				t.Fatalf("status = %d (%v)", status, body)
			}
			set := header.Get("Set-Cookie")
			if !strings.HasPrefix(set, c.cookie+"=") || strings.Contains(set, "Secure") != c.secured || !strings.Contains(set, "HttpOnly") || !strings.Contains(set, "SameSite") {
				t.Errorf("Set-Cookie = %q, want %s with Secure %v", set, c.cookie, c.secured)
			}
		})
	}
}

// rootRequiresSignIn reads whether a whole OpenAPI document says that its
// operations need a credential.
func rootRequiresSignIn(t *testing.T, extension, document string) bool {
	t.Helper()
	var root struct {
		Paths    map[string]any        `json:"paths" yaml:"paths"`
		Security []map[string][]string `json:"security" yaml:"security"`
	}
	var err error
	if extension == ".yaml" {
		err = yaml.Unmarshal([]byte(document), &root)
	} else {
		err = json.Unmarshal([]byte(document), &root)
	}
	if err != nil || len(root.Paths) == 0 {
		t.Fatalf("openapi%s cannot be read (%v): %.200s", extension, err, document)
	}
	return len(root.Security) > 0
}

// What comes before a sign-in is read only as far as one goes: the longest name, address,
// password and code fit, written in the longest way, and a larger body is refused unread.
func TestASignInIsReadOnlyAsFarAsOneGoes(t *testing.T) {
	server := newOwnerlessServer(t, repository.SignInSetup, config.AuthAuto, nil)
	visitor := server.visit(t, fromElsewhere)
	long := func(characters int) string { return strings.Repeat(`\ud83d\ude00`, characters) }
	address := long(253) + "@a"
	for path, longest := range map[string]string{
		"/api/v1/auth/login":  `{"email":"` + address + `","password":"` + long(1024) + `"}`,
		"/api/v1/setup/owner": `{"name":"` + long(255) + `","email":"` + address + `","password":"` + long(1024) + `","code":"` + long(64) + `"}`,
	} {
		if status, _, answer := visitor.send(t, http.MethodPost, path, json.RawMessage(longest)); status != http.StatusUnauthorized && status != http.StatusForbidden {
			t.Errorf("%s with the longest input: %d %v", path, status, answer)
		}
		if status, _, answer := visitor.send(t, http.MethodPost, path, strings.Repeat("x", 100_000)); status != http.StatusRequestEntityTooLarge {
			t.Errorf("%s with 100 kB: %d %v, want 413", path, status, answer)
		}
	}
}
