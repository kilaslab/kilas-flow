package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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
