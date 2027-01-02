package credentials_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const serviceAccountEmail = "robot@project.iam.gserviceaccount.com"

var (
	serviceAccountKeysOnce sync.Once
	serviceAccountKeyA     *rsa.PrivateKey
	serviceAccountKeyB     *rsa.PrivateKey
)

// serviceAccountKeys are two RSA keys made once for the package: generating
// one is the slow part of every test here.
func serviceAccountKeys(t *testing.T) (*rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	serviceAccountKeysOnce.Do(func() {
		var err error
		if serviceAccountKeyA, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
		if serviceAccountKeyB, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return serviceAccountKeyA, serviceAccountKeyB
}

func pkcs8PEM(t *testing.T, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func pkcs1PEM(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

// keyBody is the base64 body of a PEM key, the part an error must never echo.
func keyBody(pemText string) string {
	lines := strings.Split(strings.TrimSpace(pemText), "\n")
	return strings.Join(lines[1:len(lines)-1], "")
}

func serviceAccountFields(privateKey, subject string) map[string]string {
	fields := map[string]string{
		credentials.ServiceAccountEmailField: serviceAccountEmail,
		credentials.ServiceAccountKeyField:   privateKey,
	}
	if subject != "" {
		fields[credentials.ServiceAccountSubjectField] = subject
	}
	return fields
}

// decodeAssertion splits a JWT and checks its RS256 signature against the
// public half of key.
func decodeAssertion(t *testing.T, assertion string, key *rsa.PublicKey) (map[string]any, map[string]any) {
	t.Helper()
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		t.Fatalf("assertion has %d parts, want 3", len(parts))
	}
	decode := func(part string) map[string]any {
		raw, err := base64.RawURLEncoding.DecodeString(part)
		if err != nil {
			t.Fatalf("part is not unpadded base64url: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("part is not JSON: %v", err)
		}
		return decoded
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("signature is not unpadded base64url: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		t.Fatalf("the assertion's signature does not verify with the account's public key: %v", err)
	}
	return decode(parts[0]), decode(parts[1])
}

func TestAServiceAccountAssertionIsAnRS256JWTForGooglesTokenEndpoint(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	key, err := credentials.ParseServiceAccount(serviceAccountFields(pkcs8PEM(t, keyA), ""))
	if err != nil {
		t.Fatalf("ParseServiceAccount() error = %v", err)
	}
	now := time.Unix(1_800_000_000, 0)
	assertion, err := key.Assertion(credentials.GoogleSheetsScope+" "+credentials.GoogleSheetsScope, now)
	if err != nil {
		t.Fatalf("Assertion() error = %v", err)
	}
	header, claims := decodeAssertion(t, assertion, &keyA.PublicKey)
	if header["alg"] != "RS256" || header["typ"] != "JWT" {
		t.Errorf("header = %v, want alg RS256 and typ JWT", header)
	}
	if claims["iss"] != serviceAccountEmail {
		t.Errorf("iss = %v", claims["iss"])
	}
	if claims["aud"] != "https://oauth2.googleapis.com/token" {
		t.Errorf("aud = %v, want Google's token endpoint", claims["aud"])
	}
	if claims["scope"] != credentials.GoogleSheetsScope {
		t.Errorf("scope = %v, want the one scope once", claims["scope"])
	}
	iat, _ := claims["iat"].(float64)
	exp, _ := claims["exp"].(float64)
	// Issued ten seconds back, so a clock a little ahead of Google's is not
	// read as an assertion from the future; still an hour long at most.
	if int64(iat) != now.Unix()-10 {
		t.Errorf("iat = %v, want %d", claims["iat"], now.Unix()-10)
	}
	if lifetime := exp - iat; lifetime != 3600 {
		t.Errorf("exp - iat = %v, want an hour", lifetime)
	}
	if _, present := claims["sub"]; present {
		t.Errorf("claims = %v, want no sub when no user is impersonated", claims)
	}

	delegated, err := credentials.ParseServiceAccount(serviceAccountFields(pkcs8PEM(t, keyA), " ada@example.com "))
	if err != nil {
		t.Fatal(err)
	}
	assertion, err = delegated.Assertion(credentials.GoogleSheetsScope, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, claims := decodeAssertion(t, assertion, &keyA.PublicKey); claims["sub"] != "ada@example.com" {
		t.Errorf("sub = %v, want the user to impersonate", claims["sub"])
	}
	if _, err := key.Assertion("  ", now); err == nil {
		t.Error("an assertion with no scope was built")
	}
}

func TestAServiceAccountKeyIsReadInEveryFormItIsPastedIn(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	pkcs8 := pkcs8PEM(t, keyA)
	escaped := strings.ReplaceAll(pkcs8, "\n", `\n`)
	keyFile, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": serviceAccountEmail, "private_key": pkcs8, "private_key_id": "abc",
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, pasted := range map[string]string{
		"PKCS#8":                         pkcs8,
		"PKCS#1":                         pkcs1PEM(keyA),
		"line breaks written as \\n":     escaped,
		"quoted, as in the key file":     `"` + escaped + `"`,
		"CRLF":                           strings.ReplaceAll(pkcs8, "\n", "\r\n"),
		"line breaks turned into spaces": strings.ReplaceAll(strings.TrimSpace(pkcs8), "\n", " "),
		"the whole JSON key file":        string(keyFile),
	} {
		t.Run(name, func(t *testing.T) {
			key, err := credentials.ParseServiceAccount(serviceAccountFields(pasted, ""))
			if err != nil {
				t.Fatalf("ParseServiceAccount() error = %v", err)
			}
			assertion, err := key.Assertion(credentials.GoogleSheetsScope, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			decodeAssertion(t, assertion, &keyA.PublicKey)
		})
	}

	t.Run("a key file alone names its account", func(t *testing.T) {
		key, err := credentials.ParseServiceAccount(map[string]string{credentials.ServiceAccountKeyField: string(keyFile)})
		if err != nil || key.Email() != serviceAccountEmail {
			t.Fatalf("ParseServiceAccount() = %q, %v; want the file's client_email", key.Email(), err)
		}
	})
}

// The JSON key file names its account, so it is all a person has to paste: the
// address is filled in from it, and asked for only when the key comes alone.
func TestAWholeJSONKeyFileIsEnoughForAServiceAccount(t *testing.T) {
	t.Parallel()
	private, _ := serviceAccountKeys(t)
	file, err := json.Marshal(map[string]string{
		"type": "service_account", "private_key": pkcs8PEM(t, private), "client_email": "sheets@example.iam.gserviceaccount.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{credentials.ServiceAccountKeyField: string(file)}
	credentials.Complete(credentials.GoogleServiceAccountType, fields)
	if err := credentials.Validate(credentials.GoogleServiceAccountType, fields); err != nil {
		t.Fatalf("Validate() of a whole key file = %v", err)
	}
	if got := fields[credentials.ServiceAccountEmailField]; got != "sheets@example.iam.gserviceaccount.com" {
		t.Errorf("email = %q, want the file's client_email", got)
	}
	if key, err := credentials.ParseServiceAccount(fields); err != nil || key.Email() != "sheets@example.iam.gserviceaccount.com" {
		t.Errorf("ParseServiceAccount() = %q, %v", key.Email(), err)
	}

	typed := map[string]string{credentials.ServiceAccountEmailField: "other@example.iam.gserviceaccount.com", credentials.ServiceAccountKeyField: string(file)}
	credentials.Complete(credentials.GoogleServiceAccountType, typed)
	if got := typed[credentials.ServiceAccountEmailField]; got != "other@example.iam.gserviceaccount.com" {
		t.Errorf("a typed email was replaced by %q", got)
	}

	for name, test := range map[string]struct{ key, location, says string }{
		"a key on its own":         {pkcs8PEM(t, private), "fields.email", "Service account email is required"},
		"a file without the email": {`{"type":"service_account","private_key":"x"}`, "fields.privateKey", "No service account email"},
		"half a file":              {`{"type":"service_account","client_email":"sheets@exa`, "fields.privateKey", "No service account email"},
		"nothing at all":           {"", "fields.privateKey", "Private key is required"},
	} {
		fields := map[string]string{credentials.ServiceAccountKeyField: test.key}
		credentials.Complete(credentials.GoogleServiceAccountType, fields)
		err := credentials.Validate(credentials.GoogleServiceAccountType, fields)
		var located *fielderr.Error
		if !errors.As(err, &located) || located.Field != test.location || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %q at %s", name, err, test.says, test.location)
		}
	}
}

func TestABadServiceAccountKeyIsRefusedWithoutRepeatingIt(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	pkcs8 := pkcs8PEM(t, keyA)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := strings.Replace(pkcs8, keyBody(pkcs8)[10:30], strings.Repeat("A", 20), 1)
	otherFile, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "other@project.iam.gserviceaccount.com", "private_key": pkcs8})
	for name, test := range map[string]struct {
		fields map[string]string
		want   string
	}{
		"empty":                 {serviceAccountFields("", ""), "empty"},
		"not PEM":               {serviceAccountFields("hello "+keyBody(pkcs8)[:40], ""), "not a PEM key"},
		"a truncated PEM block": {serviceAccountFields(pkcs8[:len(pkcs8)/2], ""), "not a PEM key"},
		"a corrupt PEM body":    {serviceAccountFields(corrupt, ""), "PKCS#8"},
		"an EC key":             {serviceAccountFields(pkcs8PEM(t, ecKey), ""), "not an RSA key"},
		"an encrypted key":      {serviceAccountFields("-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n", ""), "encrypted"},
		"a public key":          {serviceAccountFields("-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n", ""), "not a private key"},
		"no email":              {map[string]string{credentials.ServiceAccountKeyField: pkcs8}, "email is empty"},
		"an email that is not":  {map[string]string{credentials.ServiceAccountEmailField: "robot", credentials.ServiceAccountKeyField: pkcs8}, "not an address"},
		"a bad subject":         {serviceAccountFields(pkcs8, "not an address"), "impersonate"},
		"a key file for another account": {map[string]string{
			credentials.ServiceAccountEmailField: serviceAccountEmail, credentials.ServiceAccountKeyField: string(otherFile),
		}, "belongs to other@"},
		"broken JSON": {serviceAccountFields(`{"private_key": "`+keyBody(pkcs8)[:50], ""), "does not parse"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := credentials.ParseServiceAccount(test.fields)
			if err == nil {
				t.Fatal("ParseServiceAccount() accepted it")
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %q, want it to say %q", err, test.want)
			}
			body := keyBody(pkcs8)
			for start := 0; start+16 <= len(body); start += 16 {
				if strings.Contains(err.Error(), body[start:start+16]) {
					t.Fatalf("error %q repeats part of the key", err)
				}
			}
		})
	}
}

// fakeTokenServer is Google's token endpoint: it checks the grant, verifies
// each assertion with the account's public key and answers a token named by
// the assertion's scope and subject and a count.
type fakeTokenServer struct {
	t       *testing.T
	server  *httptest.Server
	mu      sync.Mutex
	public  *rsa.PublicKey
	hits    atomic.Int64
	expires int
	// refuse, when set, is answered with status 400 instead of a token.
	refuse string
	// delegated, when set, are the scopes that domain-wide delegation allows.
	delegated []string
	// delay holds every answer, so concurrent callers overlap.
	delay time.Duration
}

func newFakeTokenServer(t *testing.T, public *rsa.PublicKey) *fakeTokenServer {
	t.Helper()
	fake := &fakeTokenServer{t: t, public: public, expires: 3599}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeTokenServer) set(change func(*fakeTokenServer)) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	change(fake)
}

func (fake *fakeTokenServer) serve(w http.ResponseWriter, r *http.Request) {
	count := fake.hits.Add(1)
	time.Sleep(fake.delay)
	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		http.Error(w, "bad request shape", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		http.Error(w, "bad grant", http.StatusBadRequest)
		return
	}
	assertion := r.PostForm.Get("assertion")
	fake.mu.Lock()
	refuse, public, expires, delegated := fake.refuse, fake.public, fake.expires, fake.delegated
	fake.mu.Unlock()
	if refuse != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, strings.ReplaceAll(refuse, "ASSERTION", assertion))
		return
	}
	_, claims := decodeAssertion(fake.t, assertion, public)
	sub, _ := claims["sub"].(string)
	w.Header().Set("Content-Type", "application/json")
	if scope, _ := claims["scope"].(string); delegated != nil && !slices.Contains(delegated, scope) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"unauthorized_client","error_description":"Client is unauthorized to retrieve access tokens using this method."}`)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": fmt.Sprintf("tok-%d|%s|%s", count, claims["scope"], sub),
		"expires_in":   expires, "token_type": "Bearer",
	})
}

func TestAServiceAccountTokenIsMintedOnceAndKeptUntilShortlyBeforeItExpires(t *testing.T) {
	t.Parallel()
	keyA, keyB := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	tokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, fake.server.URL)), fake.server.URL)
	clock := time.Unix(1_800_000_000, 0)
	var clockMu sync.Mutex
	credentials.SetServiceAccountClockForTest(tokens, func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock })
	advance := func(by time.Duration) { clockMu.Lock(); clock = clock.Add(by); clockMu.Unlock() }
	ctx := context.Background()
	fields := serviceAccountFields(pkcs8PEM(t, keyA), "")

	first, err := tokens.Token(ctx, fields, credentials.GoogleSheetsScope)
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if !strings.HasPrefix(first, "tok-1|"+credentials.GoogleSheetsScope+"|") {
		t.Fatalf("token = %q, want the server's first, for the Sheets scope", first)
	}
	// The same credential in another spelling (escaped breaks) is the same key.
	advance(50 * time.Minute)
	again, err := tokens.Token(ctx, serviceAccountFields(strings.ReplaceAll(fields[credentials.ServiceAccountKeyField], "\n", `\n`), ""), credentials.GoogleSheetsScope)
	if err != nil || again != first || fake.hits.Load() != 1 {
		t.Fatalf("second call = %q, %v after %d mints; want the cached token and one mint", again, err, fake.hits.Load())
	}

	// Another scope, another subject: separate tokens, never the cached one.
	scoped, _ := tokens.Token(ctx, fields, credentials.GoogleSheetsReadonlyScope)
	delegated, _ := tokens.Token(ctx, serviceAccountFields(fields[credentials.ServiceAccountKeyField], "ada@example.com"), credentials.GoogleSheetsScope)
	if scoped == first || delegated == first || scoped == delegated || fake.hits.Load() != 3 {
		t.Fatalf("tokens %q, %q, %q after %d mints; want three distinct tokens", first, scoped, delegated, fake.hits.Load())
	}
	if !strings.HasSuffix(delegated, "|ada@example.com") {
		t.Errorf("delegated token = %q, want it minted for the impersonated user", delegated)
	}

	// Within the refresh margin of its expiry, the token is minted again.
	advance(9*time.Minute + 30*time.Second)
	refreshed, err := tokens.Token(ctx, fields, credentials.GoogleSheetsScope)
	if err != nil || refreshed == first {
		t.Fatalf("near expiry = %q, %v; want a fresh token", refreshed, err)
	}
	if fake.hits.Load() != 4 {
		t.Errorf("mints = %d, want 4", fake.hits.Load())
	}

	// A different key with the same address shares nothing.
	other := newFakeTokenServer(t, &keyB.PublicKey)
	otherTokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, other.server.URL)), other.server.URL)
	if _, err := otherTokens.Token(ctx, serviceAccountFields(pkcs8PEM(t, keyB), ""), credentials.GoogleSheetsScope); err != nil || other.hits.Load() != 1 {
		t.Fatalf("other key: %v, %d mints", err, other.hits.Load())
	}
	fake.set(func(f *fakeTokenServer) { f.public = &keyB.PublicKey }) // the stub now only accepts key B's signatures
	rotated, err := tokens.Token(ctx, serviceAccountFields(pkcs8PEM(t, keyB), ""), credentials.GoogleSheetsScope)
	if err != nil || rotated == refreshed || fake.hits.Load() != 5 {
		t.Fatalf("rotated key = %q, %v after %d mints; want a new mint, not key A's token", rotated, err, fake.hits.Load())
	}
}

func TestAShortLivedServiceAccountTokenIsNotCached(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	fake.expires = 60
	tokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, fake.server.URL)), fake.server.URL)
	fields := serviceAccountFields(pkcs8PEM(t, keyA), "")
	for range 2 {
		if _, err := tokens.Token(context.Background(), fields, credentials.GoogleSheetsScope); err != nil {
			t.Fatal(err)
		}
	}
	if fake.hits.Load() != 2 {
		t.Errorf("mints = %d, want 2: a token inside the refresh margin is never handed out twice", fake.hits.Load())
	}
}

func TestConcurrentCallsForOneServiceAccountTokenMintOnce(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	fake.delay = 100 * time.Millisecond
	tokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, fake.server.URL)), fake.server.URL)
	fields := serviceAccountFields(pkcs8PEM(t, keyA), "")
	var group sync.WaitGroup
	results := make([]string, 8)
	for index := range results {
		group.Add(1)
		go func() {
			defer group.Done()
			results[index], _ = tokens.Token(context.Background(), fields, credentials.GoogleSheetsScope)
		}()
	}
	group.Wait()
	for _, token := range results {
		if token != results[0] || token == "" {
			t.Fatalf("tokens = %v, want one token shared", results)
		}
	}
	if fake.hits.Load() != 1 {
		t.Errorf("mints = %d, want 1", fake.hits.Load())
	}
}

// A caller waiting on an exchange another caller started does not inherit
// that caller's cancellation: when the first gives up, the waiter, whose own
// context is still live, mints the token itself.
func TestAWaiterIsNotFailedByTheCancelledCallerItWaitedOn(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	fake.delay = 300 * time.Millisecond
	tokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, fake.server.URL)), fake.server.URL)
	fields := serviceAccountFields(pkcs8PEM(t, keyA), "")

	first, cancel := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := tokens.Token(first, fields, credentials.GoogleSheetsScope)
		firstErr <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for fake.hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	waiter := make(chan struct {
		token string
		err   error
	}, 1)
	go func() {
		token, err := tokens.Token(context.Background(), fields, credentials.GoogleSheetsScope)
		waiter <- struct {
			token string
			err   error
		}{token, err}
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()

	if err := <-firstErr; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled caller: error = %v, want context.Canceled", err)
	}
	got := <-waiter
	if got.err != nil || !strings.HasPrefix(got.token, "tok-") {
		t.Fatalf("waiter = %q, %v; want a token of its own", got.token, got.err)
	}
	if fake.hits.Load() != 2 {
		t.Errorf("mints = %d, want 2: the abandoned one and the waiter's", fake.hits.Load())
	}
}

// A credential that fails to parse is not remembered as failing: once it is
// corrected, the same token source mints with it.
func TestACorrectedServiceAccountKeyIsReadAfresh(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	tokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, fake.server.URL)), fake.server.URL)
	broken := serviceAccountFields("-----BEGIN PRIVATE KEY-----\nnot a key\n-----END PRIVATE KEY-----", "")
	if _, err := tokens.Token(context.Background(), broken, credentials.GoogleSheetsScope); err == nil {
		t.Fatal("Token() with a broken key succeeded")
	}
	fixed := serviceAccountFields(pkcs8PEM(t, keyA), "")
	for range 2 {
		if _, err := tokens.Token(context.Background(), fixed, credentials.GoogleSheetsScope); err != nil {
			t.Fatalf("Token() with the corrected key = %v", err)
		}
	}
	if fake.hits.Load() != 1 {
		t.Errorf("mints = %d, want 1", fake.hits.Load())
	}
}

func TestAServiceAccountRefusalIsReportedWithoutTheAssertionOrKey(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	pkcs8 := pkcs8PEM(t, keyA)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	// A hostile answer quotes the assertion back; it must not reach the error.
	fake.set(func(f *fakeTokenServer) {
		f.refuse = `{"error":"invalid_grant","error_description":"Invalid JWT Signature. ASSERTION"}`
	})
	tokens := credentials.NewServiceAccountTokens(safehttp.NewClient(endpointPolicy(t, fake.server.URL)), fake.server.URL)
	_, err := tokens.Token(context.Background(), serviceAccountFields(pkcs8, ""), credentials.GoogleSheetsScope)
	if err == nil {
		t.Fatal("Token() succeeded against a refusal")
	}
	message := err.Error()
	for _, want := range []string{"400", "invalid_grant", "Invalid JWT Signature", "belongs to this service account"} {
		if !strings.Contains(message, want) {
			t.Errorf("error = %q, want it to say %q", message, want)
		}
	}
	if strings.Contains(message, "eyJ") || strings.Contains(message, keyBody(pkcs8)[:24]) {
		t.Errorf("error = %q, want neither the assertion nor the key in it", message)
	}

	// A refusal is not cached: the next call asks again.
	fake.set(func(f *fakeTokenServer) {
		f.refuse = `{"error":"unauthorized_client","error_description":"Client is unauthorized to retrieve access tokens using this method."}`
	})
	_, err = tokens.Token(context.Background(), serviceAccountFields(pkcs8, "ada@example.com"), credentials.GoogleSheetsScope)
	if err == nil || !strings.Contains(err.Error(), "Domain-wide delegation") || fake.hits.Load() != 2 {
		t.Errorf("delegated refusal = %v after %d calls, want the delegation hint and a second call", err, fake.hits.Load())
	}
	fake.set(func(f *fakeTokenServer) { f.refuse = `not json at all` })
	if _, err := tokens.Token(context.Background(), serviceAccountFields(pkcs8, ""), credentials.GoogleSheetsScope); err == nil || strings.Contains(err.Error(), "not json") {
		t.Errorf("a non-JSON refusal gave %v, want a status without the body", err)
	}
}

func TestAServiceAccountTokenRequestObeysTheEgressPolicy(t *testing.T) {
	t.Parallel()
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	fields := serviceAccountFields(pkcs8PEM(t, keyA), "")

	// An allowlist without the token host refuses before anything is sent.
	listed := endpointPolicy(t, fake.server.URL)
	listed.AllowedHosts = []string{"sheets.googleapis.com"}
	_, err := credentials.NewServiceAccountTokens(safehttp.NewClient(listed), fake.server.URL).Token(context.Background(), fields, credentials.GoogleSheetsScope)
	if err == nil || !errors.Is(err, safehttp.ErrBlocked) || !strings.Contains(err.Error(), "outbound policy") {
		t.Errorf("allowlisted elsewhere: %v, want the policy refusal", err)
	}
	// The default policy refuses a loopback address at dial time.
	_, err = credentials.NewServiceAccountTokens(safehttp.NewClient(safehttp.DefaultPolicy()), fake.server.URL).Token(context.Background(), fields, credentials.GoogleSheetsScope)
	if err == nil || !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("loopback under the default policy: %v, want the private-address refusal", err)
	}
	if fake.hits.Load() != 0 {
		t.Errorf("the token server was reached %d times, want none", fake.hits.Load())
	}
}

func TestAServiceAccountCannotSignAGenericRequest(t *testing.T) {
	t.Parallel()
	definition, found := credentials.Default().Get(credentials.GoogleServiceAccountType)
	if !found {
		t.Fatal("googleApi is not registered")
	}
	if definition.DisplayName != "Google Service Account" || len(definition.Secrets) != 1 || definition.Secrets[0] != credentials.ServiceAccountKeyField {
		t.Errorf("definition = %+v, want the private key the one secret", definition)
	}
	for _, field := range definition.Definition().Fields {
		if field.Key == credentials.ServiceAccountKeyField && (field.Kind != credentials.FieldKindMultiline || !field.Secret || !field.Required) {
			t.Errorf("private key field = %+v, want a required multi-line secret", field)
		}
	}
	request := httptestRequest(t)
	err := credentials.ApplyAuthentication(request, definition, map[string]string{credentials.ServiceAccountKeyField: "x"})
	if err == nil || !strings.Contains(err.Error(), "service accounts") || request.Header.Get("Authorization") != "" {
		t.Errorf("ApplyAuthentication() = %v, header %q; want a refusal and nothing placed", err, request.Header.Get("Authorization"))
	}
	if record := (credentials.Record{Type: credentials.GoogleServiceAccountType}); record.Unscoped() || !record.AllowsHost("sheets.googleapis.com") || record.AllowsHost("example.com") {
		t.Errorf("a googleApi credential with no domains is not held to Google's hosts")
	}
}

func httptestRequest(t *testing.T) *http.Request {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, "https://sheets.googleapis.com/v4/spreadsheets/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

// An account that acts as a Workspace user may be allowed Gmail alone, and its
// credential is no worse for it.
func TestTheServiceAccountTestNamesWhatDelegationAllows(t *testing.T) {
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	fake.set(func(f *fakeTokenServer) {
		f.delegated = []string{credentials.GmailModifyScope, credentials.GoogleTasksScope}
	})
	t.Cleanup(credentials.SetServiceAccountProbeTokenURLForTest(fake.server.URL))
	definition, _ := credentials.Default().Get(credentials.GoogleServiceAccountType)
	definition.Test = &credentials.TestRequest{URL: fake.server.URL + "/never-asked"}
	policy := endpointPolicy(t, fake.server.URL)
	run := func(subject string) (string, error) {
		fields := serviceAccountFields(pkcs8PEM(t, keyA), subject)
		record := credentials.Record{Type: credentials.GoogleServiceAccountType, Fields: fields, AllowedDomains: []string{"127.0.0.1"}}
		return credentials.RunTest(context.Background(), definition, record, fields, policy)
	}
	detail, err := run("person@example.com")
	if err != nil || !strings.Contains(detail, "Gmail, Google Tasks.") || !strings.Contains(detail, credentials.GoogleSheetsScope) {
		t.Errorf("RunTest() = (%q, %v), want a pass that names Gmail and Google Tasks, and the scope for Google Sheets", detail, err)
	}
	fake.set(func(f *fakeTokenServer) { f.delegated = []string{"https://example.com/none"} })
	if _, err := run("person@example.com"); err == nil || !strings.Contains(err.Error(), "Domain-wide delegation must allow") {
		t.Errorf("without any delegation: %v, want what has to be allowed", err)
	}
	if _, err := run(""); err == nil {
		t.Error("an account that acts as itself passed without a token")
	}
}

// The Test button mints an uncached token and reads the Sheets API's answer:
// 404 for a spreadsheet that does not exist is a pass, 403 is one that says the
// API is not enabled, and a refused sign-in is reported as such.
func TestTheServiceAccountTestMintsATokenAndAsksTheSheetsAPI(t *testing.T) {
	keyA, _ := serviceAccountKeys(t)
	fake := newFakeTokenServer(t, &keyA.PublicKey)
	t.Cleanup(credentials.SetServiceAccountProbeTokenURLForTest(fake.server.URL))
	status := http.StatusNotFound
	var gotAuthorization atomic.Value
	sheets := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthorization.Store(r.Header.Get("Authorization"))
		w.WriteHeader(status)
	}))
	t.Cleanup(sheets.Close)

	definition, _ := credentials.Default().Get(credentials.GoogleServiceAccountType)
	if definition.Test == nil || !strings.HasPrefix(definition.Test.URL, "https://sheets.googleapis.com/") {
		t.Fatalf("Test = %#v, want a Sheets API probe", definition.Test)
	}
	probe := definition
	probe.Test = &credentials.TestRequest{URL: sheets.URL + "/v4/spreadsheets/kilasflow-credential-check"}
	policy := endpointPolicy(t, fake.server.URL)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, endpointOf(t, sheets.URL))
	fields := serviceAccountFields(pkcs8PEM(t, keyA), "")
	record := credentials.Record{Type: credentials.GoogleServiceAccountType, Fields: fields, AllowedDomains: []string{"127.0.0.1"}}
	run := func() (string, error) {
		return credentials.RunTest(context.Background(), probe, record, fields, policy)
	}

	detail, err := run()
	if err != nil || !strings.Contains(detail, "accepted") {
		t.Fatalf("404 gave (%q, %v), want a pass", detail, err)
	}
	if got, _ := gotAuthorization.Load().(string); !strings.HasPrefix(got, "Bearer tok-1|"+credentials.GoogleSheetsScope) {
		t.Errorf("the Sheets probe was sent %q, want the minted bearer", got)
	}
	if _, err := run(); err != nil || fake.hits.Load() != 2 {
		t.Errorf("second test: %v after %d mints; want every test to mint afresh", err, fake.hits.Load())
	}
	status = http.StatusForbidden
	if detail, err := run(); err != nil || !strings.Contains(detail, "enable the Google Sheets API") {
		t.Errorf("403 gave (%q, %v), want a pass that says what Google Sheets lacks", detail, err)
	}
	status = http.StatusUnauthorized
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("401 gave %v", err)
	}
	fake.set(func(f *fakeTokenServer) {
		f.refuse = `{"error":"invalid_grant","error_description":"Invalid email or User ID"}`
	})
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "Invalid email or User ID") {
		t.Errorf("a refused sign-in gave %v, want Google's reason", err)
	}
	// A credential narrowed away from the probe's host is refused before minting.
	hits := fake.hits.Load()
	narrowed := record
	narrowed.AllowedDomains = []string{"sheets.googleapis.com"}
	if _, err := credentials.RunTest(context.Background(), probe, narrowed, fields, policy); err == nil || fake.hits.Load() != hits {
		t.Errorf("a host outside the credential's domains gave %v after %d new mints", err, fake.hits.Load()-hits)
	}
}
