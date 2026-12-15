package credentials

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// This file is the generic OAuth2 credential: n8n's `oAuth2Api`, under its own
// ID and field keys so an imported HTTP Request that names it asks for a
// credential of exactly that type.
//
// It shares the machinery the Google types were built on rather than copying
// it: the Connect popup's signed, browser-bound state and its PKCE verifier
// (oauth.go), the token fields Connect writes (access_token, refresh_token,
// expiry), the merge that writes only what the token endpoint answered, and the
// refreshing store that renews a token on Resolve. What differs is that the
// endpoints, the client and the way the client authenticates are the
// credential's own fields instead of Google's constants.

const (
	// OAuth2Type is n8n's generic OAuth2 credential ID, byte for byte.
	OAuth2Type = "oAuth2Api"

	// OAuth2GrantAuthorizationCode signs a person in through the Connect popup.
	OAuth2GrantAuthorizationCode = "authorizationCode"
	// OAuth2GrantPKCE is the authorization-code grant for a public client: the
	// same popup, with no client secret required. Every Connect this server
	// starts sends a PKCE challenge, so the two differ only in that.
	OAuth2GrantPKCE = "pkce"
	// OAuth2GrantClientCredentials is machine-to-machine: the server fetches a
	// token with the client's own ID and secret, caches it in the credential,
	// and fetches another when it expires. No person signs in.
	OAuth2GrantClientCredentials = "clientCredentials"

	// OAuth2ClientAuthHeader sends the client ID and secret to the token
	// endpoint as HTTP Basic authentication (RFC 6749 section 2.3.1), n8n's
	// default.
	OAuth2ClientAuthHeader = "header"
	// OAuth2ClientAuthBody sends them as client_id and client_secret form
	// fields instead, for a provider that does not read the header.
	OAuth2ClientAuthBody = "body"
)

// oAuth2TokenTimeout bounds one token request. A refresh happens while a node
// waits on it, and a token endpoint that never answers must not hold the run
// for the whole HTTP timeout on top of the node's own.
const oAuth2TokenTimeout = 30 * time.Second

// oAuth2ReservedAuthParameters are the authorize-URL parameters this server
// sets itself. An extra parameter the credential lists may not replace one:
// the state and the redirect are what bind the sign-in to this credential and
// this browser, and the PKCE challenge is what makes a stolen code useless.
var oAuth2ReservedAuthParameters = map[string]bool{
	"client_id": true, "redirect_uri": true, "response_type": true, "state": true,
	"code_challenge": true, "code_challenge_method": true, "scope": true,
}

func oAuth2CredentialType() Type {
	signIn := []property.VisibilityCondition{
		{Key: "grantType", Equals: OAuth2GrantAuthorizationCode},
		{Key: "grantType", Equals: OAuth2GrantPKCE},
	}
	return Type{
		ID: OAuth2Type, DisplayName: "OAuth2 API",
		Description: "A generic OAuth2 client for any service: authorization code (with Connect), PKCE, or client credentials. " +
			"The token is refreshed by the server. Set Allowed hosts to the API it is for: the type has no default scope.",
		Properties: []property.PropertyDefinition{
			{
				Key: "grantType", Label: "Grant type", Kind: property.KindOptions,
				Default: OAuth2GrantAuthorizationCode,
				Options: []property.PropertyOption{
					{Label: "Authorization Code", Value: OAuth2GrantAuthorizationCode},
					{Label: "PKCE", Value: OAuth2GrantPKCE},
					{Label: "Client Credentials", Value: OAuth2GrantClientCredentials},
				},
				Description: "Authorization Code and PKCE sign a person in with Connect; Client Credentials fetches a token with the client alone.",
			},
			{
				Key: "authUrl", Label: "Authorization URL", Kind: property.KindString,
				VisibleWhen: signIn,
				Description: "Where Connect sends the browser to sign in, for example https://example.com/oauth/authorize.",
			},
			{
				Key: "accessTokenUrl", Label: "Access token URL", Kind: property.KindString, Required: true,
				Description: "The token endpoint, for example https://example.com/oauth/token. The client secret and the refresh token are sent here and nowhere else.",
			},
			{Key: "clientId", Label: "Client ID", Kind: property.KindString, Required: true},
			{
				Key: "clientSecret", Label: "Client secret", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Required by Authorization Code and Client Credentials; optional for a PKCE public client.",
			},
			{
				Key: "scope", Label: "Scope", Kind: property.KindString,
				Description: "Space-separated scopes to ask for. Leave empty for the provider's default.",
			},
			{
				Key: "authQueryParameters", Label: "Auth URI query parameters", Kind: property.KindString,
				VisibleWhen: signIn,
				Description: "Extra parameters added to the authorization URL, written as a query string, for example access_type=offline&prompt=consent. " +
					"They cannot replace client_id, redirect_uri, response_type, scope, state or the PKCE challenge.",
			},
			{
				Key: "authentication", Label: "Authentication", Kind: property.KindOptions, Default: OAuth2ClientAuthHeader,
				Options: []property.PropertyOption{
					{Label: "Header", Value: OAuth2ClientAuthHeader},
					{Label: "Body", Value: OAuth2ClientAuthBody},
				},
				Description: "How the client ID and secret reach the token endpoint: as a Basic Authorization header, or as form fields in the body.",
			},
			{
				Key: "access_token", Label: "Access token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect or fetched by the server. Do not paste tokens.",
			},
			{
				Key: "refresh_token", Label: "Refresh token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
			},
			{
				Key: "expiry", Label: "Token expiry", Kind: property.KindString,
				Description: "RFC3339 timestamp written with the token.",
			},
		},
		Secrets:      []string{"clientSecret", "access_token", "refresh_token"},
		Authenticate: &Authentication{Placement: PlacementBearer, Value: "{{ access_token }}"},
		// No DefaultDomains: the API a generic client's token is for is not
		// the host of its token endpoint, and guessing one would either refuse
		// the API or allow a host nobody named. Like httpHeaderAuth, an empty
		// list means any host, and an embed session or a scoped API key is
		// refused the credential until its owner sets Allowed hosts.
	}
}

// IsOAuth2 reports whether a type is the generic OAuth2 credential.
func IsOAuth2(typeID string) bool { return typeID == OAuth2Type }

// IsOAuth reports whether a type holds tokens an OAuth flow writes: a Google
// type or the generic one.
func IsOAuth(typeID string) bool { return IsGoogleOAuth(typeID) || IsOAuth2(typeID) }

// OAuth2Grant is the grant a generic OAuth2 credential's fields name, its
// default when they name none.
func OAuth2Grant(fields map[string]string) string {
	switch grant := strings.TrimSpace(fields["grantType"]); grant {
	case OAuth2GrantPKCE, OAuth2GrantClientCredentials:
		return grant
	default:
		return OAuth2GrantAuthorizationCode
	}
}

// UsesConnect reports whether a credential of this type signs in through the
// Connect popup: every Google type, and a generic OAuth2 credential whose grant
// is authorization code or PKCE. Client credentials has nobody to sign in.
func UsesConnect(typeID string, fields map[string]string) bool {
	if IsGoogleOAuth(typeID) {
		return true
	}
	return IsOAuth2(typeID) && OAuth2Grant(fields) != OAuth2GrantClientCredentials
}

// OAuth2Client is what the token endpoint is called with.
type OAuth2Client struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	// ClientAuth is OAuth2ClientAuthHeader or OAuth2ClientAuthBody.
	ClientAuth string
}

// OAuth2ClientFrom reads a generic OAuth2 credential's client. The secret is
// required except for a PKCE client, which is public by definition.
func OAuth2ClientFrom(fields map[string]string) (OAuth2Client, error) {
	client := OAuth2Client{
		TokenURL:     strings.TrimSpace(fields["accessTokenUrl"]),
		ClientID:     strings.TrimSpace(fields["clientId"]),
		ClientSecret: strings.TrimSpace(fields["clientSecret"]),
		ClientAuth:   strings.TrimSpace(fields["authentication"]),
	}
	if client.ClientAuth != OAuth2ClientAuthBody {
		client.ClientAuth = OAuth2ClientAuthHeader
	}
	if client.TokenURL == "" {
		return OAuth2Client{}, fmt.Errorf("set the access token URL on this OAuth2 credential")
	}
	if client.ClientID == "" {
		return OAuth2Client{}, fmt.Errorf("set the client ID on this OAuth2 credential")
	}
	if client.ClientSecret == "" && OAuth2Grant(fields) != OAuth2GrantPKCE {
		return OAuth2Client{}, fmt.Errorf("set the client secret on this OAuth2 credential")
	}
	return client, nil
}

// OAuth2AuthorizeURL builds the consent URL for a generic OAuth2 credential.
//
// The authorization URL is the credential's own, so it is checked before a
// browser is sent to it: check is the egress policy's URL check, which refuses
// anything but http and https (a javascript: URL in window.open would run in
// the editor's origin) and any host outside an instance allowlist. The extra
// query parameters are added, never allowed to replace what binds the sign-in.
func OAuth2AuthorizeURL(fields map[string]string, redirectURI, state, codeChallenge string, check func(*url.URL) error) (string, error) {
	raw := strings.TrimSpace(fields["authUrl"])
	if raw == "" {
		return "", fmt.Errorf("set the authorization URL on this OAuth2 credential")
	}
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" {
		return "", fmt.Errorf("the authorization URL is not a valid URL")
	}
	if scheme := strings.ToLower(target.Scheme); scheme != "https" && scheme != "http" {
		return "", fmt.Errorf("the authorization URL must use http or https")
	}
	if check != nil {
		if err := check(target); err != nil {
			return "", fmt.Errorf("the authorization URL is refused: %w", err)
		}
	}
	clientID := strings.TrimSpace(fields["clientId"])
	if clientID == "" {
		return "", fmt.Errorf("set the client ID on this OAuth2 credential")
	}
	values := target.Query()
	if extra := strings.TrimPrefix(strings.TrimSpace(fields["authQueryParameters"]), "?"); extra != "" {
		parsed, err := url.ParseQuery(extra)
		if err != nil {
			return "", fmt.Errorf("the auth URI query parameters are not a valid query string")
		}
		for key, entries := range parsed {
			if oAuth2ReservedAuthParameters[strings.ToLower(key)] {
				return "", fmt.Errorf("the auth URI query parameters may not set %s", key)
			}
			values[key] = entries
		}
	}
	values.Set("client_id", clientID)
	values.Set("redirect_uri", redirectURI)
	values.Set("response_type", "code")
	if scope := strings.TrimSpace(fields["scope"]); scope != "" {
		values.Set("scope", scope)
	} else {
		values.Del("scope")
	}
	values.Set("state", state)
	values.Set("code_challenge", codeChallenge)
	values.Set("code_challenge_method", "S256")
	target.RawQuery = values.Encode()
	target.Fragment = ""
	return target.String(), nil
}

// ExchangeOAuth2Code trades an authorization code for tokens at the
// credential's own token endpoint. The verifier is required for the reason it
// is for Google: every code this server asks for was requested with a PKCE
// challenge.
func ExchangeOAuth2Code(ctx context.Context, httpClient *http.Client, check func(*url.URL) error, client OAuth2Client, redirectURI, code, codeVerifier string) (map[string]string, error) {
	if strings.TrimSpace(codeVerifier) == "" {
		return nil, fmt.Errorf("the code exchange needs the PKCE code verifier")
	}
	return RequestOAuth2Token(ctx, httpClient, check, client, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {codeVerifier},
	})
}

// RefreshOAuth2Token renews an access token with the refresh token.
func RefreshOAuth2Token(ctx context.Context, httpClient *http.Client, check func(*url.URL) error, client OAuth2Client, refreshToken string) (map[string]string, error) {
	return RequestOAuth2Token(ctx, httpClient, check, client, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
}

// ClientCredentialsToken fetches a token with the client alone (RFC 6749
// section 4.4). scope is sent when the credential names one.
func ClientCredentialsToken(ctx context.Context, httpClient *http.Client, check func(*url.URL) error, client OAuth2Client, scope string) (map[string]string, error) {
	values := url.Values{"grant_type": {"client_credentials"}}
	if scope = strings.TrimSpace(scope); scope != "" {
		values.Set("scope", scope)
	}
	return RequestOAuth2Token(ctx, httpClient, check, client, values)
}

// oAuth2ErrorCode is the shape of an RFC 6749 section 5.2 error code. Only a
// code of this shape is repeated in an error: the rest of a refusal's body is
// the provider's own text, which this server does not vouch for and which an
// error carries into a run's record and a log line.
var oAuth2ErrorCode = regexp.MustCompile(`^[a-z_]{1,64}$`)

// RequestOAuth2Token posts one token request and reads the RFC 6749 answer.
//
// The request body carries the client secret and the code or refresh token,
// so three things hold for it. The URL passes the egress policy's check
// (check) before anything is sent, and the client is the policy-bound one, so
// the private-address rule applies at dial time. The request is held to the
// token endpoint's own host across redirects and never steps down to plain
// http — a 307 or 308 re-sends a body to wherever it points. And no error
// carries the body of the answer, the tokens, or the secret: only the status
// and, where the provider sent one, its error code.
func RequestOAuth2Token(ctx context.Context, httpClient *http.Client, check func(*url.URL) error, client OAuth2Client, values url.Values) (map[string]string, error) {
	fields, _, err := requestOAuth2Token(ctx, httpClient, check, client, values)
	return fields, err
}

// requestOAuth2Token is RequestOAuth2Token that also hands back the scope the
// endpoint granted. Only a Google credential stores it: there the scope field
// is the server's to keep in step, while a generic credential's scope is what
// its owner asked for and a refresh must not rewrite it.
func requestOAuth2Token(ctx context.Context, httpClient *http.Client, check func(*url.URL) error, client OAuth2Client, values url.Values) (map[string]string, string, error) {
	if httpClient == nil {
		return nil, "", fmt.Errorf("the oauth http client is not configured")
	}
	target, err := url.Parse(strings.TrimSpace(client.TokenURL))
	if err != nil || target.Host == "" {
		return nil, "", fmt.Errorf("the access token URL is not a valid URL")
	}
	if scheme := strings.ToLower(target.Scheme); scheme != "https" && scheme != "http" {
		return nil, "", fmt.Errorf("the access token URL must use http or https")
	}
	if check != nil {
		if err := check(target); err != nil {
			return nil, "", fmt.Errorf("the access token URL is refused: %w", err)
		}
	}
	form := url.Values{}
	for key, entries := range values {
		form[key] = append([]string(nil), entries...)
	}
	if client.ClientAuth == OAuth2ClientAuthBody || client.ClientSecret == "" {
		// A public client identifies itself in the body, with no secret.
		form.Set("client_id", client.ClientID)
		if client.ClientSecret != "" {
			form.Set("client_secret", client.ClientSecret)
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, oAuth2TokenTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, safehttp.CredentialScope{Unbounded: true}),
		http.MethodPost, target.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", fmt.Errorf("the token request could not be built")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	if client.ClientAuth != OAuth2ClientAuthBody && client.ClientSecret != "" {
		// RFC 6749 section 2.3.1: each half is form-encoded before the pair is
		// base64'd, so a secret holding a colon cannot split differently.
		pair := url.QueryEscape(client.ClientID) + ":" + url.QueryEscape(client.ClientSecret)
		request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(pair)))
	}
	response, err := httpClient.Do(request)
	if err != nil {
		// The transport error names the URL, which is the credential's own
		// field and not secret, but the scheme and host are all it needs.
		return nil, "", fmt.Errorf("the token request failed: %w", safehttp.RedactError(err))
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, "", fmt.Errorf("the token response could not be read")
	}
	decoded, parseErr := decodeOAuth2Token(response.Header.Get("Content-Type"), body)
	if response.StatusCode >= 300 {
		if code := strings.TrimSpace(decoded.Error); oAuth2ErrorCode.MatchString(code) {
			return nil, "", fmt.Errorf("the token endpoint answered %d (%s)", response.StatusCode, code)
		}
		return nil, "", fmt.Errorf("the token endpoint answered %d", response.StatusCode)
	}
	if parseErr != nil {
		return nil, "", fmt.Errorf("the token endpoint answered %d with a body that is not a token", response.StatusCode)
	}
	if code := strings.TrimSpace(decoded.Error); code != "" {
		// GitHub, among others, answers a refused exchange with 200.
		if oAuth2ErrorCode.MatchString(code) {
			return nil, "", fmt.Errorf("the token endpoint refused the request (%s)", code)
		}
		return nil, "", fmt.Errorf("the token endpoint refused the request")
	}
	if strings.TrimSpace(decoded.AccessToken) == "" {
		return nil, "", fmt.Errorf("the token endpoint did not return an access token")
	}
	if tokenType := strings.ToLower(strings.TrimSpace(decoded.TokenType)); tokenType != "" && tokenType != "bearer" {
		// The credential places its token as a bearer token; a MAC or DPoP
		// token sent that way would be refused by the API, and saying so now
		// beats a 401 on every request.
		return nil, "", fmt.Errorf("the token endpoint issued a %q token, and this credential sends bearer tokens only", decoded.TokenType)
	}
	fields := map[string]string{"access_token": decoded.AccessToken}
	if decoded.RefreshToken != "" {
		fields["refresh_token"] = decoded.RefreshToken
	}
	if seconds := decoded.expiresIn(); seconds > 0 {
		fields["expiry"] = time.Now().Add(time.Duration(seconds) * time.Second).UTC().Format(time.RFC3339)
	} else {
		// A token with no stated lifetime is cleared of the previous one's
		// expiry, or a stale timestamp would have it refreshed on every use.
		fields["expiry"] = ""
	}
	return fields, strings.TrimSpace(decoded.Scope), nil
}

type oAuth2TokenResponse struct {
	AccessToken  string          `json:"access_token"`
	RefreshToken string          `json:"refresh_token"`
	ExpiresIn    json.RawMessage `json:"expires_in"`
	TokenType    string          `json:"token_type"`
	Scope        string          `json:"scope"`
	Error        string          `json:"error"`
	expires      int64
}

// expiresIn reads expires_in as a number or as the string some providers send.
func (token oAuth2TokenResponse) expiresIn() int64 {
	if token.expires > 0 {
		return token.expires
	}
	raw := strings.Trim(strings.TrimSpace(string(token.ExpiresIn)), `"`)
	if raw == "" {
		return 0
	}
	var seconds float64
	if _, err := fmt.Sscan(raw, &seconds); err != nil || seconds <= 0 {
		return 0
	}
	return int64(seconds)
}

// decodeOAuth2Token reads a token answer as JSON, or as the form encoding
// GitHub and some older providers still answer with.
func decodeOAuth2Token(contentType string, body []byte) (oAuth2TokenResponse, error) {
	var decoded oAuth2TokenResponse
	if err := json.Unmarshal(body, &decoded); err == nil {
		return decoded, nil
	}
	if !strings.Contains(strings.ToLower(contentType), "x-www-form-urlencoded") && !strings.Contains(strings.ToLower(contentType), "text/plain") {
		return oAuth2TokenResponse{}, fmt.Errorf("not json")
	}
	values, err := url.ParseQuery(strings.TrimSpace(string(body)))
	if err != nil {
		return oAuth2TokenResponse{}, err
	}
	decoded = oAuth2TokenResponse{
		AccessToken: values.Get("access_token"), RefreshToken: values.Get("refresh_token"),
		TokenType: values.Get("token_type"), Scope: values.Get("scope"), Error: values.Get("error"),
	}
	if raw := values.Get("expires_in"); raw != "" {
		decoded.ExpiresIn = json.RawMessage(`"` + raw + `"`)
	}
	return decoded, nil
}

// OAuth2NeedsToken reports whether a generic OAuth2 credential needs a token
// fetched before it is used: a client-credentials one with no token or one
// within two minutes of expiry, and an authorization-code one whose token can
// be refreshed and needs it (TokenNeedsRefresh).
func OAuth2NeedsToken(fields map[string]string, now time.Time) bool {
	if OAuth2Grant(fields) != OAuth2GrantClientCredentials {
		return TokenNeedsRefresh(fields, now)
	}
	if strings.TrimSpace(fields["access_token"]) == "" {
		return true
	}
	raw := strings.TrimSpace(fields["expiry"])
	if raw == "" {
		return false
	}
	expiry, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return true
	}
	return !expiry.After(now.Add(2 * time.Minute))
}

// oAuth2SecretBoundURLs are the URL fields whose origin a stored client secret
// was saved for, with the label the form shows for each. The secret is sent to
// the token endpoint; the authorization URL is the same authorization server's
// front door, and an edit that moves it to another server is moving the
// credential to another provider, whose client this secret is not.
var oAuth2SecretBoundURLs = []struct{ key, label string }{
	{"accessTokenUrl", "Access token URL"},
	{"authUrl", "Authorization URL"},
}

// RequireOAuth2SecretOnNewOrigin refuses an update to a generic OAuth2
// credential that moves its access token URL or its authorization URL to
// another origin (scheme, host and port) while keeping the stored client
// secret.
//
// Update keeps a secret the request leaves out or sends as the redaction
// placeholder, which is what the form sends for a secret nobody retyped. So
// without this, anyone allowed to edit the credential could point the token
// URL at a server they run, leave the secret alone, and have the next refresh
// (or Connect, or client-credentials fetch) post the stored client_secret
// there: a way to read a secret the API never shows. The secret has to be sent
// again in the same update — or cleared with an empty string — so whoever moves
// the credential to another server already knows the secret that goes there.
// The tokens are dropped for the same edit by ForgetStaleOAuth2Tokens.
//
// stored is the payload before the update, sent the fields the request sent,
// and merged the payload about to be stored. A path, query or fragment change
// on the same origin keeps the secret: the same server answers it. A URL set
// where none was stored (an authorization URL added when the grant moves from
// client credentials to authorization code), or one cleared, points the secret
// nowhere new and is not refused here. Nothing is refused when no secret is
// stored. The refusal names the clientSecret field, so the form shows it
// under the field that has to be filled.
func RequireOAuth2SecretOnNewOrigin(typeID string, stored, sent, merged map[string]string) error {
	if !IsOAuth2(typeID) || strings.TrimSpace(stored["clientSecret"]) == "" {
		return nil
	}
	if value, present := sent["clientSecret"]; present && value != RedactedValue {
		return nil
	}
	for _, field := range oAuth2SecretBoundURLs {
		before := strings.TrimSpace(stored[field.key])
		after := strings.TrimSpace(merged[field.key])
		if before == "" || after == "" || before == after || sameURLOrigin(before, after) {
			continue
		}
		return fielderr.New(FieldPath("clientSecret"),
			"Client secret must be entered again: this change moves the %s to another server (scheme, host or port), "+
				"and the stored secret is only sent to the server it was saved for.", field.label)
	}
	return nil
}

// sameURLOrigin reports whether two absolute URLs share an origin: scheme,
// host and port, compared case-insensitively, a trailing dot on the host
// ignored, and an omitted port read as the scheme's default. A URL that does
// not parse, or names no host, shares an origin with nothing, so an edit that
// cannot be read as staying put is treated as moving.
func sameURLOrigin(left, right string) bool {
	a, okA := urlOrigin(left)
	b, okB := urlOrigin(right)
	return okA && okB && a == b
}

func urlOrigin(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "" {
		return "", false
	}
	port := parsed.Port()
	if port == "" {
		switch scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port), true
}

// oAuth2IdentityFields are the generic OAuth2 fields that decide which
// authorization server and client a stored token belongs to.
var oAuth2IdentityFields = []string{"grantType", "authUrl", "accessTokenUrl", "clientId", "scope"}

// ForgetStaleOAuth2Tokens clears the stored tokens in merged, the payload an
// update is about to store, when the update changes which server, client or
// scope they were issued by. A token from one authorization server must not be
// refreshed against another — the refresh token would be sent to a token
// endpoint that did not issue it — and a token issued for a narrower scope must
// not read as the wider one now asked for. stored is the payload before the
// update. An update that writes tokens itself (Connect, a refresh) changes none
// of these fields, so it keeps what it wrote.
func ForgetStaleOAuth2Tokens(typeID string, stored, merged map[string]string) {
	if !IsOAuth2(typeID) {
		return
	}
	for _, key := range oAuth2IdentityFields {
		if strings.TrimSpace(merged[key]) != strings.TrimSpace(stored[key]) {
			for _, token := range []string{"access_token", "refresh_token", "expiry"} {
				if _, present := merged[token]; present {
					merged[token] = ""
				}
			}
			return
		}
	}
}
