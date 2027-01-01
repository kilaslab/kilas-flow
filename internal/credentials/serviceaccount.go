package credentials

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// A Google service account signs in with no person present: the server signs a
// short JSON Web Token with the account's private key and trades it at Google's
// token endpoint for an access token (the JWT bearer grant, RFC 7523, as
// Google's "OAuth 2.0 for Server to Server Applications" describes it). There is
// no refresh token and nothing to store: a token is minted when a call needs
// one and kept in memory until shortly before it expires.

const (
	// GoogleServiceAccountType is n8n's ID for the same credential, so an
	// imported Google Sheets node that names `googleApi` lands on this type.
	GoogleServiceAccountType = "googleApi"

	// The field keys, n8n's own, so the credential's shape reads the same.
	ServiceAccountEmailField   = "email"
	ServiceAccountKeyField     = "privateKey"
	ServiceAccountSubjectField = "delegatedEmail"
	ServiceAccountRegionField  = "region"

	// GoogleServiceAccountTokenURL is where every assertion is sent and the
	// audience every assertion names. It is fixed: a credential never says
	// where its key's signature goes.
	GoogleServiceAccountTokenURL = googleTokenURL

	jwtBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer"

	// serviceAccountAssertionLifetime is the longest lifetime Google accepts
	// for an assertion, and the lifetime of the token it is traded for.
	serviceAccountAssertionLifetime = time.Hour
	// serviceAccountRefreshMargin is how long before its expiry a cached token
	// stops being handed out, so a call that starts with it does not end with
	// it expired.
	serviceAccountRefreshMargin = 2 * time.Minute
	// serviceAccountCacheLimit bounds the cache. Each entry is one key, scope
	// and subject; a server holding more than this many live at once mints
	// again for the overflow rather than growing without end.
	serviceAccountCacheLimit = 1024
	// serviceAccountClockSkew is how far back an assertion's issue time is set,
	// so a server whose clock runs a little ahead of Google's is not told its
	// assertion was issued in the future.
	serviceAccountClockSkew = 10 * time.Second
)

// The scopes the Google Sheets node asks a service-account token for. A
// token is minted per call kind, with the least that call needs: Sheets calls
// for the action node, read-only Sheets calls for the trigger, Drive file
// names for the spreadsheet picker, and the files the app made or opened for
// deleting a spreadsheet, which only Drive can do. They mirror the Sheets OAuth
// types' defaults, split by call so that domain-wide delegation granted for
// Sheets alone still works for every other operation of the node.
const (
	GoogleSheetsScope         = "https://www.googleapis.com/auth/spreadsheets"
	GoogleSheetsReadonlyScope = "https://www.googleapis.com/auth/spreadsheets.readonly"
	GoogleDriveMetadataScope  = "https://www.googleapis.com/auth/drive.metadata.readonly"
	GoogleDriveFileScope      = "https://www.googleapis.com/auth/drive.file"
)

// The scopes the other Google nodes ask a service-account token for, and what
// their errors name when a credential lacks one: each node's OAuth type asks
// for the same. GmailDeleteScope is the only one that deletes mail for good.
const (
	GoogleDriveScope             = "https://www.googleapis.com/auth/drive"
	GoogleCalendarScope          = "https://www.googleapis.com/auth/calendar"
	GoogleDocsScope              = "https://www.googleapis.com/auth/documents"
	GoogleTasksScope             = "https://www.googleapis.com/auth/tasks"
	GoogleYouTubeScope           = "https://www.googleapis.com/auth/youtube"
	GoogleAnalyticsReadonlyScope = "https://www.googleapis.com/auth/analytics.readonly"
	GmailModifyScope             = "https://www.googleapis.com/auth/gmail.modify"
	GmailDeleteScope             = "https://mail.google.com/"
)

// GoogleCloudPlatformScope is what the Embeddings Google Vertex node asks a
// token for. It is broad by name only: what the token may do is what IAM grants
// the service account.
const GoogleCloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

// googleServiceAccountProbeURL is the call the Test button makes with a fresh
// token: the Sheets API asked for a spreadsheet that does not exist. Google
// answers 404 to a token it accepts on a project with the Sheets API enabled,
// and 403 when the API is not enabled in the account's project, which is right for
// an account that serves other Google nodes, and the commonest mistake otherwise.
const googleServiceAccountProbeURL = "https://sheets.googleapis.com/v4/spreadsheets/kilasflow-credential-check?fields=spreadsheetId"

// serviceAccountProbeTokenURL is where the Test button mints its token: the
// fixed endpoint, a variable only so a test can aim it at a stub.
var serviceAccountProbeTokenURL = GoogleServiceAccountTokenURL

func googleServiceAccountType() Type {
	return Type{
		ID: GoogleServiceAccountType, DisplayName: "Google Service Account",
		Description: "Signs in to Google as a service account, with its email address and private key. " +
			"For Google Sheets, Drive, Docs and Calendar, share each file, folder or calendar with the account's address, " +
			"or let it act as a Workspace user through domain-wide delegation, which Gmail and Google Tasks need. " +
			"For Vertex AI, give the account the Vertex AI User role in the project.",
		Properties: []property.PropertyDefinition{
			{
				// Required only when the key does not say whose it is: see checkServiceAccount.
				Key: ServiceAccountEmailField, Label: "Service account email", Kind: property.KindString,
				Description: "The account's address, in the form name@project.iam.gserviceaccount.com. " +
					"Leave it empty when you paste the whole JSON key file below: it is read from there.",
			},
			{
				Key: ServiceAccountKeyField, Label: "Private key", Kind: property.KindString, Required: true,
				TypeOptions: &property.TypeOptions{Password: true, Rows: 6},
				Description: "Paste the whole JSON key file. Or only its private_key, which starts -----BEGIN PRIVATE KEY-----, " +
					"with its line breaks as they are or written as \\n; then fill in the email too.",
			},
			{
				Key: ServiceAccountSubjectField, Label: "Impersonate a user", Kind: property.KindString,
				Description: "Optional. A Workspace user's address for the account to act as, through domain-wide delegation. " +
					"Leave it empty to act as the service account itself. Vertex AI always sees the service account.",
			},
			{
				Key: ServiceAccountRegionField, Label: "Region", Kind: property.KindString,
				Description: "Only for Vertex AI: where a node that names no region of its own runs its model, " +
					"such as us-central1, europe-west4, global, eu or us. Left empty, it is us-central1.",
			},
		},
		Secrets: []string{ServiceAccountKeyField},
		// The token is minted per scope by the node that uses the credential,
		// so no generic request can be signed with it; see ApplyAuthentication.
		Authenticate:   &Authentication{Placement: PlacementGoogleServiceAccount},
		Test:           &TestRequest{URL: googleServiceAccountProbeURL},
		DefaultDomains: GoogleDefaultDomains,
	}
}

// completeServiceAccount fills in the account's address from a pasted JSON key
// file, so the file is all there is to paste, and the address, which is no
// secret, can be read afterwards: it is what a spreadsheet is shared with.
func completeServiceAccount(fields map[string]string) {
	if strings.TrimSpace(fields[ServiceAccountEmailField]) != "" {
		return
	}
	var file struct {
		ClientEmail string `json:"client_email"`
	}
	if raw := strings.TrimSpace(fields[ServiceAccountKeyField]); !strings.HasPrefix(raw, "{") || json.Unmarshal([]byte(raw), &file) != nil {
		return
	}
	if email := strings.TrimSpace(file.ClientEmail); email != "" {
		fields[ServiceAccountEmailField] = email
	}
}

// checkServiceAccount refuses a key that comes without its account's address,
// under the field that can put it right.
func checkServiceAccount(fields map[string]string) error {
	if strings.TrimSpace(fields[ServiceAccountEmailField]) != "" {
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(fields[ServiceAccountKeyField]), "{") {
		return fielderr.New(FieldPath(ServiceAccountKeyField),
			"No service account email could be read from this JSON key file. Paste the whole file, as Google Cloud gave it.")
	}
	return fielderr.New(FieldPath(ServiceAccountEmailField),
		"Service account email is required with a private key on its own. Or paste the whole JSON key file as the private key.")
}

// ServiceAccountKey is a parsed service-account credential.
type ServiceAccountKey struct {
	email   string
	subject string
	key     *rsa.PrivateKey
	// fingerprint identifies the key material without holding it: the SHA-256
	// of its DER encoding.
	fingerprint [32]byte
}

// Email is the service account's address.
func (key ServiceAccountKey) Email() string { return key.email }

// Subject is the Workspace user the account acts as, or "" for itself.
func (key ServiceAccountKey) Subject() string { return key.subject }

// ParseServiceAccount reads a googleApi credential's fields. Its errors say
// what is wrong with the key and never repeat any of it.
func ParseServiceAccount(fields map[string]string) (ServiceAccountKey, error) {
	email := strings.TrimSpace(fields[ServiceAccountEmailField])
	subject := strings.TrimSpace(fields[ServiceAccountSubjectField])
	raw := strings.TrimSpace(fields[ServiceAccountKeyField])
	if raw == "" {
		return ServiceAccountKey{}, fmt.Errorf("the service account's private key is empty")
	}
	if strings.HasPrefix(raw, "{") {
		var file struct {
			Type        string `json:"type"`
			PrivateKey  string `json:"private_key"`
			ClientEmail string `json:"client_email"`
		}
		if err := json.Unmarshal([]byte(raw), &file); err != nil {
			return ServiceAccountKey{}, fmt.Errorf("the private key looks like a JSON key file but does not parse as JSON")
		}
		if file.Type != "" && file.Type != "service_account" {
			return ServiceAccountKey{}, fmt.Errorf("the JSON key file is of type %q, not a service account's", printable(file.Type, 40))
		}
		if strings.TrimSpace(file.PrivateKey) == "" {
			return ServiceAccountKey{}, fmt.Errorf("the JSON key file holds no private_key")
		}
		fileEmail := strings.TrimSpace(file.ClientEmail)
		switch {
		case email == "":
			email = fileEmail
		case fileEmail != "" && !strings.EqualFold(fileEmail, email):
			return ServiceAccountKey{}, fmt.Errorf("the JSON key file belongs to %s, not to %s", printable(fileEmail, 120), printable(email, 120))
		}
		raw = strings.TrimSpace(file.PrivateKey)
	}
	if email == "" {
		return ServiceAccountKey{}, fmt.Errorf("the service account's email is empty")
	}
	if !plausibleAddress(email) || strings.ContainsAny(email, " \t") {
		return ServiceAccountKey{}, fmt.Errorf("the service account's email is not an address")
	}
	if subject != "" && (!plausibleAddress(subject) || strings.ContainsAny(subject, " \t")) {
		return ServiceAccountKey{}, fmt.Errorf("the user to impersonate is not an address")
	}
	key, der, err := parseRSAPrivateKey(raw)
	if err != nil {
		return ServiceAccountKey{}, err
	}
	return ServiceAccountKey{email: email, subject: subject, key: key, fingerprint: sha256.Sum256(der)}, nil
}

// parseRSAPrivateKey reads a PEM RSA key in PKCS#8 or PKCS#1 form, as pasted:
// with real line breaks, with them written as \n (the JSON key file's form),
// wrapped in quotes, or with its breaks turned into spaces by a form field.
func parseRSAPrivateKey(raw string) (*rsa.PrivateKey, []byte, error) {
	text := strings.TrimSpace(raw)
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = strings.TrimSpace(text[1 : len(text)-1])
	}
	text = strings.ReplaceAll(text, `\r\n`, "\n")
	text = strings.ReplaceAll(text, `\n`, "\n")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		block = reflowPEM(text)
	}
	if block == nil {
		return nil, nil, fmt.Errorf("the private key is not a PEM key: it should start with -----BEGIN PRIVATE KEY-----")
	}
	switch block.Type {
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("the private key's PEM block does not hold a readable PKCS#8 key")
		}
		key, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, fmt.Errorf("the private key is not an RSA key: Google service accounts sign with RSA")
		}
		return key, block.Bytes, nil
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("the private key's PEM block does not hold a readable PKCS#1 RSA key")
		}
		return key, block.Bytes, nil
	case "ENCRYPTED PRIVATE KEY":
		return nil, nil, fmt.Errorf("the private key is encrypted: paste the unencrypted key from the JSON key file")
	default:
		return nil, nil, fmt.Errorf("the PEM block is a %q, not a private key", printable(block.Type, 40))
	}
}

// reflowPEM rebuilds a PEM block whose line breaks were lost, read between its
// BEGIN and END lines with every space dropped from the base64 body.
func reflowPEM(text string) *pem.Block {
	const begin, dashes = "-----BEGIN ", "-----"
	start := strings.Index(text, begin)
	if start < 0 {
		return nil
	}
	rest := text[start+len(begin):]
	labelEnd := strings.Index(rest, dashes)
	if labelEnd < 0 {
		return nil
	}
	label := rest[:labelEnd]
	body := rest[labelEnd+len(dashes):]
	end := strings.Index(body, "-----END "+label+dashes)
	if end < 0 {
		return nil
	}
	encoded := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, body[:end])
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	return &pem.Block{Type: label, Bytes: decoded}
}

// printable is text from a credential or an answer cut to a length and with
// control characters dropped, for an error message.
func printable(text string, limit int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	if len(cleaned) > limit {
		cleaned = cleaned[:limit] + "…"
	}
	return cleaned
}

// normaliseScope is a scope list in one canonical spelling: split on spaces,
// without duplicates, sorted. Two spellings of the same list share a token.
func normaliseScope(scope string) string {
	seen := map[string]struct{}{}
	parts := make([]string, 0, 4)
	for _, part := range strings.Fields(scope) {
		if _, done := seen[part]; done {
			continue
		}
		seen[part] = struct{}{}
		parts = append(parts, part)
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

// Assertion builds the signed JWT the token endpoint is sent: RS256, issued
// by the account, for the scopes given, addressed to Google's token endpoint,
// valid for an hour from now, and naming the user to act as only when one is
// set.
func (key ServiceAccountKey) Assertion(scope string, now time.Time) (string, error) {
	if key.key == nil {
		return "", fmt.Errorf("the service account has no key")
	}
	scope = normaliseScope(scope)
	if scope == "" {
		return "", fmt.Errorf("a service-account token needs at least one scope")
	}
	header, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	issued := now.Add(-serviceAccountClockSkew)
	claims := map[string]any{
		"iss":   key.email,
		"scope": scope,
		"aud":   GoogleServiceAccountTokenURL,
		"iat":   issued.Unix(),
		"exp":   issued.Add(serviceAccountAssertionLifetime).Unix(),
	}
	if key.subject != "" {
		claims["sub"] = key.subject
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("the service account's key could not sign the assertion")
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// ServiceAccountTokens mints service-account access tokens and keeps each one
// until shortly before it expires.
//
// A cached token is found by a digest of everything that decides what Google
// would issue for it: the account's address, its key material, the scope list
// and the user it acts as. The key itself is part of the digest, so the only
// caller that can be handed a cached token is one that presents the same
// private key, and could mint that token itself; two tenants with different
// keys, or a credential whose key was rotated, never share one. Nothing secret
// is kept as a map key: the digest is one-way.
type ServiceAccountTokens struct {
	client   *http.Client
	tokenURL string
	now      func() time.Time

	mu       sync.Mutex
	tokens   map[[32]byte]cachedServiceAccountToken
	inflight map[[32]byte]*serviceAccountMint
	// keys holds parsed keys by a digest of the fields they came from, so a
	// node that polls does not decode and check an RSA key on every call.
	keys map[[32]byte]ServiceAccountKey
}

type cachedServiceAccountToken struct {
	accessToken string
	expiry      time.Time
}

// TransientTokenError is a token exchange that may succeed if it is sent
// again: the endpoint could not be reached, broke off its answer, throttled
// the request or failed itself. It reads as the error it carries.
type TransientTokenError struct {
	Err error
	// RetryAfter is the endpoint's Retry-After header, or empty.
	RetryAfter string
}

func (transient *TransientTokenError) Error() string { return transient.Err.Error() }
func (transient *TransientTokenError) Unwrap() error { return transient.Err }

// serviceAccountMint is one exchange in progress, so callers asking for the
// same token at once wait for one request instead of sending one each.
type serviceAccountMint struct {
	done  chan struct{}
	token string
	err   error
	// abandoned is set when the caller running the exchange had its own
	// context end before the exchange finished, so its error says nothing
	// about the token and a waiter should ask again.
	abandoned bool
}

// NewServiceAccountTokens builds a token source over an HTTP client that must
// apply the instance's egress policy (safehttp.NewClient). tokenURL is empty
// in production, which means Google's fixed endpoint; a test passes a stub's.
func NewServiceAccountTokens(client *http.Client, tokenURL string) *ServiceAccountTokens {
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = GoogleServiceAccountTokenURL
	}
	return &ServiceAccountTokens{
		client: client, tokenURL: tokenURL, now: time.Now,
		tokens:   map[[32]byte]cachedServiceAccountToken{},
		inflight: map[[32]byte]*serviceAccountMint{},
		keys:     map[[32]byte]ServiceAccountKey{},
	}
}

// parse answers the key for a credential's fields, decoding it only the first
// time those exact fields are seen. A failure is not kept, so a corrected
// credential is read afresh.
func (source *ServiceAccountTokens) parse(fields map[string]string) (ServiceAccountKey, error) {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	digest := sha256.New()
	for _, part := range append([]string{"kilasflow/google-service-account-fields/v1"}, names...) {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(part)))
		digest.Write(length[:])
		digest.Write([]byte(part))
		if value, isField := fields[part]; isField {
			binary.BigEndian.PutUint64(length[:], uint64(len(value)))
			digest.Write(length[:])
			digest.Write([]byte(value))
		}
	}
	var sum [32]byte
	copy(sum[:], digest.Sum(nil))

	source.mu.Lock()
	key, found := source.keys[sum]
	source.mu.Unlock()
	if found {
		return key, nil
	}
	key, err := ParseServiceAccount(fields)
	if err != nil {
		return ServiceAccountKey{}, err
	}
	source.mu.Lock()
	if len(source.keys) >= serviceAccountCacheLimit {
		clear(source.keys)
	}
	source.keys[sum] = key
	source.mu.Unlock()
	return key, nil
}

// setClock replaces the clock a cached token's expiry is read against.
func (source *ServiceAccountTokens) setClock(now func() time.Time) {
	source.mu.Lock()
	defer source.mu.Unlock()
	source.now = now
}

func (source *ServiceAccountTokens) cacheKey(key ServiceAccountKey, scope string) [32]byte {
	digest := sha256.New()
	for _, part := range []string{"kilasflow/google-service-account-token/v1", source.tokenURL, key.email, string(key.fingerprint[:]), scope, key.subject} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(part)))
		digest.Write(length[:])
		digest.Write([]byte(part))
	}
	var sum [32]byte
	copy(sum[:], digest.Sum(nil))
	return sum
}

// Token answers an access token for the credential's fields and the scopes
// given: a cached one while it has more than a couple of minutes left, a fresh
// one otherwise.
func (source *ServiceAccountTokens) Token(ctx context.Context, fields map[string]string, scope string) (string, error) {
	if source == nil || source.client == nil {
		return "", fmt.Errorf("the Google token client is not configured")
	}
	key, err := source.parse(fields)
	if err != nil {
		return "", err
	}
	scope = normaliseScope(scope)
	if scope == "" {
		return "", fmt.Errorf("a service-account token needs at least one scope")
	}
	cacheKey := source.cacheKey(key, scope)
	for {
		token, err, retry := source.tokenOnce(ctx, key, scope, cacheKey)
		if !retry {
			return token, err
		}
	}
}

// tokenOnce answers a cached token, waits for an exchange another caller has
// started, or runs one itself. retry is true when the exchange it waited for
// failed only because that other caller gave up: its context ended, not this
// one's, so this caller asks again instead of inheriting the cancellation.
func (source *ServiceAccountTokens) tokenOnce(ctx context.Context, key ServiceAccountKey, scope string, cacheKey [32]byte) (token string, err error, retry bool) {
	source.mu.Lock()
	now := source.now()
	if cached, found := source.tokens[cacheKey]; found {
		if now.Add(serviceAccountRefreshMargin).Before(cached.expiry) {
			source.mu.Unlock()
			return cached.accessToken, nil, false
		}
		delete(source.tokens, cacheKey)
	}
	if mint, running := source.inflight[cacheKey]; running {
		source.mu.Unlock()
		select {
		case <-mint.done:
			if mint.err != nil && mint.abandoned && ctx.Err() == nil {
				return "", nil, true
			}
			return mint.token, mint.err, false
		case <-ctx.Done():
			return "", ctx.Err(), false
		}
	}
	mint := &serviceAccountMint{done: make(chan struct{})}
	source.inflight[cacheKey] = mint
	source.mu.Unlock()

	token, expiresIn, err := source.exchange(ctx, key, scope, now)

	source.mu.Lock()
	delete(source.inflight, cacheKey)
	if err == nil && expiresIn > serviceAccountRefreshMargin {
		if expiresIn > serviceAccountAssertionLifetime {
			expiresIn = serviceAccountAssertionLifetime
		}
		source.store(cacheKey, cachedServiceAccountToken{accessToken: token, expiry: now.Add(expiresIn)}, now)
	}
	source.mu.Unlock()
	mint.token, mint.err = token, err
	mint.abandoned = err != nil && ctx.Err() != nil
	close(mint.done)
	return token, err, false
}

// store keeps one token, first dropping expired ones and, when the cache is
// still full, the one nearest its expiry. Called with mu held.
func (source *ServiceAccountTokens) store(key [32]byte, token cachedServiceAccountToken, now time.Time) {
	if len(source.tokens) >= serviceAccountCacheLimit {
		for candidate, held := range source.tokens {
			if !now.Before(held.expiry) {
				delete(source.tokens, candidate)
			}
		}
	}
	if len(source.tokens) >= serviceAccountCacheLimit {
		var oldest [32]byte
		first := true
		for candidate, held := range source.tokens {
			if first || held.expiry.Before(source.tokens[oldest].expiry) {
				oldest, first = candidate, false
			}
		}
		delete(source.tokens, oldest)
	}
	source.tokens[key] = token
}

// exchange trades one fresh assertion for an access token.
//
// The request is held to the token endpoint's own host and never steps down
// to plain http, the scope every Google token call here carries, and it goes
// through the client's egress policy like every other outbound call. An error
// names Google's error code and description, never the assertion, the key or
// the raw answer.
func (source *ServiceAccountTokens) exchange(ctx context.Context, key ServiceAccountKey, scope string, now time.Time) (string, time.Duration, error) {
	assertion, err := key.Assertion(scope, now)
	if err != nil {
		return "", 0, err
	}
	form := url.Values{"grant_type": {jwtBearerGrantType}, "assertion": {assertion}}
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, safehttp.CredentialScope{Unbounded: true}),
		http.MethodPost, source.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("the Google token request could not be built")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := source.client.Do(request)
	if err != nil {
		if errors.Is(err, safehttp.ErrBlocked) {
			return "", 0, fmt.Errorf("the Google token endpoint is not allowed by this deployment's outbound policy: %w", safehttp.RedactError(err))
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", 0, ctxErr
		}
		return "", 0, &TransientTokenError{Err: triggerproblem.As(triggerproblem.Of(err), errors.New("the Google token endpoint could not be reached"))}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", 0, ctxErr
		}
		return "", 0, &TransientTokenError{Err: triggerproblem.As(triggerproblem.Unreachable, errors.New("the Google token response could not be read"))}
	}
	var decoded struct {
		AccessToken      string `json:"access_token"`
		ExpiresIn        int64  `json:"expires_in"`
		TokenType        string `json:"token_type"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	parseErr := json.Unmarshal(body, &decoded)
	if response.StatusCode >= 300 || decoded.Error != "" {
		refusal := serviceAccountRefusal(response.StatusCode, decoded.Error, decoded.ErrorDescription, assertion, normaliseScope(scope), key.subject != "")
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return "", 0, &TransientTokenError{Err: busyTokenEndpoint(response.StatusCode, refusal), RetryAfter: response.Header.Get("Retry-After")}
		}
		return "", 0, refusal
	}
	if parseErr != nil {
		return "", 0, fmt.Errorf("the Google token response is not JSON")
	}
	if strings.TrimSpace(decoded.AccessToken) == "" {
		return "", 0, fmt.Errorf("Google did not return an access token")
	}
	if decoded.TokenType != "" && !strings.EqualFold(decoded.TokenType, "Bearer") {
		return "", 0, fmt.Errorf("Google returned a %q token, not a bearer token", printable(decoded.TokenType, 20))
	}
	return decoded.AccessToken, time.Duration(decoded.ExpiresIn) * time.Second, nil
}

// serviceAccountRefusal words a refusal from the token endpoint. Google's own
// code and description are kept, cut short and stripped of control
// characters, and with the assertion withheld should the answer quote it.
func serviceAccountRefusal(status int, code, description, assertion, scope string, delegated bool) error {
	code = printable(strings.TrimSpace(code), 60)
	description = strings.TrimSpace(description)
	if assertion != "" {
		description = strings.ReplaceAll(description, assertion, "[assertion]")
	}
	description = printable(description, 200)
	message := fmt.Sprintf("Google refused the service account's sign-in (status %d", status)
	if code != "" {
		message += ", " + code
	}
	message += ")"
	if description != "" {
		message += ": " + description
	}
	switch {
	case code == "unauthorized_client" && delegated:
		message += ". Domain-wide delegation must allow this account's client ID the scope the step asks for (" + scope + "), in the Workspace admin console"
	case code == "invalid_grant" && strings.Contains(strings.ToLower(description), "signature"):
		message += ". Check that the private key belongs to this service account and has not been deleted"
	}
	return errors.New(message)
}

// runServiceAccountTest is the Test button for a googleApi credential: mint a
// fresh token for the Sheets scope, uncached, and ask the Sheets API for a
// spreadsheet that does not exist. 404 means Google accepted the token and the
// API is enabled for the account's project.
//
// The credential serves the other Google nodes too, and may be set up for them alone.
// So a token is a pass, and what Google Sheets still lacks is said beside it.
func runServiceAccountTest(ctx context.Context, credentialType Type, record Record, fields map[string]string, policy safehttp.Policy) (string, error) {
	target, err := url.Parse(expandURL(credentialType.Test.URL, fields))
	if err != nil || target.Hostname() == "" {
		return "", fmt.Errorf("the test URL is not a valid URL")
	}
	if !record.AllowsHost(target.Hostname()) {
		return "", fmt.Errorf("this credential is not allowed to reach %s", target.Hostname())
	}
	if err := policy.CheckURL(target); err != nil {
		return "", fmt.Errorf("the test URL is not allowed by this deployment's outbound policy: %w", err)
	}
	client := safehttp.NewClient(policy)
	tokens := NewServiceAccountTokens(client, serviceAccountProbeTokenURL)
	token, err := tokens.Token(ctx, fields, GoogleSheetsScope)
	if err != nil {
		if granted := delegatedServices(ctx, tokens, fields, err); granted != "" {
			return fmt.Sprintf("Google issued a token for %s. Google Sheets is not among them: for it, add the scope %s to the account's domain-wide delegation", granted, GoogleSheetsScope), nil
		}
		return "", err
	}
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, record.RedirectScope()), http.MethodGet, target.String(), nil)
	if err != nil {
		return "", fmt.Errorf("the test request could not be built")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("Google issued a token, but the Sheets API could not be reached")
	}
	defer response.Body.Close()
	_, _, _ = policy.ReadResponse(response)
	switch {
	case response.StatusCode < 300, response.StatusCode == http.StatusNotFound:
		return "Google issued a token for the service account, and the Sheets API accepted it", nil
	case response.StatusCode == http.StatusUnauthorized:
		return "", fmt.Errorf("Google issued a token, but the Sheets API refused it (401)")
	case response.StatusCode == http.StatusForbidden:
		return "Google issued a token for the service account. To use Google Sheets, also enable the Google Sheets API in its Cloud project", nil
	default:
		return "", fmt.Errorf("Google issued a token, and the Sheets API answered %d", response.StatusCode)
	}
}

// delegatedServices names the Google services that domain-wide delegation allows an
// account whose token for Google Sheets was refused, or "" when that is not why or it
// allows none.
func delegatedServices(ctx context.Context, tokens *ServiceAccountTokens, fields map[string]string, refused error) string {
	if strings.TrimSpace(fields[ServiceAccountSubjectField]) == "" || !strings.Contains(refused.Error(), "unauthorized_client") {
		return ""
	}
	var granted []string
	for _, service := range []struct{ name, scope string }{
		{"Gmail", GmailModifyScope}, {"Google Drive", GoogleDriveScope}, {"Google Calendar", GoogleCalendarScope},
		{"Google Docs", GoogleDocsScope}, {"Google Tasks", GoogleTasksScope},
	} {
		if _, err := tokens.Token(ctx, fields, service.scope); err == nil {
			granted = append(granted, service.name)
		}
	}
	return strings.Join(granted, ", ")
}
