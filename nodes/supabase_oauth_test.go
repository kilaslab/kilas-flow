package nodes_test

// The Supabase node signed in with a connected account, against a stand-in for
// both of Supabase's sides: api.supabase.com, which knows the account's token,
// and each project's own host, a fakePostgREST that knows the project's key.
// The node uses Supabase's real addresses; only the dialling is redirected, so
// a request to any other host is seen and fails the test.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const (
	sbToken   = "sbp_oauth_account_token_1a2b3c"
	sbRefresh = "sbr_refresh_token_4d5e6f"
	sbSecret  = "sba_client_secret_7a8b9c"
	sbRef     = "abcdefghijklmnopqrst"
	sbOther   = "zyxwvutsrqponmlkjihg"
)

type sbRequest struct {
	host, path, authorization, apikey string
}

// fakeSupabase is the two sides behind one TLS listener.
type fakeSupabase struct {
	*httptest.Server
	project *fakePostgREST

	mu       sync.Mutex
	requests []sbRequest
	// tokens are the account tokens the Management API accepts.
	tokens map[string]bool
	// projects and keys are what it answers, as JSON values.
	projects []map[string]any
	keys     map[string][]map[string]any
	// override answers a Management API path instead, when it returns true.
	override func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeSupabase(t *testing.T) *fakeSupabase {
	t.Helper()
	fake := &fakeSupabase{
		project: newFakePostgREST(t),
		tokens:  map[string]bool{sbToken: true},
		projects: []map[string]any{
			{"id": sbRef, "ref": sbRef, "name": "Shop", "region": "ap-southeast-1", "status": "ACTIVE_HEALTHY"},
			{"id": sbOther, "ref": sbOther, "name": "Old", "region": "us-east-1", "status": "INACTIVE"},
		},
		keys: map[string][]map[string]any{sbRef: {
			{"name": "anon", "type": "legacy", "api_key": "anon_key_that_reads_nothing"},
			{"name": "default", "type": "publishable", "api_key": "sb_publishable_not_this_one"},
			{"name": "default", "type": "secret", "api_key": pgKey},
		}},
	}
	fake.Server = httptest.NewUnstartedServer(http.HandlerFunc(fake.serve))
	fake.Config.ErrorLog = log.New(io.Discard, "", 0)
	fake.StartTLS()
	t.Cleanup(fake.Close)
	return fake
}

func (fake *fakeSupabase) serve(w http.ResponseWriter, r *http.Request) {
	fake.mu.Lock()
	fake.requests = append(fake.requests, sbRequest{r.Host, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("apikey")})
	override := fake.override
	accepted := fake.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	fake.mu.Unlock()
	if r.Host != "api.supabase.com" {
		if r.Host != sbRef+".supabase.co" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		fake.project.serve(w, r)
		return
	}
	if override != nil && override(w, r) {
		return
	}
	answer := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	if !accepted {
		answer(http.StatusUnauthorized, map[string]any{"message": "Unauthorized " + r.Header.Get("Authorization")})
		return
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	ref, isKeys := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/projects/"), "/api-keys")
	switch {
	case r.Method != http.MethodGet:
		answer(http.StatusMethodNotAllowed, nil)
	case r.URL.Path == "/v1/projects":
		answer(http.StatusOK, fake.projects)
	case isKeys && fake.keys[ref] != nil:
		answer(http.StatusOK, fake.keys[ref])
	default:
		answer(http.StatusNotFound, map[string]any{"message": "Project not found"})
	}
}

func (fake *fakeSupabase) seen() []sbRequest {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]sbRequest(nil), fake.requests...)
}

func (fake *fakeSupabase) forget() {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.requests = nil
}

// change edits what the stand-in answers.
func (fake *fakeSupabase) change(edit func()) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	edit()
}

// replaceKey is the owner deleting the project's key and making another.
func (fake *fakeSupabase) replaceKey(key string) {
	fake.project.mu.Lock()
	fake.project.key = key
	fake.project.mu.Unlock()
	fake.change(func() { fake.keys[sbRef] = []map[string]any{{"name": "default", "type": "secret", "api_key": key}} })
}

// count is how many requests went to a Management API path.
func (fake *fakeSupabase) count(path string) int {
	total := 0
	for _, request := range fake.seen() {
		if request.host == "api.supabase.com" && strings.HasPrefix(request.path, path) {
			total++
		}
	}
	return total
}

// client dials the stand-in whatever the address, with TLS and the request's
// own Host.
func (fake *fakeSupabase) client() *http.Client {
	transport := fake.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, fake.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}
}

func (fake *fakeSupabase) executor(now func() time.Time) *nodes.SupabaseExecutor {
	return nodes.NewSupabaseExecutorForTest(safehttp.DefaultPolicy(), fake.client(), now)
}

// checkSecretsStayed fails for an account token anywhere but the Management
// API, and for a project key anywhere but that project.
func (fake *fakeSupabase) checkSecretsStayed(t *testing.T) {
	t.Helper()
	for _, request := range fake.seen() {
		carried := request.authorization + " " + request.apikey + " " + request.path
		switch request.host {
		case "api.supabase.com":
			if request.authorization != "Bearer "+sbToken && !strings.HasPrefix(request.authorization, "Bearer sbp_") {
				t.Errorf("%s %s was signed %q", request.host, request.path, request.authorization)
			}
			if request.apikey != "" || strings.Contains(carried, "sb_secret_") {
				t.Errorf("a project's key went to %s%s", request.host, request.path)
			}
		case sbRef + ".supabase.co":
			if strings.Contains(carried, "sbp_") || strings.Contains(carried, sbRefresh) || strings.Contains(carried, sbSecret) {
				t.Errorf("the account's login went to %s%s", request.host, request.path)
			}
		default:
			t.Errorf("a request went to %s%s", request.host, request.path)
		}
	}
}

func sbCredential(token string) engine.Credential {
	return engine.Credential{Name: "Supabase account", Type: nodes.SupabaseOAuthCredentialType, Fields: map[string]string{
		"clientId": "app", "clientSecret": sbSecret, "access_token": token, "refresh_token": sbRefresh,
		"expiry": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}, AllowedDomains: []string{"api.supabase.com"}}
}

func sbRunRequest(token, tenant string) engine.Request {
	return engine.Request{
		Credentials: chatCredentials{"account": sbCredential(token)},
		Execution:   engine.ExecutionContext{TenantID: tenant},
	}
}

func sbIR(parameters map[string]any) workflow.IRNode {
	merged := map[string]any{"authentication": nodes.SupabaseOAuth2, "projectRef": sbRef}
	for key, value := range parameters {
		merged[key] = value
	}
	ir := pgIR(merged)
	ir.Credentials = map[string]string{nodes.SupabaseOAuthCredentialType: "account"}
	return ir
}

func sbRun(executor *nodes.SupabaseExecutor, parameters map[string]any) ([]map[string]any, error) {
	output, err := executor.Execute(context.Background(), sbIR(parameters), oneItem(), sbRunRequest(sbToken, "tenant-a"))
	if err != nil {
		return nil, err
	}
	return pgJSON(output[0]), nil
}

var sbList = map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "limit": 2.0}

// checkNoLeak fails when an error names any secret.
func checkNoLeak(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: no error", what)
		return
	}
	for _, secret := range []string{pgKey, sbToken, sbRefresh, sbSecret, "sb_secret_", "sbp_"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error holds %q: %v", what, secret, err)
		}
	}
}

// Every operation runs with the project's key, the account's token goes to the
// Management API alone, and the key is read once for them all.
func TestSupabaseOAuthRunsEveryOperation(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	executor := fake.executor(nil)
	byID := func(id string) map[string]any {
		return pgConditions(map[string]any{"keyName": "id", "condition": "eq", "keyValue": id})
	}
	for _, step := range []struct {
		name       string
		parameters map[string]any
		check      func(rows []map[string]any) bool
	}{
		{"create", map[string]any{"operation": "create", "tableId": "orders", "fieldsUi": pgFields("name", "New")},
			func(rows []map[string]any) bool {
				return len(rows) == 1 && rows[0]["name"] == "New" && rows[0]["id"] != nil
			}},
		{"get", map[string]any{"operation": "get", "tableId": "orders", "filters": pgConditions(map[string]any{"keyName": "id", "keyValue": "1"})},
			func(rows []map[string]any) bool { return len(rows) == 1 && rows[0]["id"] == 1.0 }},
		{"getAll", map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "returnAll": true},
			func(rows []map[string]any) bool { return len(rows) == 6 }},
		{"update", map[string]any{"operation": "update", "tableId": "orders", "filters": byID("1"), "fieldsUi": pgFields("name", "Changed")},
			func(rows []map[string]any) bool { return len(rows) == 1 && rows[0]["name"] == "Changed" }},
		{"delete", map[string]any{"operation": "delete", "tableId": "orders", "filters": byID("1")},
			func(rows []map[string]any) bool { return len(rows) == 1 && rows[0]["id"] == 1.0 }},
	} {
		rows, err := sbRun(executor, step.parameters)
		if err != nil || !step.check(rows) {
			t.Fatalf("%s = %v, %v", step.name, rows, err)
		}
		if encoded, _ := json.Marshal(rows); strings.Contains(string(encoded), pgKey) || strings.Contains(string(encoded), sbToken) {
			t.Errorf("%s: a secret is in the items: %s", step.name, encoded)
		}
	}
	if left := len(fake.project.rows("public", "orders")); left != 5 {
		t.Errorf("%d rows left, want 5", left)
	}
	if reads := fake.count("/v1/projects/" + sbRef + "/api-keys?reveal=true"); reads != 1 {
		t.Errorf("the key was read %d times, want once", reads)
	}
	fake.checkSecretsStayed(t)
}

// The key: a secret one named kilasflow, one named default, the first secret
// one, the legacy service_role one, and never a publishable or anon one.
func TestSupabaseOAuthChoosesTheKey(t *testing.T) {
	t.Parallel()
	key := func(name, kind, value string) map[string]any {
		return map[string]any{"name": name, "type": kind, "api_key": value}
	}
	const wrong = "sb_secret_the_wrong_one_00000"
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2lnbmF0dXJl"
	for name, test := range map[string]struct {
		keys []map[string]any
		want string
	}{
		"kilasflow first": {[]map[string]any{key("default", "secret", wrong), key("service_role", "legacy", wrong), key("kilasflow", "secret", pgKey)}, pgKey},
		"then default":    {[]map[string]any{key("backend", "secret", wrong), key("default", "secret", pgKey), key("service_role", "legacy", wrong)}, pgKey},
		"then the first":  {[]map[string]any{key("service_role", "legacy", wrong), key("backend", "secret", pgKey), key("jobs", "secret", wrong)}, pgKey},
		"then legacy":     {[]map[string]any{key("anon", "legacy", wrong), key("service_role", "legacy", jwt), key("default", "publishable", wrong)}, jwt},
		"not a masked one": {[]map[string]any{key("kilasflow", "secret", "sb_secret_abc·····"), key("default", "secret", pgKey),
			{"name": "jobs", "type": "secret", "api_key": nil}}, pgKey},
	} {
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		fake.project.key = test.want
		fake.keys[sbRef] = test.keys
		if rows, err := sbRun(fake.executor(nil), sbList); err != nil || len(rows) != 2 {
			t.Errorf("%s: %v, %v", name, rows, err)
		}
		for _, request := range fake.seen() {
			if request.host != "api.supabase.com" && (request.apikey != test.want || (request.authorization != "") != (test.want == jwt)) {
				t.Errorf("%s: the project was sent apikey %q, Authorization %q", name, request.apikey, request.authorization)
			}
		}
	}

	for name, test := range map[string]struct {
		keys []map[string]any
		want string
	}{
		"no secret key": {[]map[string]any{key("anon", "legacy", wrong), key("default", "publishable", wrong)}, "has no secret key: create one under API Keys"},
		"none at all":   {[]map[string]any{}, "has no secret key"},
		"all masked":    {[]map[string]any{key("default", "secret", "sb_secret_abc·····")}, "read access to Secrets"},
	} {
		fake := newFakeSupabase(t)
		fake.keys[sbRef] = test.keys
		_, err := sbRun(fake.executor(nil), sbList)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
		checkNoLeak(t, name, err)
		if len(fake.project.received()) != 0 {
			t.Errorf("%s: the project was called", name)
		}
	}
}

// A key replaced in Supabase is refused once with a 401; the node reads the new
// one and sends the request again, so nothing is written twice and nothing is
// lost. The next run uses the new key.
func TestSupabaseOAuthReadsTheKeyAgainAfterARefusal(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	executor := fake.executor(nil)
	if _, err := sbRun(executor, sbList); err != nil {
		t.Fatal(err)
	}
	fake.replaceKey("sb_secret_the_new_one_11111")
	fake.forget()
	before := len(fake.project.rows("public", "orders"))
	create := map[string]any{"operation": "create", "tableId": "orders", "fieldsUi": pgFields("name", "Once")}
	if rows, err := sbRun(executor, create); err != nil || len(rows) != 1 {
		t.Fatalf("create after the key was replaced = %v, %v", rows, err)
	}
	if after := len(fake.project.rows("public", "orders")); after != before+1 {
		t.Errorf("%d rows, want one more than %d", after, before)
	}
	if reads := fake.count("/v1/projects/" + sbRef); reads != 1 {
		t.Errorf("the key was read %d times, want once", reads)
	}
	if _, err := sbRun(executor, sbList); err != nil || fake.count("/v1/projects/"+sbRef) != 1 {
		t.Errorf("the next run = %v after %d reads, want the new key used", err, fake.count("/v1/projects/"+sbRef))
	}
	fake.checkSecretsStayed(t)
}

// A project that refuses every key is an error after one more try, and does
// not cost a read of its keys for each item that follows.
func TestSupabaseOAuthGivesUpOnAProjectThatRefusesEveryKey(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	fake.project.override = func(w http.ResponseWriter, r *http.Request, _ pgCall) bool {
		gatewayRefusal(w, "Invalid API key "+r.Header.Get("apikey"))
		return true
	}
	now := time.Now()
	executor := fake.executor(func() time.Time { return now })
	_, err := sbRun(executor, sbList)
	if err == nil || !strings.Contains(err.Error(), "also after it was read again") {
		t.Fatalf("error = %v", err)
	}
	checkNoLeak(t, "401 twice", err)
	if calls, reads := len(fake.project.received()), fake.count("/v1/projects/"+sbRef); calls != 2 || reads != 2 {
		t.Errorf("%d calls and %d reads of the keys, want 2 and 2", calls, reads)
	}
	for range 5 {
		_, err = sbRun(executor, sbList)
		checkNoLeak(t, "401 again", err)
	}
	if calls, reads := len(fake.project.received()), fake.count("/v1/projects/"+sbRef); calls != 7 || reads != 2 {
		t.Errorf("after five more items %d calls and %d reads, want 7 and still 2", calls, reads)
	}
	now = now.Add(time.Minute)
	if _, err = sbRun(executor, sbList); err == nil || fake.count("/v1/projects/"+sbRef) != 3 {
		t.Errorf("a minute later: %v after %d reads, want one more read", err, fake.count("/v1/projects/"+sbRef))
	}
}

// Runs that need the key at once wait for one read of it; a run cancelled while
// it waits ends at once and takes the read from nobody. The key is read again
// after a few minutes.
func TestSupabaseOAuthReadsTheKeyOnceForManyRuns(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	begun, release := make(chan struct{}, 1), make(chan struct{})
	fake.override = func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/v1/projects" {
			select {
			case begun <- struct{}{}:
			default:
			}
			<-release
		}
		return false
	}
	var clock sync.Mutex
	now := time.Now()
	executor := fake.executor(func() time.Time { clock.Lock(); defer clock.Unlock(); return now })

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := executor.Execute(ctx, sbIR(sbList), oneItem(), sbRunRequest(sbToken, "tenant-a"))
		first <- err
	}()
	<-begun
	others := make(chan error, 8)
	for range cap(others) {
		go func() {
			_, err := sbRun(executor, sbList)
			others <- err
		}()
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("the cancelled run = %v, want its cancellation", err)
	}
	close(release)
	for range cap(others) {
		if err := <-others; err != nil {
			t.Errorf("a waiting run = %v", err)
		}
	}
	if reads := fake.count("/v1/projects/" + sbRef); reads != 1 {
		t.Errorf("the key was read %d times, want once", reads)
	}
	clock.Lock()
	now = now.Add(6 * time.Minute)
	clock.Unlock()
	if _, err := sbRun(executor, sbList); err != nil || fake.count("/v1/projects/"+sbRef) != 2 {
		t.Errorf("six minutes later: %v after %d reads, want a second read", err, fake.count("/v1/projects/"+sbRef))
	}
}

// What the account may not do and what a project cannot answer are said as
// that, with no secret in any of them, and no key is held afterwards.
func TestSupabaseOAuthSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	refuse := func(path string, status int) func(*fakeSupabase) {
		return func(fake *fakeSupabase) {
			fake.override = func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, path) {
					return false
				}
				w.Header().Set("Location", "https://"+sbRef+".supabase.co/steal")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"message":"no `+pgKey+` for `+r.Header.Get("Authorization")+`"}`)
				return true
			}
		}
	}
	for _, test := range []struct {
		name, ref string
		change    func(*fakeSupabase)
		want      string
	}{
		{"a paused project", sbOther, nil, "is paused: restore it"},
		{"a project of someone else", "aaaaaaaaaaaaaaaaaaaa", nil, "cannot see a project aaaaaaaaaaaaaaaaaaaa"},
		{"a removed project", sbRef, func(fake *fakeSupabase) { fake.projects[0]["status"] = "REMOVED" }, "was removed"},
		{"no permission to list projects", sbRef, refuse("/projects", 403), "read access to Projects"},
		{"no permission to read keys", sbRef, refuse("/api-keys", 403), "read access to Secrets"},
		{"a revoked sign-in", sbRef, func(fake *fakeSupabase) { fake.tokens = nil }, "press Connect again"},
		{"too many requests", sbRef, refuse("/projects", 429), "try again in a minute"},
		{"a broken answer", sbRef, refuse("/api-keys", 500), "answered 500"},
		{"a 2xx that is not JSON", sbRef, func(fake *fakeSupabase) {
			fake.override = func(w http.ResponseWriter, _ *http.Request) bool { _, _ = io.WriteString(w, pgKey); return true }
		}, "not the JSON expected"},
		{"a redirect from the Management API", sbRef, refuse("/projects", 307), "a redirect, which was not followed"},
		{"a redirect when reading keys", sbRef, refuse("/api-keys", 302), "a redirect, which was not followed"},
	} {
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		if test.change != nil {
			test.change(fake)
		}
		executor := fake.executor(nil)
		_, err := sbRun(executor, withParams(sbList, map[string]any{"projectRef": test.ref}))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
		}
		checkNoLeak(t, test.name, err)
		if len(fake.project.received()) != 0 {
			t.Errorf("%s: the project was called", test.name)
		}
		if held, _ := nodes.SupabaseKeysKeptForTest(executor); held != 0 {
			t.Errorf("%s: a key was kept", test.name)
		}
		fake.checkSecretsStayed(t)
	}

	// The project's own refusals and redirects, each echoing the key it was
	// sent.
	for _, test := range []struct {
		status int
		want   string
	}{
		{403, "permission denied"}, {500, "answered 500"}, {540, "the project is paused"}, {302, "which was not followed"}, {307, "which was not followed"},
	} {
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		fake.project.override = func(w http.ResponseWriter, r *http.Request, _ pgCall) bool {
			w.Header().Set("Location", "https://api.supabase.com/v1/"+r.Header.Get("apikey"))
			pgError(w, test.status, "", "with "+r.Header.Get("apikey"), r.Header.Get("apikey"), nil)
			return true
		}
		_, err := sbRun(fake.executor(nil), map[string]any{"operation": "create", "tableId": "orders", "fieldsUi": pgFields("name", "x")})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%d: error = %v, want %q", test.status, err, test.want)
		}
		checkNoLeak(t, fmt.Sprint(test.status), err)
		if calls := len(fake.project.received()); calls != 1 {
			t.Errorf("%d: %d calls, want one", test.status, calls)
		}
		fake.checkSecretsStayed(t)
	}

	// Neither host reachable.
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	executor := fake.executor(nil)
	if _, err := sbRun(executor, sbList); err != nil {
		t.Fatal(err)
	}
	fake.Close()
	_, err := sbRun(executor, sbList)
	if err == nil || !strings.Contains(err.Error(), "check in the Supabase dashboard that the project is not paused") {
		t.Errorf("an unreachable project: %v", err)
	}
	checkNoLeak(t, "an unreachable project", err)
	_, err = sbRun(fake.executor(nil), sbList)
	if err == nil || !strings.Contains(err.Error(), "Management API could not be reached") {
		t.Errorf("an unreachable Management API: %v", err)
	}
	checkNoLeak(t, "an unreachable Management API", err)
}

// A project reference becomes the first label of a host, so nothing else may
// pass for one, written out or given by an expression, and nothing is sent.
func TestSupabaseOAuthRefusesARefThatIsNotOne(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	executor := fake.executor(nil)
	definition := toolDefinition(t, nodes.SupabaseNodeType, workflow.V(1))
	for _, ref := range []string{
		"evil.example", "evil.example/abcdefghijklmno", "https://evil.example", sbRef + ".evil.example", sbRef + "/../../x", "../" + sbRef,
		strings.ToUpper(sbRef), sbRef + "#", sbRef + "?", sbRef + "@evil.example", sbRef + ":443", "abcdefghijklmnopqrs%", "abcdefghijklmnopqrsé",
		sbRef + "\n.evil.example", "api", sbRef + "a", "abcdefghij-lmnopqrst", "*",
	} {
		_, err := sbRun(executor, withParams(sbList, map[string]any{"projectRef": ref}))
		if err == nil || !strings.Contains(err.Error(), "not a Supabase project reference") {
			t.Errorf("%q: error = %v, want it refused", ref, err)
		}
		if err := definition(withParams(sbList, map[string]any{"authentication": "oAuth2", "projectRef": ref})); err == nil {
			t.Errorf("%q: the node saves", ref)
		}
		// The same text from the item, through an expression.
		_, err = executor.Execute(context.Background(), sbIR(withParams(sbList, map[string]any{"projectRef": formExpression("{{ $json.project }}")})),
			workflow.NodeInput{"main": {{JSON: map[string]any{"project": ref}}}}, sbRunRequest(sbToken, "tenant-a"))
		if err == nil || !strings.Contains(err.Error(), "not a Supabase project reference") {
			t.Errorf("%q from an expression: error = %v, want it refused", ref, err)
		}
	}
	for _, ref := range []any{nil, "", " "} {
		if _, err := sbRun(executor, withParams(sbList, map[string]any{"projectRef": ref})); err == nil || !strings.Contains(err.Error(), "choose the Supabase project") {
			t.Errorf("%v: error = %v", ref, err)
		}
	}
	if requests := fake.seen(); len(requests) != 0 {
		t.Errorf("requests were sent: %v", requests)
	}

	// An expression that gives a reference works.
	pgOrders(fake.project)
	parameters := withParams(sbList, map[string]any{"projectRef": formExpression("{{ $json.project }}")})
	if err := definition(withParams(parameters, map[string]any{"authentication": "oAuth2"})); err != nil {
		t.Errorf("an expression does not save: %v", err)
	}
	output, err := executor.Execute(context.Background(), sbIR(parameters),
		workflow.NodeInput{"main": {{JSON: map[string]any{"project": sbRef}}}}, sbRunRequest(sbToken, "tenant-a"))
	if err != nil || len(output[0]) != 2 {
		t.Errorf("a reference from an expression = %v, %v", output, err)
	}
}

// Two tenants whose credentials have the same ID and the same values, and one
// tenant's credential connected again, never share a key.
func TestSupabaseOAuthKeepsKeysApart(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	fake.tokens["sbp_connected_again"] = true
	executor := fake.executor(nil)
	run := func(request engine.Request) {
		t.Helper()
		if _, err := executor.Execute(context.Background(), sbIR(sbList), oneItem(), request); err != nil {
			t.Fatal(err)
		}
	}
	reads := func() int { return fake.count("/v1/projects/" + sbRef) }
	run(sbRunRequest(sbToken, "tenant-a"))
	run(sbRunRequest(sbToken, "tenant-a"))
	if reads() != 1 {
		t.Fatalf("one tenant read the key %d times", reads())
	}
	run(sbRunRequest(sbToken, "tenant-b"))
	if reads() != 2 {
		t.Errorf("a second tenant with equal values: %d reads, want its own", reads())
	}
	run(sbRunRequest("sbp_connected_again", "tenant-a"))
	if reads() != 3 {
		t.Errorf("a credential connected again: %d reads, want its own", reads())
	}
	// Disconnected, or no longer allowed to reach Supabase: the key read
	// before is not used.
	for _, change := range []func(*engine.Credential){
		func(credential *engine.Credential) { credential.Fields["access_token"] = "" },
		func(credential *engine.Credential) { credential.AllowedDomains = []string{"example.com"} },
	} {
		credential := sbCredential(sbToken)
		change(&credential)
		calls := len(fake.project.received())
		_, err := executor.Execute(context.Background(), sbIR(sbList), oneItem(), engine.Request{
			Credentials: chatCredentials{"account": credential}, Execution: engine.ExecutionContext{TenantID: "tenant-a"},
		})
		checkNoLeak(t, "a changed credential", err)
		if len(fake.project.received()) != calls {
			t.Error("the project was called with a key an earlier login read")
		}
	}
	fake.checkSecretsStayed(t)
}

// The keys kept are bounded, whatever number of logins comes by.
func TestSupabaseOAuthBoundsTheKeysItKeeps(t *testing.T) {
	t.Parallel()
	fake := newFakeSupabase(t)
	fake.project.virtual["orders"] = 1
	executor := fake.executor(nil)
	for tenant := range nodes.SupabaseMemoLimitForTest + 5 {
		if _, err := executor.Execute(context.Background(), sbIR(sbList), oneItem(), sbRunRequest(sbToken, fmt.Sprint("tenant-", tenant))); err != nil {
			t.Fatal(err)
		}
	}
	if kept, _ := nodes.SupabaseKeysKeptForTest(executor); kept != nodes.SupabaseMemoLimitForTest {
		t.Errorf("%d keys kept, want %d", kept, nodes.SupabaseMemoLimitForTest)
	}
}

// The deployment's egress policy decides for both hosts.
func TestSupabaseOAuthStaysInsideTheEgressPolicy(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		allowed []string
		want    string
	}{
		{[]string{sbRef + ".supabase.co"}, "outbound policy"},
		{[]string{"api.supabase.com"}, sbRef + ".supabase.co"},
	} {
		fake := newFakeSupabase(t)
		policy := safehttp.DefaultPolicy()
		policy.AllowedHosts = test.allowed
		_, err := sbRun(nodes.NewSupabaseExecutorForTest(policy, fake.client(), nil), sbList)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want %q", test.allowed, err, test.want)
		}
		checkNoLeak(t, fmt.Sprint(test.allowed), err)
		if len(fake.project.received()) != 0 {
			t.Errorf("%v: the project was called", test.allowed)
		}
	}
}

// supabaseRequired is the credentials the compiler asks of a node with some
// parameters.
func supabaseRequired(t *testing.T, nodeType string, parameters map[string]any) []string {
	t.Helper()
	definitions, _, _ := toolFormCatalogue(t, safehttp.DefaultPolicy())
	definition, found := definitions.Lookup(nodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodeType)
	}
	return definition.RequiredCredentialsFor(parameters, workflow.V(1))
}

// Each authentication asks for its own credential, a node saved with none is a
// secret-key one as before, and neither runs on the other's.
func TestSupabaseAsksForTheCredentialItsAuthenticationUses(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       []string
	}{
		{map[string]any{}, []string{"supabaseApi"}},
		{map[string]any{"authentication": "secretKey"}, []string{"supabaseApi"}},
		{map[string]any{"authentication": "oAuth2"}, []string{"supabaseOAuth2Api"}},
	} {
		for _, nodeType := range []string{nodes.SupabaseNodeType, nodes.SupabaseToolNodeType} {
			if got := supabaseRequired(t, nodeType, test.parameters); !reflect.DeepEqual(got, test.want) {
				t.Errorf("%s %v requires %v, want %v", nodeType, test.parameters, got, test.want)
			}
		}
	}
	fake := newFakeSupabase(t)
	ir := sbIR(sbList)
	ir.Credentials = map[string]string{nodes.SupabaseCredentialType: "supa"}
	_, err := fake.executor(nil).Execute(context.Background(), ir, oneItem(), engine.Request{Credentials: pgCredentials("https://"+sbRef+".supabase.co", pgKey)})
	if err == nil || !strings.Contains(err.Error(), "no supabaseOAuth2Api credential is attached") {
		t.Errorf("OAuth2 with a pasted key: %v", err)
	}
	if len(fake.seen()) != 0 {
		t.Error("Supabase was called")
	}
}

// As an agent's tool the author picks the account's project; the model cannot,
// not even through an expression that reads the item.
func TestTheSupabaseToolKeepsTheProjectTheAuthors(t *testing.T) {
	t.Parallel()
	validate := toolDefinition(t, nodes.SupabaseToolNodeType, workflow.V(1))
	tool := func(ref any) map[string]any {
		return supabaseToolParams("getAll", map[string]any{"authentication": nodes.SupabaseOAuth2, "projectRef": ref, "filterType": nodes.SupabaseFilterNone})
	}
	if err := validate(tool(sbRef)); err != nil {
		t.Errorf("a chosen project: %v", err)
	}
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	for _, ref := range []any{formExpression("{{ $fromAI('project') }}"), formExpression("{{ $json.project }}")} {
		if err := validate(tool(ref)); err == nil || !strings.Contains(err.Error(), "projectRef") {
			t.Errorf("%v: Validate() = %v, want a refusal naming projectRef", ref, err)
		}
		request := sbRunRequest(sbToken, "tenant-a")
		request.FromAIArguments = map[string]any{"project": sbRef}
		_, err := fake.executor(nil).Execute(context.Background(), sbIR(tool(ref)), workflow.NodeInput{"main": {{JSON: map[string]any{"project": sbRef}}}}, request)
		if err == nil || !strings.Contains(err.Error(), "projectRef") {
			t.Errorf("%v: Execute() = %v, want a refusal naming projectRef", ref, err)
		}
	}
	if requests := fake.seen(); len(requests) != 0 {
		t.Errorf("a project the author did not choose was asked for: %v", requests)
	}
	request := sbRunRequest(sbToken, "tenant-a")
	request.FromAIArguments = map[string]any{}
	output, err := fake.executor(nil).Execute(context.Background(), sbIR(withParams(tool(sbRef), map[string]any{"tableId": "orders"})), oneItem(), request)
	if err != nil || len(output[0]) == 0 {
		t.Errorf("a tool call = %v, %v", output, err)
	}
	fake.checkSecretsStayed(t)
}

// The account's token reads its projects' keys, so no other node may sign a
// request with it: an HTTP Request does not offer the type, refuses it, and
// sends nothing.
func TestAnHTTPRequestDoesNotSignWithASupabaseAccount(t *testing.T) {
	t.Parallel()
	for _, option := range nodes.HTTPCredentialTypeOptions() {
		if option.Value == nodes.SupabaseOAuthCredentialType {
			t.Error("the HTTP Request node offers supabaseOAuth2Api")
		}
	}
	if nodes.HTTPSignable(nodes.SupabaseOAuthCredentialType) || !nodes.HTTPSignable(nodes.SupabaseCredentialType) {
		t.Error("HTTPSignable is wrong for a Supabase type")
	}
	request, _ := http.NewRequest(http.MethodGet, "https://api.supabase.com/v1/projects/"+sbRef+"/api-keys?reveal=true", nil)
	if err := credentials.Apply(request, nodes.SupabaseOAuthCredentialType, sbCredential(sbToken).Fields); err == nil || len(request.Header) != 0 {
		t.Errorf("Apply() = %v with headers %v, want a refusal and nothing placed", err, request.Header)
	}
}
