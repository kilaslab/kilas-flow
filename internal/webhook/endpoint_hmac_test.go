package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func signBody(secret, stamp, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "." + body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// signedEndpoint activates POST /v1/hooks authenticated by an HMAC
// signature, bound to the credential id given, and returns its router and
// base path.
func (h harness) signedEndpoint(t *testing.T, credentialID string) (http.Handler, string) {
	t.Helper()
	document := endpointDocument("Signed hooks", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/hooks", "authentication": "hmacAuth",
	}, respondNode(`{{ JSON.stringify({ got: $json.body.event }) }}`, 202))
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": credentialID}
	h.activate(t, document)
	return h.endpointServer(t)
}

func (h harness) hmacCredential(t *testing.T, tenant repository.TenantScope, secret string) string {
	t.Helper()
	credential, err := h.credentials.Create(context.Background(), tenant, credentials.Record{
		Name: "Signer", Type: "hmacAuth", Fields: map[string]string{
			"secret": secret, "signatureHeader": "X-Signature", "algorithm": "sha256",
			"timestampHeader": "X-Signature-Timestamp", "tolerance": "300",
		},
	})
	if err != nil {
		t.Fatalf("Create() credential error = %v", err)
	}
	return credential.ID
}

// The whole path: a request signed over "<timestamp>.<body>" runs the
// workflow, which reads the same body; an unsigned or re-signed one never
// starts a run.
func TestAPIEndpointVerifiesAnHMACSignatureEndToEnd(t *testing.T) {
	h := newHarness(t)
	const secret = "endpoint-signing-secret-93"
	router, base := h.signedEndpoint(t, h.hmacCredential(t, h.tenant, secret))

	body := `{"event":"invoice.paid"}`
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
	request.Header.Set("X-Signature", signBody(secret, stamp, body))
	request.Header.Set("X-Signature-Timestamp", stamp)
	recorder := h.serveWhileDraining(router, request)
	if recorder.Code != http.StatusAccepted || strings.TrimSpace(recorder.Body.String()) != `{"got":"invoice.paid"}` {
		t.Fatalf("signed request = %d %s, want 202 {\"got\":\"invoice.paid\"}", recorder.Code, recorder.Body)
	}
	runs := h.queuedCount()

	stale := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	for name, headers := range map[string]map[string]string{
		"unsigned":            {"X-Signature-Timestamp": stamp},
		"signed with a guess": {"X-Signature": signBody("guess", stamp, body), "X-Signature-Timestamp": stamp},
		"replayed later":      {"X-Signature": signBody(secret, stale, body), "X-Signature-Timestamp": stale},
	} {
		request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
		for header, value := range headers {
			request.Header.Set(header, value)
		}
		recorder := h.serveWhileDraining(router, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s, want 401", name, recorder.Code, recorder.Body)
		}
		if strings.Contains(recorder.Body.String(), secret) {
			t.Errorf("%s: the refusal carries the secret", name)
		}
	}
	if h.queuedCount() != runs {
		t.Errorf("a refused request queued a run (%d queued, want %d)", h.queuedCount(), runs)
	}
}

// A credential stays in its workspace: an endpoint cannot be activated on
// another workspace's signing credential, and that workspace's secret signs
// nothing on an endpoint here.
func TestAPIEndpointHMACCredentialStaysInItsWorkspace(t *testing.T) {
	h := newHarness(t)
	const theirSecret = "the-other-workspaces-secret"
	theirs := h.hmacCredential(t, repository.TenantScope{ID: "tenant-b"}, theirSecret)

	document := endpointDocument("Borrowed signer", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/borrowed", "authentication": "hmacAuth",
	}, respondNode(`{}`, 200))
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": theirs}
	stored, err := h.workflows.SaveDraft(context.Background(), h.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := h.workflows.Activate(context.Background(), h.tenant, stored.ID, h.registry); err == nil || !strings.Contains(err.Error(), "does not exist in this workspace") {
		t.Fatalf("Activate() on another workspace's credential = %v, want a refusal saying it is not in this workspace", err)
	}

	router, base := h.signedEndpoint(t, h.hmacCredential(t, h.tenant, "this-workspaces-secret"))
	body := `{"event":"x"}`
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
	request.Header.Set("X-Signature", signBody(theirSecret, stamp, body))
	request.Header.Set("X-Signature-Timestamp", stamp)
	if recorder := h.serveWhileDraining(router, request); recorder.Code != http.StatusUnauthorized {
		t.Errorf("a request signed with another workspace's secret = %d %s, want 401", recorder.Code, recorder.Body)
	}
}

// A signing credential deleted after activation leaves the endpoint closed:
// with nothing to verify against, a request is refused rather than let in.
func TestAPIEndpointHMACIsClosedWhenItsCredentialIsGone(t *testing.T) {
	h := newHarness(t)
	const secret = "soon-deleted-secret"
	credentialID := h.hmacCredential(t, h.tenant, secret)
	router, base := h.signedEndpoint(t, credentialID)
	if err := h.credentials.Delete(context.Background(), h.tenant, credentialID); err != nil {
		t.Skipf("the store keeps a credential an active workflow uses: %v", err)
	}

	body := `{"event":"x"}`
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
	request.Header.Set("X-Signature", signBody(secret, stamp, body))
	request.Header.Set("X-Signature-Timestamp", stamp)
	if recorder := h.serveWhileDraining(router, request); recorder.Code != http.StatusInternalServerError {
		t.Errorf("a request to an endpoint whose credential is gone = %d %s, want 500", recorder.Code, recorder.Body)
	}
}

// A credential of another type under the hmacAuth key is a misconfiguration:
// a JWT secret is not a signing secret.
func TestAPIEndpointHMACRefusesACredentialOfAnotherType(t *testing.T) {
	h := newHarness(t)
	jwtCredential, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "JWT", Type: "jwtAuth", Fields: map[string]string{"keyType": "passphrase", "secret": "s", "algorithm": "HS256"},
	})
	if err != nil {
		t.Fatalf("Create() credential error = %v", err)
	}
	router, base := h.signedEndpoint(t, jwtCredential.ID)

	body := `{}`
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
	request.Header.Set("X-Signature", signBody("s", stamp, body))
	request.Header.Set("X-Signature-Timestamp", stamp)
	if recorder := h.serveWhileDraining(router, request); recorder.Code != http.StatusInternalServerError {
		t.Errorf("a jwtAuth credential under hmacAuth = %d, want 500", recorder.Code)
	}
}

// An endpoint that signs with HMAC cannot be activated without its
// credential, like every other credential mode.
func TestAPIEndpointHMACNeedsItsCredentialToActivate(t *testing.T) {
	h := newHarness(t)
	document := endpointDocument("Unsigned", map[string]any{
		"method": http.MethodPost, "version": "v1", "path": "/hooks", "authentication": "hmacAuth",
	}, respondNode(`{}`, 200))
	stored, err := h.workflows.SaveDraft(context.Background(), h.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := h.workflows.Activate(context.Background(), h.tenant, stored.ID, h.registry); err == nil || !strings.Contains(err.Error(), "hmacAuth") {
		t.Errorf("Activate() error = %v, want one naming the missing hmacAuth credential", err)
	}
}

// A timestamped signature is one request. Sent again inside the window it is
// answered as a duplicate and runs nothing; a new timestamp or a new body is
// a new request and runs as usual.
func TestAPIEndpointRunsATimestampedSignatureOnce(t *testing.T) {
	h := newHarness(t)
	const secret = "replay-guard-secret-51"
	router, base := h.signedEndpoint(t, h.hmacCredential(t, h.tenant, secret))
	send := func(stamp, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
		request.Header.Set("X-Signature", signBody(secret, stamp, body))
		request.Header.Set("X-Signature-Timestamp", stamp)
		return h.serveWhileDraining(router, request)
	}

	now := time.Now()
	stamp := strconv.FormatInt(now.Unix(), 10)
	body := `{"event":"invoice.paid"}`
	if first := send(stamp, body); first.Code != http.StatusAccepted || strings.TrimSpace(first.Body.String()) != `{"got":"invoice.paid"}` {
		t.Fatalf("first signed request = %d %s, want 202 {\"got\":\"invoice.paid\"}", first.Code, first.Body)
	}
	runs := h.queuedCount()

	replay := send(stamp, body)
	if replay.Code == http.StatusUnauthorized || replay.Code >= 500 {
		t.Fatalf("replayed request = %d %s, want a duplicate answer", replay.Code, replay.Body)
	}
	if !strings.Contains(replay.Body.String(), `"duplicate":true`) || strings.Contains(replay.Body.String(), "invoice.paid") {
		t.Errorf("replayed request answered %s, want a duplicate marker and not the workflow's answer", replay.Body)
	}
	if h.queuedCount() != runs {
		t.Fatalf("the replay queued a run (%d queued, want %d)", h.queuedCount(), runs)
	}

	next := strconv.FormatInt(now.Add(time.Second).Unix(), 10)
	if fresh := send(next, body); fresh.Code != http.StatusAccepted {
		t.Errorf("the same body under a new timestamp = %d %s, want 202", fresh.Code, fresh.Body)
	}
	if other := send(stamp, `{"event":"invoice.voided"}`); other.Code != http.StatusAccepted || !strings.Contains(other.Body.String(), "invoice.voided") {
		t.Errorf("a new body under the same timestamp = %d %s, want 202 with its own answer", other.Code, other.Body)
	}
	if h.queuedCount() != runs+2 {
		t.Errorf("queued %d runs, want %d: each new request runs once", h.queuedCount(), runs+2)
	}
}

// A body-only signature carries nothing that tells two identical messages
// apart, so both run: collapsing them would drop a genuine second event.
func TestAPIEndpointRunsEachBodyOnlySignature(t *testing.T) {
	h := newHarness(t)
	const secret = "body-only-secret-17"
	credential, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "GitHub-style signer", Type: "hmacAuth", Fields: map[string]string{
			"secret": secret, "signatureHeader": "X-Hub-Signature-256", "algorithm": "sha256",
		},
	})
	if err != nil {
		t.Fatalf("Create() credential error = %v", err)
	}
	router, base := h.signedEndpoint(t, credential.ID)
	body := `{"event":"push"}`
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	runs := h.queuedCount()
	for attempt := 1; attempt <= 2; attempt++ {
		request := httptest.NewRequest(http.MethodPost, base+"/v1/hooks", strings.NewReader(body))
		request.Header.Set("X-Hub-Signature-256", signature)
		if recorder := h.serveWhileDraining(router, request); recorder.Code != http.StatusAccepted {
			t.Fatalf("attempt %d = %d %s, want 202", attempt, recorder.Code, recorder.Body)
		}
	}
	if h.queuedCount() != runs+2 {
		t.Errorf("queued %d runs, want %d", h.queuedCount(), runs+2)
	}
}

// signedSender sends one request to the signed endpoint, signed over the
// timestamp and body, with the header text given by sign.
type signedSender func(target, stamp, body string, sign func(string) string) *httptest.ResponseRecorder

func (h harness) signedSender(router http.Handler, base, secret string) signedSender {
	return func(target, stamp, body string, sign func(string) string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, base+target, strings.NewReader(body))
		request.Header.Set("X-Signature", sign(signBody(secret, stamp, body)))
		request.Header.Set("X-Signature-Timestamp", stamp)
		return h.serveWhileDraining(router, request)
	}
}

func asSigned(header string) string { return header }

// The method, path and query are not signed. With a body, the signature
// covers what the workflow acts on, so replaying it under another query is
// still a replay. With an empty body the signature covers only the timestamp,
// and two genuine calls in the same second differ only by address: both run,
// while respelling one is still a replay.
func TestAPIEndpointTellsSignedRequestsApartOnlyWhereTheBodyCannot(t *testing.T) {
	h := newHarness(t)
	const secret = "address-guard-secret-08"
	router, base := h.signedEndpoint(t, h.hmacCredential(t, h.tenant, secret))
	send := h.signedSender(router, base, secret)
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	duplicate := func(label string, recorder *httptest.ResponseRecorder) {
		t.Helper()
		if recorder.Code != http.StatusOK && recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"duplicate":true`) {
			t.Errorf("%s = %d %s, want a duplicate answer", label, recorder.Code, recorder.Body)
		}
	}

	const body = `{"event":"order.synced"}`
	runs := h.queuedCount()
	if first := send("/v1/hooks", stamp, body, asSigned); first.Code != http.StatusAccepted {
		t.Fatalf("the first request = %d %s, want 202", first.Code, first.Body)
	}
	duplicate("the same request under an added query", send("/v1/hooks?x=1", stamp, body, asSigned))
	duplicate("the same request with an upper-case header", send("/v1/hooks", stamp, body, strings.ToUpper))
	if h.queuedCount() != runs+1 {
		t.Fatalf("queued %d runs, want %d: a replay with a body ran again", h.queuedCount(), runs+1)
	}

	for _, target := range []string{"/v1/hooks?shop=1&page=2", "/v1/hooks?shop=2&page=2"} {
		if recorder := send(target, stamp, "", asSigned); recorder.Code != http.StatusAccepted {
			t.Fatalf("an empty body to %s = %d %s, want 202: a different address is a different call", target, recorder.Code, recorder.Body)
		}
	}
	duplicate("an empty-body request with its query reordered", send("/v1/hooks?page=2&shop=1", stamp, "", asSigned))
	if h.queuedCount() != runs+3 {
		t.Errorf("queued %d runs, want %d", h.queuedCount(), runs+3)
	}
}

// A request whose run could not be queued has not run, so the sender's retry
// of exactly that request must run rather than be called a duplicate.
func TestAPIEndpointRunsASignedRetryAfterQueueingFailed(t *testing.T) {
	h := newHarness(t)
	const secret = "queue-failure-secret-62"
	router, base := h.signedEndpoint(t, h.hmacCredential(t, h.tenant, secret))
	send := h.signedSender(router, base, secret)
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	const body = `{"event":"invoice.paid"}`

	h.runner.fails = errors.New("the queue is unavailable")
	if first := send("/v1/hooks", stamp, body, asSigned); first.Code < 500 {
		t.Fatalf("a request whose run could not be queued = %d %s, want a server error", first.Code, first.Body)
	}
	runs := h.queuedCount()
	retry := send("/v1/hooks", stamp, body, asSigned)
	if retry.Code != http.StatusAccepted || !strings.Contains(retry.Body.String(), "invoice.paid") {
		t.Fatalf("the retry = %d %s, want 202 with the workflow's answer", retry.Code, retry.Body)
	}
	if h.queuedCount() != runs+1 {
		t.Errorf("queued %d runs, want %d", h.queuedCount(), runs+1)
	}
	if again := send("/v1/hooks", stamp, body, asSigned); !strings.Contains(again.Body.String(), `"duplicate":true`) {
		t.Errorf("a replay of the request that ran = %d %s, want a duplicate answer", again.Code, again.Body)
	}
}

// When the replay guard cannot be checked the request is refused, not run:
// failing open would let a captured request run twice.
func TestAPIEndpointRefusesASignedRequestItCannotCheckForReplay(t *testing.T) {
	h := newHarness(t)
	const secret = "claim-outage-secret-44"
	router, base := h.signedEndpoint(t, h.hmacCredential(t, h.tenant, secret))
	send := h.signedSender(router, base, secret)
	if err := h.db.Exec(`DROP TABLE webhook_deliveries`).Error; err != nil {
		t.Fatalf("drop the claim table: %v", err)
	}

	runs := h.queuedCount()
	recorder := send("/v1/hooks", strconv.FormatInt(time.Now().Unix(), 10), `{"event":"invoice.paid"}`, asSigned)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Errorf("a signed request with no replay check = %d %s, want 503", recorder.Code, recorder.Body)
	}
	if h.queuedCount() != runs {
		t.Errorf("a request that could not be checked queued a run (%d queued, want %d)", h.queuedCount(), runs)
	}
}

// With Signed Content set to the request, a signature opens the one method and
// target it was made for: the same signature under an added query is refused
// before anything queues, the exact request again is a duplicate, and an empty
// body is a call of its own at each address.
func TestAPIEndpointSignedOverTheRequestOpensOneAddress(t *testing.T) {
	h := newHarness(t)
	const secret = "request-signing-secret-41"
	credential, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "Request signer", Type: "hmacAuth", Fields: map[string]string{
			"secret": secret, "signatureHeader": "X-Signature", "algorithm": "sha256",
			"timestampHeader": "X-Signature-Timestamp", "tolerance": "300", "signedContent": "request",
		},
	})
	if err != nil {
		t.Fatalf("Create() credential error = %v", err)
	}
	router, base := h.signedEndpoint(t, credential.ID)
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	sign := func(target, body string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(stamp + "\nPOST\n" + base + target + "\n" + body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	send := func(target, body, signature string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, base+target, strings.NewReader(body))
		request.Header.Set("X-Signature", signature)
		request.Header.Set("X-Signature-Timestamp", stamp)
		return h.serveWhileDraining(router, request)
	}

	const body = `{"event":"order.synced"}`
	runs := h.queuedCount()
	signature := sign("/v1/hooks?shop=1", body)
	if first := send("/v1/hooks?shop=1", body, signature); first.Code != http.StatusAccepted {
		t.Fatalf("the signed request = %d %s, want 202", first.Code, first.Body)
	}
	if moved := send("/v1/hooks?shop=2", body, signature); moved.Code != http.StatusUnauthorized {
		t.Errorf("the signature under another query = %d %s, want 401", moved.Code, moved.Body)
	}
	if again := send("/v1/hooks?shop=1", body, signature); !strings.Contains(again.Body.String(), `"duplicate":true`) {
		t.Errorf("the exact request again = %d %s, want a duplicate answer", again.Code, again.Body)
	}
	for _, target := range []string{"/v1/hooks?shop=1", "/v1/hooks?shop=2"} {
		if recorder := send(target, "", sign(target, "")); recorder.Code != http.StatusAccepted {
			t.Errorf("an empty body to %s = %d %s, want 202", target, recorder.Code, recorder.Body)
		}
	}
	if h.queuedCount() != runs+3 {
		t.Errorf("queued %d runs, want %d", h.queuedCount(), runs+3)
	}
}
