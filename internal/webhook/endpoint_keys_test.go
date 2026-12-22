package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/nodes"
)

// withEndpointKeys turns on apiKey authentication for the harness's handler,
// over the harness's own database, and returns the key store.
func (h harness) withEndpointKeys(t *testing.T) *repository.GORMEndpointKeyStore {
	t.Helper()
	store := repository.NewEndpointKeyStore(h.db.DB)
	h.handler.(*webhook.Handler).WithEndpointKeys(store, nil)
	return store
}

func (h harness) mintKey(t *testing.T, store *repository.GORMEndpointKeyStore, tenant repository.TenantScope, spec repository.EndpointKeySpec) string {
	t.Helper()
	_, token, err := store.CreateEndpointKey(context.Background(), tenant, spec)
	if err != nil {
		t.Fatalf("CreateEndpointKey(%s) error = %v", spec.Name, err)
	}
	return token
}

func problemDetail(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not a problem document: %v", recorder.Body, err)
	}
	return body
}

// An endpoint set to API key answers a caller holding one of its workspace's
// keys, in either header, tells the workflow which key it was, and never lets
// the key itself reach the run. Every other caller is a 401 that queues
// nothing and says the same thing whatever was wrong with the key.
func TestAPIEndpointAcceptsOnlyItsWorkspacesKeys(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users/:id", "authentication": nodes.EndpointAuthAPIKey,
	}, respondNode(`{{ JSON.stringify({ id: $json.params.id, caller: $json.apiKey.name, sent: $json.headers['x-api-key'] || $json.headers['authorization'] }) }}`, 200)))
	router, base := h.endpointServer(t)

	partner := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "Partner A"})
	revoked := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "Old"})
	listed, _ := keys.ListEndpointKeys(context.Background(), h.tenant)
	for _, key := range listed {
		if key.Name == "Old" {
			if err := keys.DeleteEndpointKey(context.Background(), h.tenant, key.ID); err != nil {
				t.Fatalf("DeleteEndpointKey() error = %v", err)
			}
		}
	}
	stranger := h.mintKey(t, keys, repository.TenantScope{ID: "another-workspace"}, repository.EndpointKeySpec{Name: "Theirs"})
	second := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "Partner B"})
	prefix, secret, _ := auth.SplitEndpointKey(partner)
	_, secondSecret, _ := auth.SplitEndpointKey(second)

	for name, header := range map[string]http.Header{
		"no key":                         {},
		"a wrong secret":                 {"X-Api-Key": {auth.EndpointKeyVersion + "_" + prefix + "_" + strings.Repeat("x", len(secret))}},
		"a revoked key":                  {"X-Api-Key": {revoked}},
		"another workspace's key":        {"X-Api-Key": {stranger}},
		"the key as a management key":    {"Authorization": {"Bearer " + auth.KeyVersion + "_" + prefix + "_" + secret}},
		"the key under another scheme":   {"Authorization": {"Basic " + partner}},
		"an empty bearer":                {"Authorization": {"Bearer  "}},
		"the key in the query, not sent": {},
	} {
		t.Run(name, func(t *testing.T) {
			target := base + "/v1/users/42"
			if name == "the key in the query, not sent" {
				target += "?api_key=" + partner
			}
			request := httptest.NewRequest(http.MethodGet, target, nil)
			request.Header = header
			queued := h.queuedCount()
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d (%s), want 401", recorder.Code, recorder.Body)
			}
			if got := recorder.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Bearer") {
				t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", got)
			}
			if h.queuedCount() != queued {
				t.Error("a refused caller queued a run")
			}
			detail, _ := problemDetail(t, recorder)["detail"].(string)
			if strings.Contains(detail, "revoked") || strings.Contains(detail, "workspace") || strings.Contains(detail, prefix) {
				t.Errorf("detail %q says why the key was refused", detail)
			}
		})
	}

	for name, header := range map[string]http.Header{
		"X-API-Key":            {"X-Api-Key": {partner}},
		"Authorization Bearer": {"Authorization": {"bearer " + partner}},
		// X-API-Key wins, and the second key, sent but unused, is withheld
		// from the run too.
		"X-API-Key beside another key": {"X-Api-Key": {partner}, "Authorization": {"Bearer " + second}},
	} {
		t.Run("accepted in "+name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, base+"/v1/users/42", nil)
			request.Header = header
			recorder := h.serveWhileDraining(router, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d (%s), want 200", recorder.Code, recorder.Body)
			}
			var body map[string]any
			_ = json.Unmarshal(recorder.Body.Bytes(), &body)
			if body["id"] != "42" || body["caller"] != "Partner A" || body["sent"] != execution.RedactedValue {
				t.Fatalf("body = %#v, want id 42, caller Partner A and the key withheld", body)
			}
			record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			stored, _ := json.Marshal(record)
			if strings.Contains(string(stored), secret) || strings.Contains(string(stored), secondSecret) {
				t.Fatal("the stored run holds a key's secret")
			}
		})
	}
}

// An endpoint that checks no key still never hands one to its workflow. A host
// often sends its workspace key on every call; the workflow behind an
// endpoint without key auth would otherwise see a key that opens every key
// endpoint of the workspace. Other values in the same headers pass untouched.
func TestAnEndpointWithoutKeyAuthNeverSeesAKey(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	h.activate(t, endpointDocument("Open", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/open",
	}, respondNode(`{{ JSON.stringify({ key: $json.headers['x-api-key'] || '', authorization: $json.headers['authorization'] || '', caller: $json.apiKey ? 'known' : 'none' }) }}`, 200)))
	router, base := h.endpointServer(t)
	token := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "Host"})
	_, secret, _ := auth.SplitEndpointKey(token)

	for name, c := range map[string]struct {
		header             http.Header
		key, authorization string
	}{
		"key in X-API-Key":       {http.Header{"X-Api-Key": {token}}, execution.RedactedValue, ""},
		"key as a bearer":        {http.Header{"Authorization": {"Bearer " + token}}, "", execution.RedactedValue},
		"a revoked-looking key":  {http.Header{"X-Api-Key": {auth.EndpointKeyVersion + "_nope_nope"}}, execution.RedactedValue, ""},
		"another bearer is kept": {http.Header{"Authorization": {"Bearer some-partner-token"}}, "", "Bearer some-partner-token"},
		"another X-API-Key kept": {http.Header{"X-Api-Key": {"partner-123"}}, "partner-123", ""},
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, base+"/v1/open", nil)
			request.Header = c.header
			recorder := h.serveWhileDraining(router, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d (%s), want 200", recorder.Code, recorder.Body)
			}
			var body map[string]any
			_ = json.Unmarshal(recorder.Body.Bytes(), &body)
			if body["key"] != c.key || body["authorization"] != c.authorization || body["caller"] != "none" {
				t.Fatalf("body = %#v, want key %q, authorization %q and no caller", body, c.key, c.authorization)
			}
			record, err := h.runtime.Get(context.Background(), h.tenant, h.lastExecution(t))
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if stored, _ := json.Marshal(record); strings.Contains(string(stored), secret) {
				t.Fatal("the stored run holds the key's secret")
			}
		})
	}
}

// A key scoped to some endpoints is refused the others with 403, and keeps
// its access when an endpoint's parameter is renamed.
func TestAScopedEndpointKeyCallsOnlyItsEndpoints(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	h.activate(t, endpointDocument("Read", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users/:userId", "authentication": nodes.EndpointAuthAPIKey,
		"responseMode": nodes.ResponseModeImmediate,
	}))
	h.activate(t, endpointDocument("Delete", map[string]any{
		"method": http.MethodDelete, "version": "v1", "path": "/users/:userId", "authentication": nodes.EndpointAuthAPIKey,
		"responseMode": nodes.ResponseModeImmediate,
	}))
	router, base := h.endpointServer(t)
	reader := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "reader", Endpoints: []string{"GET /v1/users/:id"}})

	call := func(method string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, base+"/v1/users/7", nil)
		request.Header.Set("X-API-Key", reader)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	if recorder := call(http.MethodGet); recorder.Code != http.StatusOK {
		t.Fatalf("GET = %d (%s), want 200: the scope names this endpoint under another parameter name", recorder.Code, recorder.Body)
	}
	queued := h.queuedCount()
	recorder := call(http.MethodDelete)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("DELETE = %d (%s), want 403", recorder.Code, recorder.Body)
	}
	if h.queuedCount() != queued {
		t.Error("a key outside its scope queued a run")
	}
	// HEAD is served by the GET endpoint, and so by the GET scope.
	if recorder := call(http.MethodHead); recorder.Code != http.StatusOK {
		t.Fatalf("HEAD = %d, want 200 under the GET scope", recorder.Code)
	}
}

// A key's own limit spans every endpoint it calls and is its own: one key
// running out leaves another key's allowance alone.
func TestAnEndpointKeysRateLimitIsItsOwn(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	for _, path := range []string{"/a", "/b"} {
		h.activate(t, endpointDocument("Endpoint "+path, map[string]any{
			"method": http.MethodGet, "version": "v1", "path": path, "authentication": nodes.EndpointAuthAPIKey,
			"responseMode": nodes.ResponseModeImmediate,
		}))
	}
	router, base := h.endpointServer(t)
	limited := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "limited", RateLimitPerMinute: 2})
	unlimited := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "unlimited"})

	call := func(path, key string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, base+"/v1"+path, nil)
		request.Header.Set("X-API-Key", key)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	if first, second := call("/a", limited), call("/b", limited); first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("first two calls = %d, %d; want 200, 200", first.Code, second.Code)
	}
	queued := h.queuedCount()
	third := call("/a", limited)
	if third.Code != http.StatusTooManyRequests {
		t.Fatalf("third call = %d (%s), want 429 across both endpoints", third.Code, third.Body)
	}
	if third.Header().Get("Retry-After") == "" || problemDetail(t, third)["code"] != "rate_limited" {
		t.Errorf("429 = %v %s, want Retry-After and code rate_limited", third.Header(), third.Body)
	}
	if h.queuedCount() != queued {
		t.Error("a throttled call queued a run")
	}
	for index := 0; index < 5; index++ {
		if recorder := call("/a", unlimited); recorder.Code != http.StatusOK {
			t.Fatalf("unlimited key call %d = %d, want 200", index, recorder.Code)
		}
	}
}

// An endpoint's own limit counts each caller apart: by address when the
// endpoint takes no key, by key when it does.
func TestAnEndpointsRateLimitCountsEachCaller(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	h.activate(t, endpointDocument("Open", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/open", "responseMode": nodes.ResponseModeImmediate,
		"options": map[string]any{"rateLimit": float64(1)},
	}))
	h.activate(t, endpointDocument("Keyed", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/keyed", "responseMode": nodes.ResponseModeImmediate,
		"authentication": nodes.EndpointAuthAPIKey, "options": map[string]any{"rateLimit": float64(1)},
	}))
	router, base := h.endpointServer(t)

	from := func(path, address, key string) int {
		request := httptest.NewRequest(http.MethodGet, base+"/v1"+path, nil)
		request.RemoteAddr = address + ":4000"
		if key != "" {
			request.Header.Set("X-API-Key", key)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if got := from("/open", "203.0.113.1", ""); got != http.StatusOK {
		t.Fatalf("first caller = %d, want 200", got)
	}
	if got := from("/open", "203.0.113.1", ""); got != http.StatusTooManyRequests {
		t.Fatalf("first caller again = %d, want 429", got)
	}
	if got := from("/open", "203.0.113.2", ""); got != http.StatusOK {
		t.Fatalf("second caller = %d, want 200: the limit is per caller", got)
	}

	// IPv6 callers count by /64: another address in the same /64 is the same
	// caller, the next /64 is another, and an IPv4 address written as IPv6
	// is the IPv4 caller.
	from6 := func(address string) int {
		request := httptest.NewRequest(http.MethodGet, base+"/v1/open", nil)
		request.RemoteAddr = "[" + address + "]:4000"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if got := from6("2001:db8:1:2::1"); got != http.StatusOK {
		t.Fatalf("first IPv6 caller = %d, want 200", got)
	}
	if got := from6("2001:db8:1:2:ffff::9"); got != http.StatusTooManyRequests {
		t.Fatalf("another address in the same /64 = %d, want 429", got)
	}
	if got := from6("2001:db8:1:3::1"); got != http.StatusOK {
		t.Fatalf("the next /64 = %d, want 200", got)
	}
	if got := from6("::ffff:203.0.113.2"); got != http.StatusTooManyRequests {
		t.Fatalf("203.0.113.2 written as IPv6 = %d, want 429: it already spent its call", got)
	}

	first := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "first"})
	second := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "second"})
	if got := from("/keyed", "203.0.113.9", first); got != http.StatusOK {
		t.Fatalf("first key = %d, want 200", got)
	}
	if got := from("/keyed", "203.0.113.9", first); got != http.StatusTooManyRequests {
		t.Fatalf("first key again = %d, want 429", got)
	}
	// The same address with another key is another caller.
	if got := from("/keyed", "203.0.113.9", second); got != http.StatusOK {
		t.Fatalf("second key from the same address = %d, want 200", got)
	}
}

// A deployment that never wired the key store refuses an apiKey endpoint's
// every caller rather than serving it open.
func TestAnAPIKeyEndpointWithoutAKeyStoreIsClosed(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Users", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/users", "authentication": nodes.EndpointAuthAPIKey,
		"responseMode": nodes.ResponseModeImmediate,
	}))
	router, base := h.endpointServer(t)
	request := httptest.NewRequest(http.MethodGet, base+"/v1/users", nil)
	request.Header.Set("X-API-Key", "kfk1_aaaaaaaaaaaa_whatever")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusInternalServerError || h.queuedCount() != 0 {
		t.Fatalf("status = %d, queued %d; want 500 and nothing queued", recorder.Code, h.queuedCount())
	}
}

// countingLimiter allows everything and counts what the tenant was charged.
type countingLimiter struct{ spends atomic.Int64 }

func (limiter *countingLimiter) Allow(context.Context, string, string) (bool, time.Duration, error) {
	limiter.spends.Add(1)
	return true, 0, nil
}

// One caller past an open endpoint's limit must not use up the allowance the
// whole workspace shares, so it is counted first. An endpoint key is only known
// once it is verified, after the workspace was charged.
func TestACallerPastAnOpenEndpointsLimitSpendsNoneOfTheWorkspacesAllowance(t *testing.T) {
	for _, test := range []struct {
		name           string
		authentication any
		charged        int64
	}{
		{"open", "none", 1},
		{"authentication never set", nil, 1},
		{"endpoint key", nodes.EndpointAuthAPIKey, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			keys := h.withEndpointKeys(t)
			limiter := &countingLimiter{}
			h.handler.(*webhook.Handler).WithRateLimiter(limiter)
			h.activate(t, endpointDocument("Limited", map[string]any{
				"method": http.MethodGet, "version": "v1", "path": "/limited", "responseMode": nodes.ResponseModeImmediate,
				"authentication": test.authentication,
				"options":        map[string]any{"rateLimit": float64(1), "allowedOrigins": "https://shop.example"},
			}))
			router, base := h.endpointServer(t)
			key := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "caller"})

			for call, want := range []int{http.StatusOK, http.StatusTooManyRequests, http.StatusTooManyRequests} {
				request := httptest.NewRequest(http.MethodGet, base+"/v1/limited", nil)
				request.Header.Set("Origin", "https://shop.example")
				if test.authentication == nodes.EndpointAuthAPIKey {
					request.Header.Set("X-API-Key", key)
				}
				answer := httptest.NewRecorder()
				router.ServeHTTP(answer, request)
				if answer.Code != want {
					t.Fatalf("call %d = %d, want %d (body: %s)", call+1, answer.Code, want, answer.Body)
				}
				// A page on an allowed origin can read the refusal too, and
				// the header is written once.
				if origin := answer.Header().Get("Access-Control-Allow-Origin"); origin != "https://shop.example" {
					t.Errorf("call %d: Access-Control-Allow-Origin = %q", call+1, origin)
				}
				if vary := answer.Header().Values("Vary"); len(vary) != 1 {
					t.Errorf("call %d: Vary = %q, want one value", call+1, vary)
				}
			}
			if got := limiter.spends.Load(); got != test.charged {
				t.Errorf("the workspace was charged %d time(s), want %d", got, test.charged)
			}
		})
	}
}

// Behind a proxy every caller has the proxy's address, so requests refused for
// their signature must not use up the share of the callers who can sign.
func TestRefusedRequestsSpendNoneOfASignedEndpointsCallerLimit(t *testing.T) {
	h := newHarness(t)
	document := endpointDocument("Signed", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/hooks", "responseMode": nodes.ResponseModeImmediate,
		"authentication": "hmacAuth", "options": map[string]any{"rateLimit": float64(1)},
	})
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": h.hmacCredential(t, h.tenant, "s3cret")}
	h.activate(t, document)
	router, base := h.endpointServer(t)

	call := func(secret string) int {
		body, stamp := `{"event":"paid"}`, strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(stamp + "." + body))
		request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
		request.Header.Set("X-Signature-Timestamp", stamp)
		request.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
		answer := httptest.NewRecorder()
		router.ServeHTTP(answer, request)
		return answer.Code
	}
	for range 3 {
		if got := call("wrong"); got != http.StatusUnauthorized {
			t.Fatalf("a wrong signature = %d, want 401", got)
		}
	}
	if got := call("s3cret"); got != http.StatusOK {
		t.Fatalf("the signed call after the refused ones = %d, want 200", got)
	}
}

// A caller the allow-list turns away is refused for that every time, and its
// refusals count toward no limit.
func TestACallerOffTheAllowListIsNotCounted(t *testing.T) {
	h := newHarness(t)
	h.activate(t, endpointDocument("Internal", map[string]any{
		"method": http.MethodGet, "version": "v1", "path": "/internal", "responseMode": nodes.ResponseModeImmediate,
		"options": map[string]any{"rateLimit": float64(1), "ipWhitelist": "10.0.0.0/8"},
	}))
	router, base := h.endpointServer(t)
	for call := range 3 {
		request := httptest.NewRequest(http.MethodGet, base+"/v1/internal", nil)
		request.RemoteAddr = "203.0.113.1:4000"
		answer := httptest.NewRecorder()
		router.ServeHTTP(answer, request)
		if answer.Code != http.StatusForbidden {
			t.Fatalf("call %d = %d, want 403", call+1, answer.Code)
		}
	}
}

// Anyone can call an open endpoint, from as many addresses as they hold. That
// must not switch off the limit of an endpoint that checks who is calling.
func TestAFloodOnAnOpenEndpointLeavesAKeyedEndpointsLimitOn(t *testing.T) {
	h := newHarness(t)
	keys := h.withEndpointKeys(t)
	// Every call is past the workspace's allowance, so the flood queues nothing.
	limiter := &switchLimiter{}
	h.handler.(*webhook.Handler).WithRateLimiter(limiter)
	for path, authentication := range map[string]string{"/open": "none", "/keyed": nodes.EndpointAuthAPIKey} {
		h.activate(t, endpointDocument("Flood "+path[1:], map[string]any{
			"method": http.MethodGet, "version": "v1", "path": path, "responseMode": nodes.ResponseModeImmediate,
			"authentication": authentication, "options": map[string]any{"rateLimit": float64(1)},
		}))
	}
	router, base := h.endpointServer(t)
	call := func(path, address, key string) int {
		request := httptest.NewRequest(http.MethodGet, base+"/v1"+path, nil)
		request.RemoteAddr = address
		request.Header.Set("X-API-Key", key)
		answer := httptest.NewRecorder()
		router.ServeHTTP(answer, request)
		return answer.Code
	}
	for index := range 2_100 {
		call("/open", fmt.Sprintf("10.0.%d.%d:4000", index/250, index%250), "")
	}
	limiter.open.Store(true)
	key := h.mintKey(t, keys, h.tenant, repository.EndpointKeySpec{Name: "caller"})
	if got := call("/keyed", "203.0.113.1:4000", key); got != http.StatusOK {
		t.Fatalf("first keyed call = %d, want 200", got)
	}
	if got := call("/keyed", "203.0.113.1:4000", key); got != http.StatusTooManyRequests {
		t.Fatalf("second keyed call = %d, want 429: the flood switched its limit off", got)
	}
}

// switchLimiter refuses every spend until it is opened.
type switchLimiter struct{ open atomic.Bool }

func (limiter *switchLimiter) Allow(context.Context, string, string) (bool, time.Duration, error) {
	return limiter.open.Load(), time.Second, nil
}
