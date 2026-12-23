package nodes_test

// What a workflow that runs often costs the account's request limit, what a
// 401 does to a write, and what the compiler asks of a computed sign-in.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// sbClock is a clock a test moves by hand.
type sbClock struct {
	mu  sync.Mutex
	now time.Time
}

func newSBClock() *sbClock { return &sbClock{now: time.Now()} }

func (clock *sbClock) read() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *sbClock) pass(d time.Duration) {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.now = clock.now.Add(d)
}

func sbRef20(index int) string { return fmt.Sprintf("ref%017d", index) }

func sbOn(ref string) map[string]any { return withParams(sbList, map[string]any{"projectRef": ref}) }

// managementCalls is how many requests the Management API got.
func (fake *fakeSupabase) managementCalls() int { return fake.count("/") }

// Fifty runs at once and then fifty more on a project the account cannot use
// cost one call, whatever references a webhook's caller makes up, and a project
// restored or created works after ten seconds.
func TestSupabaseOAuthAsksOnceAboutAProjectItCannotUse(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		ref  func(run int) string
		want string
		mend func(fake *fakeSupabase)
	}{
		{"paused", func(int) string { return sbRef }, "is paused", func(fake *fakeSupabase) { fake.projects[0]["status"] = "ACTIVE_HEALTHY" }},
		{"made up", sbRef20, "cannot see a project", func(fake *fakeSupabase) {
			fake.projects[0]["ref"], fake.projects[0]["status"] = sbRef, "ACTIVE_HEALTHY"
		}},
	} {
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		fake.projects[0]["status"] = "INACTIVE"
		clock := newSBClock()
		executor := fake.executor(clock.read)
		var group sync.WaitGroup
		for run := range 50 {
			group.Go(func() {
				if _, err := sbRun(executor, sbOn(test.ref(run))); err == nil || !strings.Contains(err.Error(), test.want) {
					t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
				}
			})
		}
		group.Wait()
		for run := range 50 {
			if _, err := sbRun(executor, sbOn(test.ref(50+run))); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
			}
		}
		if calls := fake.managementCalls(); calls != 1 {
			t.Errorf("%s: a hundred runs made %d calls, want one", test.name, calls)
		}
		if _, all := nodes.SupabaseKeysKeptForTest(executor); all != 0 {
			t.Errorf("%s: %d references are held, which would push the keys out", test.name, all)
		}
		fake.change(func() { test.mend(fake) })
		clock.pass(10 * time.Second)
		if rows, err := sbRun(executor, sbList); err != nil || len(rows) != 2 {
			t.Errorf("%s: ten seconds after it was put right = %v, %v", test.name, rows, err)
		}
	}
}

// A refusal to show a project's keys, or a project without one, is asked about
// again after ten seconds; a fault of Supabase's own at once.
func TestSupabaseOAuthRemembersARefusedKeyReadForAMoment(t *testing.T) {
	t.Parallel()
	answer := func(status int, body string) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, "/api-keys") {
				return false
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return true
		}
	}
	for _, test := range []struct {
		name     string
		override func(http.ResponseWriter, *http.Request) bool
		reads    int
	}{
		{"no permission", answer(403, `{}`), 1},
		{"no secret key", answer(200, `[]`), 1},
		{"a masked key", answer(200, `[{"name":"default","type":"secret","api_key":"sb_secret_abc·····"}]`), 1},
		{"a sign-in refused", answer(401, `{}`), 1},
		{"a fault", answer(500, `{}`), 20},
	} {
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		fake.override = test.override
		clock := newSBClock()
		executor := fake.executor(clock.read)
		for range 20 {
			_, err := sbRun(executor, sbList)
			checkNoLeak(t, test.name, err)
		}
		if reads, all := fake.count("/v1/projects/"+sbRef), fake.managementCalls(); reads != test.reads || all != test.reads+1 {
			t.Errorf("%s: 20 runs read the keys %d times in %d calls, want %d and one list", test.name, reads, all, test.reads)
		}
		fake.change(func() { fake.override = nil })
		clock.pass(10 * time.Second)
		if _, err := sbRun(executor, sbList); err != nil {
			t.Errorf("%s: ten seconds after it was put right: %v", test.name, err)
		}
	}
}

// A 429 stops every call for that login, about any project, until Supabase said
// to come back, and touches neither a key already read nor another login.
func TestSupabaseOAuthWaitsOutARateLimit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, path, retryAfter string
		wait                   time.Duration
	}{
		{"on the list", "/v1/projects", "40", 40 * time.Second},
		{"on the list, saying nothing", "/v1/projects", "", 30 * time.Second},
		{"on the keys", "/api-keys", "40", 40 * time.Second},
		{"on the keys, for a day", "/api-keys", "86400", 5 * time.Minute},
	} {
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		fake.projects = append(fake.projects, map[string]any{"ref": sbRef20(1), "status": "ACTIVE_HEALTHY"})
		clock := newSBClock()
		executor := fake.executor(clock.read)
		// A key read before the limit, by a tenant of its own login.
		asTenant := func(tenant, token string, ref string) error {
			_, err := executor.Execute(context.Background(), sbIR(sbOn(ref)), oneItem(), sbRunRequest(token, tenant))
			return err
		}
		if err := asTenant("early", sbToken, sbRef); err != nil {
			t.Fatal(err)
		}
		fake.change(func() {
			fake.tokens["sbp_connected_again"] = true
			fake.override = func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, test.path) {
					return false
				}
				if test.retryAfter != "" {
					w.Header().Set("Retry-After", test.retryAfter)
				}
				w.WriteHeader(http.StatusTooManyRequests)
				return true
			}
		})
		fake.forget()
		for run := range 50 {
			ref := sbRef
			if run%2 == 1 {
				ref = sbRef20(1)
			}
			if err := asTenant("limited", sbToken, ref); err == nil || !strings.Contains(err.Error(), "429") {
				t.Fatalf("%s: error = %v", test.name, err)
			}
		}
		first := fake.managementCalls()
		if first > 2 {
			t.Errorf("%s: 50 runs made %d calls, want the list and at most one read", test.name, first)
		}
		if err := asTenant("early", sbToken, sbRef); err != nil {
			t.Errorf("%s: a key read before the limit: %v", test.name, err)
		}
		fake.change(func() { fake.override = nil })
		if err := asTenant("other", sbToken, sbRef); err != nil {
			t.Errorf("%s: another tenant shares the refusal: %v", test.name, err)
		}
		if err := asTenant("limited", "sbp_connected_again", sbRef); err != nil {
			t.Errorf("%s: a reconnected account shares the refusal: %v", test.name, err)
		}
		clock.pass(test.wait - time.Second)
		if err := asTenant("limited", sbToken, sbRef); err == nil {
			t.Errorf("%s: asked again a second early", test.name)
		}
		clock.pass(time.Second)
		if err := asTenant("limited", sbToken, sbRef); err != nil {
			t.Errorf("%s: after the wait: %v", test.name, err)
		}
	}
}

// A database function can answer 401 to a write that is committed. Such a write
// is made once, and the run says that it may have been made; only the gateway's
// refusal of the key sends it again.
func TestSupabaseOAuthNeverRepeatsAWriteThatMayHaveBeenMade(t *testing.T) {
	t.Parallel()
	byID := pgConditions(map[string]any{"keyName": "id", "condition": "eq", "keyValue": "1"})
	writes := map[string]map[string]any{
		"create": {"operation": "create", "tableId": "orders", "fieldsUi": pgFields("name", "Once")},
		"update": {"operation": "update", "tableId": "orders", "filters": byID, "fieldsUi": pgFields("name", "Once")},
		"delete": {"operation": "delete", "tableId": "orders", "filters": byID},
	}
	body := func(header, text string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			if name, value, found := strings.Cut(header, ": "); found {
				w.Header().Set(name, value)
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(text))
		}
	}
	for name, answer := range map[string]func(http.ResponseWriter){
		"the rows written":           body("", `[{"id":1,"name":"Once"}]`),
		"no body":                    body("", ``),
		"PostgREST's error":          body("", `{"code":"PGRST301","message":"Invalid API key","details":null,"hint":null}`),
		"an error with no code text": body("", `{"code":null,"message":"Invalid API key","details":null,"hint":null}`),
		"PostgREST's headers":        body("Content-Range: */*", `{"message":"Invalid API key"}`),
		"some other text":            body("", `{"message":"Not for you"}`),
		"a page":                     body("", `<h1>Invalid API key</h1>`),
	} {
		for operation, parameters := range writes {
			fake := newFakeSupabase(t)
			pgOrders(fake.project)
			fake.project.override = func(w http.ResponseWriter, _ *http.Request, _ pgCall) bool { answer(w); return true }
			_, err := sbRun(fake.executor(nil), parameters)
			if err == nil || !strings.Contains(err.Error(), "look in the table whether it was made") {
				t.Errorf("%s, %s: error = %v", name, operation, err)
			}
			if sent := len(fake.project.received()); sent != 1 {
				t.Errorf("%s: the %s was sent %d times, want once", name, operation, sent)
			}
			checkNoLeak(t, name, err)
		}
		// A read can be repeated.
		fake := newFakeSupabase(t)
		pgOrders(fake.project)
		var once sync.Once
		fake.project.override = func(w http.ResponseWriter, _ *http.Request, _ pgCall) (answered bool) {
			once.Do(func() { answer(w); answered = true })
			return answered
		}
		if rows, err := sbRun(fake.executor(nil), sbList); err != nil || len(rows) != 2 {
			t.Errorf("%s: a read = %v, %v", name, rows, err)
		}
	}

	// The gateway's refusals, in the words Supabase has for them.
	for _, message := range []string{"Invalid API key", "No API key found in request", "Legacy API keys are disabled"} {
		for operation, parameters := range writes {
			fake := newFakeSupabase(t)
			pgOrders(fake.project)
			var once sync.Once
			fake.project.override = func(w http.ResponseWriter, _ *http.Request, _ pgCall) (answered bool) {
				once.Do(func() { gatewayRefusal(w, message); answered = true })
				return answered
			}
			if rows, err := sbRun(fake.executor(nil), parameters); err != nil || len(rows) != 1 {
				t.Errorf("%q, %s = %v, %v, want it sent again", message, operation, rows, err)
			}
		}
	}

	// After a refusal it could not read, the next request has the new key.
	fake := newFakeSupabase(t)
	pgOrders(fake.project)
	executor := fake.executor(nil)
	if _, err := sbRun(executor, sbList); err != nil {
		t.Fatal(err)
	}
	fake.replaceKey("sb_secret_the_new_one_11111")
	fake.project.override = func(w http.ResponseWriter, r *http.Request, _ pgCall) bool {
		if r.Header.Get("apikey") != pgKey {
			return false
		}
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	if _, err := sbRun(executor, writes["create"]); err == nil {
		t.Error("an unclear refusal of a write is no error")
	}
	if rows, err := sbRun(executor, writes["create"]); err != nil || len(rows) != 1 {
		t.Errorf("the next write = %v, %v, want the new key used", rows, err)
	}
}

// compileSupabase compiles a trigger and a Supabase node.
func compileSupabase(t *testing.T, parameters map[string]any, attached ...string) error {
	t.Helper()
	credentials := map[string]string{}
	for _, credentialType := range attached {
		credentials[credentialType] = "cred"
	}
	_, err := workflow.Compile(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "wf", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "rows", Name: "Rows", Type: nodes.SupabaseNodeType, TypeVersion: workflow.V(1),
				Parameters: withParams(sbList, parameters), Credentials: credentials},
		},
		Connections: []workflow.Connection{ragEdge("c", workflow.ConnectionMain, "trigger", "main", "rows", "main")},
	}, aiRegistry(t))
	return err
}

// A sign-in an expression chooses is known when the node runs, so one attached
// credential of either type is enough to compile. A fixed one needs its own.
func TestASupabaseSignInFromAnExpressionCompilesWithEitherCredential(t *testing.T) {
	t.Parallel()
	const key, account = nodes.SupabaseCredentialType, nodes.SupabaseOAuthCredentialType
	computed := formExpression("{{ 'secretKey' }}")
	for _, test := range []struct {
		name       string
		parameters map[string]any
		attached   []string
		want       string
	}{
		{"computed, a key", map[string]any{"authentication": computed}, []string{key}, ""},
		{"computed, an account", map[string]any{"authentication": computed, "projectRef": sbRef}, []string{account}, ""},
		{"computed, both", map[string]any{"authentication": computed, "projectRef": sbRef}, []string{key, account}, ""},
		{"computed, none", map[string]any{"authentication": computed}, nil, "attach the credential it chooses"},
		{"nothing stored, a key", nil, []string{key}, ""},
		{"nothing stored, none", nil, nil, "requires a supabaseApi credential"},
		{"a key, none", map[string]any{"authentication": "secretKey"}, nil, "requires a supabaseApi credential"},
		{"a key, an account", map[string]any{"authentication": "secretKey"}, []string{account}, "requires a supabaseApi credential"},
		{"an account", map[string]any{"authentication": "oAuth2", "projectRef": sbRef}, []string{account}, ""},
		{"an account, none", map[string]any{"authentication": "oAuth2", "projectRef": sbRef}, nil, "requires a supabaseOAuth2Api credential"},
		{"an account, a key", map[string]any{"authentication": "oAuth2", "projectRef": sbRef}, []string{key}, "requires a supabaseOAuth2Api credential"},
		{"an account with no project", map[string]any{"authentication": "oAuth2"}, []string{account}, "projectRef is required"},
		{"another type", map[string]any{"authentication": computed}, []string{key, "httpBearerAuth"}, "does not use"},
	} {
		err := compileSupabase(t, test.parameters, test.attached...)
		if test.want == "" && err != nil {
			t.Errorf("%s: %v", test.name, err)
		}
		if test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
		}
	}

	// The run names the credential its choice lacks.
	fake := newFakeSupabase(t)
	ir := sbIR(sbList)
	ir.Parameters["authentication"] = formExpression("{{ $json.how }}")
	ir.Credentials = map[string]string{key: "supa"}
	_, err := fake.executor(nil).Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"how": "oAuth2"}}}}, sbRunRequest(sbToken, "tenant-a"))
	if err == nil || !strings.Contains(err.Error(), "no supabaseOAuth2Api credential is attached") || len(fake.seen()) != 0 {
		t.Errorf("the run = %v after %d requests", err, len(fake.seen()))
	}
}
