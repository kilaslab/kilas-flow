package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// signedAt is the instant every signature test judges timestamps against.
var signedAt = time.Unix(1_800_000_000, 0)

func hmacHex(newHash func() hash.Hash, secret, message string) string {
	mac := hmac.New(newHash, []byte(secret))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func hmacFields(overrides map[string]string) map[string]string {
	fields := map[string]string{
		"secret": "shared-secret-7f", "signatureHeader": "X-Signature", "algorithm": "sha256",
		"timestampHeader": "X-Signature-Timestamp", "tolerance": "300",
	}
	for key, value := range overrides {
		fields[key] = value
	}
	return fields
}

func signedRequest(body string, headers map[string]string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "https://api.test/endpoints/h/v1/hooks", strings.NewReader(body))
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	return request
}

func signatureHandler(maxBody int64) *Handler {
	return &Handler{limits: Limits{MaxBodyBytes: maxBody}}
}

func TestHMACSignatureAcceptsWhatTheSenderSigned(t *testing.T) {
	const body = `{"event":"paid","amount":120}`
	stamp := strconv.FormatInt(signedAt.Unix(), 10)
	timed := hmacHex(sha256.New, "shared-secret-7f", stamp+"."+body)

	for name, test := range map[string]struct {
		fields    map[string]string
		signature string
		stamp     string
	}{
		"bare hex":                         {hmacFields(nil), timed, stamp},
		"algorithm prefix":                 {hmacFields(nil), "sha256=" + timed, stamp},
		"upper-case hex and prefix":        {hmacFields(nil), "SHA256=" + strings.ToUpper(timed), stamp},
		"sha512":                           {hmacFields(map[string]string{"algorithm": "sha512"}), "sha512=" + hmacHex(sha512.New, "shared-secret-7f", stamp+"."+body), stamp},
		"body alone when no timestamp":     {hmacFields(map[string]string{"timestampHeader": ""}), hmacHex(sha256.New, "shared-secret-7f", body), ""},
		"just inside the default window":   {hmacFields(nil), hmacHex(sha256.New, "shared-secret-7f", "1799999701."+body), "1799999701"},
		"just inside the window, ahead":    {hmacFields(nil), hmacHex(sha256.New, "shared-secret-7f", "1800000299."+body), "1800000299"},
		"unset algorithm means sha256":     {hmacFields(map[string]string{"algorithm": ""}), timed, stamp},
		"unset tolerance means 300s":       {hmacFields(map[string]string{"tolerance": ""}), hmacHex(sha256.New, "shared-secret-7f", "1799999701."+body), "1799999701"},
		"unset header means X-Signature":   {hmacFields(map[string]string{"signatureHeader": ""}), timed, stamp},
		"a custom header the sender names": {hmacFields(map[string]string{"signatureHeader": "X-Hub-Signature-256"}), timed, stamp},
	} {
		header := test.fields["signatureHeader"]
		if header == "" {
			header = "X-Signature"
		}
		headers := map[string]string{header: test.signature}
		if test.stamp != "" {
			headers["X-Signature-Timestamp"] = test.stamp
		}
		request := signedRequest(body, headers)
		if status, err := signatureHandler(1<<20).verifyHMACSignature(request, test.fields, signedAt); err != nil {
			t.Errorf("%s: refused (%d %v), want accepted", name, status, err)
			continue
		}
		if verifiedHeader(request) != header {
			t.Errorf("%s: the verified signature header is %q, want %q withheld", name, verifiedHeader(request), header)
		}
		// A timestamped signature names its request for the replay guard,
		// remembered for as long as the timestamp could still be accepted; a
		// body-only one names nothing, since two identical bodies may be two
		// genuine events.
		signed, named := signedDeliveryFrom(request)
		switch {
		case test.stamp == "" && named:
			t.Errorf("%s: a body-only signature named its request %q", name, signed.id)
		case test.stamp != "" && !named:
			t.Errorf("%s: a timestamped signature did not name its request", name)
		case named && signed.id != wantSignedID(test.signature):
			// With a body the digest alone names the request, and the prefix
			// and case of the header must not matter: "SHA256=ABC" and "abc"
			// are one request.
			t.Errorf("%s: the request is named %q, want the hash of the lower-case digest", name, signed.id)
		case named && (len(signed.id) > 128 || strings.Contains(signed.id, strings.ToLower(test.signature))):
			t.Errorf("%s: the request is named %q, want a hash that fits the claim column", name, signed.id)
		case named && signed.window != 2*hmacMaxTolerance:
			// Twice the largest tolerance a credential may set, so that
			// raising this one's later cannot reopen a remembered request.
			t.Errorf("%s: remembered for %s, want %s", name, signed.window, 2*hmacMaxTolerance)
		}
		// The body was read to be hashed and must reach the run unchanged.
		if rest, _ := io.ReadAll(request.Body); string(rest) != body {
			t.Errorf("%s: the body left for the run is %q, want %q", name, rest, body)
		}
	}
}

func TestHMACSignatureRefusesEverythingElse(t *testing.T) {
	const body = `{"event":"paid","amount":120}`
	stamp := strconv.FormatInt(signedAt.Unix(), 10)
	good := hmacHex(sha256.New, "shared-secret-7f", stamp+"."+body)

	for name, test := range map[string]struct {
		fields  map[string]string
		body    string
		headers map[string]string
	}{
		"no signature":           {hmacFields(nil), body, map[string]string{"X-Signature-Timestamp": stamp}},
		"no timestamp":           {hmacFields(nil), body, map[string]string{"X-Signature": good}},
		"timestamp not seconds":  {hmacFields(nil), body, map[string]string{"X-Signature": good, "X-Signature-Timestamp": "2026-12-15T10:00:00Z"}},
		"stale":                  {hmacFields(nil), body, map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", "1799999699."+body), "X-Signature-Timestamp": "1799999699"}},
		"from the future":        {hmacFields(nil), body, map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", "1800000301."+body), "X-Signature-Timestamp": "1800000301"}},
		"outside a 60s window":   {hmacFields(map[string]string{"tolerance": "60"}), body, map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", "1799999939."+body), "X-Signature-Timestamp": "1799999939"}},
		"another secret":         {hmacFields(nil), body, map[string]string{"X-Signature": hmacHex(sha256.New, "not-the-secret", stamp+"."+body), "X-Signature-Timestamp": stamp}},
		"a changed body":         {hmacFields(nil), `{"event":"paid","amount":1200}`, map[string]string{"X-Signature": good, "X-Signature-Timestamp": stamp}},
		"a moved timestamp":      {hmacFields(nil), body, map[string]string{"X-Signature": good, "X-Signature-Timestamp": strconv.FormatInt(signedAt.Unix()-1, 10)}},
		"body alone, timed mode": {hmacFields(nil), body, map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", body), "X-Signature-Timestamp": stamp}},
		"the other algorithm":    {hmacFields(nil), body, map[string]string{"X-Signature": hmacHex(sha512.New, "shared-secret-7f", stamp+"."+body), "X-Signature-Timestamp": stamp}},
		"a prefix naming sha512": {hmacFields(nil), body, map[string]string{"X-Signature": "sha512=" + good, "X-Signature-Timestamp": stamp}},
		"a truncated digest":     {hmacFields(nil), body, map[string]string{"X-Signature": good[:32], "X-Signature-Timestamp": stamp}},
		"the wrong header":       {hmacFields(nil), body, map[string]string{"X-Other-Signature": good, "X-Signature-Timestamp": stamp}},
	} {
		status, err := signatureHandler(1<<20).verifyHMACSignature(signedRequest(test.body, test.headers), test.fields, signedAt)
		if err == nil || status != http.StatusUnauthorized {
			t.Errorf("%s: (%d, %v), want 401", name, status, err)
		}
		if err != nil && strings.Contains(err.Error(), "shared-secret-7f") {
			t.Errorf("%s: the refusal names the secret: %v", name, err)
		}
	}
}

// A signature over the body alone is the same for every empty body, so a
// body-only endpoint refuses an empty body even when its signature is right.
// With a timestamp the signature changes with the time, so an empty body is
// fine there.
func TestHMACSignatureOverTheBodyAloneNeedsABody(t *testing.T) {
	bodyOnly := hmacFields(map[string]string{"timestampHeader": ""})
	empty := hmacHex(sha256.New, "shared-secret-7f", "")
	for name, method := range map[string]string{"GET": http.MethodGet, "POST": http.MethodPost, "DELETE": http.MethodDelete} {
		request := httptest.NewRequest(method, "https://api.test/endpoints/h/v1/orders/7?all=1", nil)
		request.Header.Set("X-Signature", "sha256="+empty)
		status, err := signatureHandler(1<<20).verifyHMACSignature(request, bodyOnly, signedAt)
		if err == nil || status != http.StatusUnauthorized {
			t.Errorf("%s with an empty body and the empty body's signature: (%d, %v), want 401", name, status, err)
		}
		if verifiedHeader(request) != "" {
			t.Errorf("%s: a refused request was marked verified", name)
		}
	}

	stamp := strconv.FormatInt(signedAt.Unix(), 10)
	timed := signedRequest("", map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", stamp+"."), "X-Signature-Timestamp": stamp})
	if status, err := signatureHandler(1<<20).verifyHMACSignature(timed, hmacFields(nil), signedAt); err != nil {
		t.Errorf("an empty body signed with a timestamp: refused (%d %v), want accepted", status, err)
	}

	const body = "{}"
	withBody := signedRequest(body, map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", body)})
	if status, err := signatureHandler(1<<20).verifyHMACSignature(withBody, bodyOnly, signedAt); err != nil {
		t.Errorf("a non-empty body signed alone: refused (%d %v), want accepted", status, err)
	}
}

// A credential this server cannot verify with is the endpoint's
// misconfiguration: it is answered 500, never treated as open.
func TestHMACSignatureRefusesACredentialItCannotUse(t *testing.T) {
	const body = `{}`
	stamp := strconv.FormatInt(signedAt.Unix(), 10)
	headers := map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", stamp+"."+body), "X-Signature-Timestamp": stamp}
	for name, overrides := range map[string]map[string]string{
		"no secret":            {"secret": ""},
		"an unknown algorithm": {"algorithm": "md5"},
		"a zero tolerance":     {"tolerance": "0"},
		"a negative tolerance": {"tolerance": "-5"},
		"over an hour":         {"tolerance": "3601"},
		"a fractional second":  {"tolerance": "1.5"},
		"not a number":         {"tolerance": "five minutes"},
		// Large enough to wrap round if it were made a Duration first.
		"wrapping seconds":  {"tolerance": "18446744073"},
		"wrapping exponent": {"tolerance": "9.223372036854776e15"},
	} {
		status, err := signatureHandler(1<<20).verifyHMACSignature(signedRequest(body, headers), hmacFields(overrides), signedAt)
		if err == nil || status != http.StatusInternalServerError {
			t.Errorf("%s: (%d, %v), want 500", name, status, err)
		}
	}
}

// The body is read within the limit the run itself enforces, so a large body
// is refused before it is hashed, and an empty body is signable.
func TestHMACSignatureHonoursTheBodyLimit(t *testing.T) {
	stamp := strconv.FormatInt(signedAt.Unix(), 10)
	large := strings.Repeat("a", 17)
	headers := map[string]string{"X-Signature": hmacHex(sha256.New, "shared-secret-7f", stamp+"."+large), "X-Signature-Timestamp": stamp}
	if status, err := signatureHandler(16).verifyHMACSignature(signedRequest(large, headers), hmacFields(nil), signedAt); err == nil || status != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit = (%d, %v), want 413", status, err)
	}

	exact := strings.Repeat("a", 16)
	headers["X-Signature"] = hmacHex(sha256.New, "shared-secret-7f", stamp+"."+exact)
	if status, err := signatureHandler(16).verifyHMACSignature(signedRequest(exact, headers), hmacFields(nil), signedAt); err != nil {
		t.Errorf("a body at the limit = (%d, %v), want accepted", status, err)
	}

	headers["X-Signature"] = hmacHex(sha256.New, "shared-secret-7f", stamp+".")
	empty := httptest.NewRequest(http.MethodDelete, "https://api.test/endpoints/h/v1/hooks/1", nil)
	for name, value := range headers {
		empty.Header.Set(name, value)
	}
	if status, err := signatureHandler(16).verifyHMACSignature(empty, hmacFields(nil), signedAt); err != nil {
		t.Errorf("an empty body = (%d, %v), want accepted", status, err)
	}
}

// wantSignedID is the replay guard's name for a request with a body, worked
// out here from the header's own text rather than from the code under test.
func wantSignedID(signature string) string {
	digest := strings.ToLower(signature)
	if _, after, found := strings.Cut(digest, "="); found {
		digest = after
	}
	sum := sha256.Sum256([]byte(digest + "\x00"))
	return "hmac:" + hex.EncodeToString(sum[:])
}

func TestASignedRequestIsNamedByItsBodyOrItsAddress(t *testing.T) {
	const digest = "9f2c"
	name := func(emptyBody bool, method, target string) string {
		return signedDeliveryID(digest, emptyBody, httptest.NewRequest(method, target, nil))
	}

	// With an empty body the digest covers only the timestamp, so the address
	// tells two genuine calls apart.
	base := name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1?expand=team&page=2")
	for label, other := range map[string]string{
		"another path parameter": name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/2?expand=team&page=2"),
		"another query value":    name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1?expand=org&page=2"),
		"no query":               name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1"),
		"another method":         name(true, http.MethodDelete, "https://api.test/endpoints/h/v1/users/1?expand=team&page=2"),
		// Separators keep the parts apart: a path that ends where the query
		// begins must not collide with one split elsewhere.
		"the same text split differently": name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1expand=team&page=2"),
	} {
		if other == base {
			t.Errorf("%s: named %q, the same as the original request", label, other)
		}
	}
	// Spellings of the same address are the same request, or a replay could
	// slip past by reordering the query or escaping the path.
	for label, same := range map[string]string{
		"the same request":    name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1?expand=team&page=2"),
		"a reordered query":   name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1?page=2&expand=team"),
		"an escaped path":     name(true, http.MethodGet, "https://api.test/endpoints/h/v1/%75sers/1?expand=team&page=2"),
		"an escaped query":    name(true, http.MethodGet, "https://api.test/endpoints/h/v1/users/1?expand=t%65am&page=2"),
		"another host":        name(true, http.MethodGet, "https://other.test/endpoints/h/v1/users/1?expand=team&page=2"),
		"a lower-case method": name(true, "get", "https://api.test/endpoints/h/v1/users/1?expand=team&page=2"),
	} {
		if same != base {
			t.Errorf("%s: named %q, want %q", label, same, base)
		}
	}

	// With a body the signature covers what the workflow acts on, and the
	// unsigned address must not make a replay new.
	withBody := name(false, http.MethodPost, "https://api.test/endpoints/h/v1/hooks")
	for label, other := range map[string]string{
		"an added query": name(false, http.MethodPost, "https://api.test/endpoints/h/v1/hooks?x=1"),
		"another path":   name(false, http.MethodPost, "https://api.test/endpoints/h/v1/users/9"),
		"another method": name(false, http.MethodPut, "https://api.test/endpoints/h/v1/hooks"),
	} {
		if other != withBody {
			t.Errorf("a request with a body under %s was named %q, want %q", label, other, withBody)
		}
	}
	if withBody == name(true, http.MethodPost, "https://api.test/endpoints/h/v1/hooks") {
		t.Error("a request with a body and one without share a name")
	}
}

// With signedContent "request" the signature also covers the method and the
// request target as sent, so it opens one address, not every address the
// endpoint answers.
func TestHMACSignatureOverTheRequestNamesItsAddress(t *testing.T) {
	const body = `{"event":"paid"}`
	stamp := strconv.FormatInt(signedAt.Unix(), 10)
	const target = "/endpoints/h/v1/hooks?shop=1&page=2"
	fields := hmacFields(map[string]string{"signedContent": "request"})
	signature := hmacHex(sha256.New, "shared-secret-7f", stamp+"\nPOST\n"+target+"\n"+body)
	send := func(method, target, body, signature string, fields map[string]string) (int, error) {
		request := httptest.NewRequest(method, target, strings.NewReader(body))
		request.Header.Set("X-Signature", signature)
		if fields["timestampHeader"] != "" {
			request.Header.Set("X-Signature-Timestamp", stamp)
		}
		return signatureHandler(1<<20).verifyHMACSignature(request, fields, signedAt)
	}

	if status, err := send(http.MethodPost, target, body, signature, fields); status != 0 || err != nil {
		t.Fatalf("the signed request = %d %v, want accepted", status, err)
	}
	for name, attempt := range map[string]struct{ method, target, body string }{
		"another query value": {http.MethodPost, "/endpoints/h/v1/hooks?shop=2&page=2", body},
		// The target is signed as sent: reordering it is another request.
		"a reordered query": {http.MethodPost, "/endpoints/h/v1/hooks?page=2&shop=1", body},
		"no query":          {http.MethodPost, "/endpoints/h/v1/hooks", body},
		"another path":      {http.MethodPost, "/endpoints/h/v1/users?shop=1&page=2", body},
		"another method":    {http.MethodPut, target, body},
		"another body":      {http.MethodPost, target, `{"event":"refunded"}`},
	} {
		if status, err := send(attempt.method, attempt.target, attempt.body, signature, fields); status != http.StatusUnauthorized || err == nil {
			t.Errorf("%s = %d %v, want 401", name, status, err)
		}
	}
	// A body-only signature is not a request signature.
	bodyOnly := hmacHex(sha256.New, "shared-secret-7f", stamp+"."+body)
	if status, _ := send(http.MethodPost, target, body, bodyOnly, fields); status != http.StatusUnauthorized {
		t.Errorf("a body-only signature on a request-signing endpoint = %d, want 401", status)
	}
	// The method is signed upper-case whatever case the line carried.
	lower := httptest.NewRequest("post", target, strings.NewReader(body))
	lower.Header.Set("X-Signature", signature)
	lower.Header.Set("X-Signature-Timestamp", stamp)
	if status, err := signatureHandler(1<<20).verifyHMACSignature(lower, fields, signedAt); status != 0 || err != nil {
		t.Errorf("a lower-case method = %d %v, want accepted", status, err)
	}
}

// Signing the request makes an empty body safe without a timestamp: the
// signature then names one method and target, not every empty request.
func TestHMACSignatureOverTheRequestAllowsAnEmptyBody(t *testing.T) {
	const target = "/endpoints/h/v1/users/7"
	fields := hmacFields(map[string]string{"signedContent": "request", "timestampHeader": ""})
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("X-Signature", "sha256="+hmacHex(sha256.New, "shared-secret-7f", "GET\n"+target+"\n"))
	if status, err := signatureHandler(1<<20).verifyHMACSignature(request, fields, signedAt); status != 0 || err != nil {
		t.Fatalf("an empty GET signed over the request = %d %v, want accepted", status, err)
	}
	other := httptest.NewRequest(http.MethodGet, "/endpoints/h/v1/users/8", nil)
	other.Header.Set("X-Signature", request.Header.Get("X-Signature"))
	if status, _ := signatureHandler(1<<20).verifyHMACSignature(other, fields, signedAt); status != http.StatusUnauthorized {
		t.Errorf("the same signature on another user = %d, want 401", status)
	}
	// Body signing keeps its rule: an empty body without a timestamp is refused.
	bodyFields := hmacFields(map[string]string{"timestampHeader": ""})
	empty := httptest.NewRequest(http.MethodGet, target, nil)
	empty.Header.Set("X-Signature", hmacHex(sha256.New, "shared-secret-7f", ""))
	if status, _ := signatureHandler(1<<20).verifyHMACSignature(empty, bodyFields, signedAt); status != http.StatusUnauthorized {
		t.Errorf("an empty body signed alone = %d, want 401", status)
	}
}

func TestHMACSignatureRefusesSignedContentItDoesNotKnow(t *testing.T) {
	request := signedRequest(`{"a":1}`, map[string]string{"X-Signature": "00", "X-Signature-Timestamp": strconv.FormatInt(signedAt.Unix(), 10)})
	status, err := signatureHandler(1<<20).verifyHMACSignature(request, hmacFields(map[string]string{"signedContent": "headers"}), signedAt)
	if status != http.StatusInternalServerError || err == nil {
		t.Fatalf("an unknown signedContent = %d %v, want 500: closed, never open", status, err)
	}
}
