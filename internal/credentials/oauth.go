package credentials

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const (
	GoogleDriveOAuthType = "googleDriveOAuth2Api"
	GmailOAuthType       = "gmailOAuth2"
	// GoogleSheetsOAuthType and GoogleSheetsTriggerOAuthType are n8n's own
	// credential type IDs, byte for byte. n8n keeps the action node and the
	// trigger on separate types, so an imported workflow names one or the
	// other and each must land on the type it names.
	GoogleSheetsOAuthType        = "googleSheetsOAuth2Api"
	GoogleSheetsTriggerOAuthType = "googleSheetsTriggerOAuth2Api"
	// GoogleCalendarOAuthType and GoogleDocsOAuthType are n8n's own IDs too.
	// The Google Calendar node and its trigger share one type, as in n8n.
	GoogleCalendarOAuthType = "googleCalendarOAuth2Api"
	GoogleDocsOAuthType     = "googleDocsOAuth2Api"
	// GoogleTasksOAuthType is n8n's ID for the Google Tasks node's credential.
	GoogleTasksOAuthType = "googleTasksOAuth2Api"
	// LinkedInOAuthType is n8n's ID for the LinkedIn node's credential. It
	// holds a pasted access token: it has no Connect flow.
	LinkedInOAuthType = "linkedInOAuth2Api"
	// YouTubeOAuthType is n8n's ID for the YouTube node's credential, which
	// n8n's HTTP Request node also names as a predefined credential type.
	YouTubeOAuthType = "youTubeOAuth2Api"
	// n8n's Google Analytics type: the Google Analytics node reads GA4
	// reports with it, and an HTTP Request in Predefined Credential Type mode
	// signs with it, as n8n's templates do.
	GoogleAnalyticsOAuthType = "googleAnalyticsOAuth2Api"
	// GoogleOAuth2Type is n8n's generic Google type: the scopes are the
	// credential's own, so it signs any Google API an HTTP Request in
	// Predefined Credential Type mode calls under them.
	GoogleOAuth2Type = "googleOAuth2Api"
	// GoogleAdsOAuthType is n8n's Google Ads type: OAuth2 under the adwords
	// scope plus the developer token every Google Ads API call carries.
	GoogleAdsOAuthType = "googleAdsOAuth2Api"
	googleTokenURL     = "https://oauth2.googleapis.com/token"
	googleAuthURL      = "https://accounts.google.com/o/oauth2/v2/auth"
)

// GoogleDefaultDomains is the host allowlist every Google credential gets when
// the author saved none. A Drive or Gmail call without this fails the credential
// host check against googleapis.com. It is both Google types' DefaultDomains,
// the mechanism every fixed-host type now shares.
var GoogleDefaultDomains = []string{
	"googleapis.com",
	"*.googleapis.com",
	"accounts.google.com",
	"www.google.com",
	"googleusercontent.com",
	"*.googleusercontent.com",
}

func googleOAuthType(id, display, description, scope string) Type {
	return Type{
		ID: id, DisplayName: display, Description: description,
		Properties: []property.PropertyDefinition{
			{Key: "clientId", Label: "Client ID", Kind: property.KindString,
				Description: "From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID)."},
			{Key: "clientSecret", Label: "Client secret", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "From your Google Cloud OAuth client. Leave empty to use the platform client."},
			{Key: "access_token", Label: "Access token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect. Do not paste tokens."},
			{Key: "refresh_token", Label: "Refresh token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true}},
			{Key: "expiry", Label: "Token expiry", Kind: property.KindString,
				Description: "RFC3339 timestamp written by Connect."},
			{Key: "scope", Label: "Scope", Kind: property.KindString, Default: scope},
			{Key: GoogleAccountField, Label: "Connected account", Kind: property.KindString,
				Description: "Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored."},
		},
		Secrets:        []string{"clientSecret", "access_token", "refresh_token"},
		Authenticate:   &Authentication{Placement: PlacementBearer, Value: "{{ access_token }}"},
		Test:           &TestRequest{URL: "https://www.googleapis.com/oauth2/v3/userinfo"},
		DefaultDomains: GoogleDefaultDomains,
	}
}

// googleSheetsOAuthType is a Google type whose Test button asks Drive who the
// signed-in user is. The shared probe, the OAuth userinfo endpoint, needs a
// profile scope that a Sheets credential does not request; the Drive "about"
// call is answered under the metadata scope every Sheets type asks for.
func googleSheetsOAuthType(id, display, description, scope string) Type {
	credentialType := googleOAuthType(id, display, description, scope)
	credentialType.Test = &TestRequest{
		URL: "https://www.googleapis.com/drive/v3/about?fields=user",
		// An operator may drop the Drive scope (the url and id pickers need none),
		// and Google then refuses this call to a token that is itself good.
		ForbiddenNote: "the token is valid, but the Drive scope this check uses is not granted. " +
			"The spreadsheet list will be empty; choose a spreadsheet By URL or By ID.",
	}
	return credentialType
}

// googleCalendarOAuthType is a Google type whose Test button lists one entry of
// the signed-in user's calendar list, a call the calendar scope answers. The
// shared userinfo probe needs a profile scope this type does not ask for.
func googleCalendarOAuthType(id, display, description, scope string) Type {
	credentialType := googleOAuthType(id, display, description, scope)
	credentialType.Test = &TestRequest{URL: "https://www.googleapis.com/calendar/v3/users/me/calendarList?maxResults=1"}
	return credentialType
}

// googleTasksOAuthType is a Google type whose Test button lists one of the
// signed-in user's task lists, a call the tasks scope answers. It records no
// account label: no call under that scope names the account's address.
func googleTasksOAuthType(id, display, description, scope string) Type {
	credentialType := googleOAuthType(id, display, description, scope)
	credentialType.Test = &TestRequest{URL: "https://tasks.googleapis.com/tasks/v1/users/@me/lists?maxResults=1"}
	return credentialType
}

// googleDocsOAuthType is a Google type whose Test button asks Drive who the
// signed-in user is: the drive.file scope a Docs credential asks for, to place
// a new document in a folder, answers Drive's "about" call.
func googleDocsOAuthType(id, display, description, scope string) Type {
	credentialType := googleOAuthType(id, display, description, scope)
	credentialType.Test = &TestRequest{URL: "https://www.googleapis.com/drive/v3/about?fields=user"}
	return credentialType
}

// youTubeOAuthType is a Google type whose Test button asks for the signed-in
// account's own channel ID, a call the youtube scope answers. It records no
// account label: YouTube names a channel, not an address, and the scopes this
// type asks for answer no call that names the account's address.
func youTubeOAuthType(id, display, description, scope string) Type {
	credentialType := googleOAuthType(id, display, description, scope)
	credentialType.Test = &TestRequest{URL: "https://www.googleapis.com/youtube/v3/channels?part=id&mine=true"}
	return credentialType
}

// googleAnalyticsOAuthType is a Google type whose Test button lists one of the
// signed-in user's Analytics account summaries, a call the read-only Analytics
// scope answers. Its account address is not looked up: no call under that
// scope names it.
func googleAnalyticsOAuthType(id, display, description, scope string) Type {
	credentialType := googleOAuthType(id, display, description, scope)
	credentialType.Test = &TestRequest{URL: "https://analyticsadmin.googleapis.com/v1beta/accountSummaries?pageSize=1"}
	return credentialType
}

// googleGenericOAuthType is n8n's googleOAuth2Api: a Google sign-in whose
// scopes the owner chooses, since n8n's templates sign Google APIs no node
// here covers with it (Search Console, Ads reporting, Slides and more). The
// scope field is required and has no default: Connect asks Google for exactly
// what the owner typed, and nothing is guessed. It has no Test: no one call
// answers under every set of scopes, and a probe that fails for a token that
// is good would say the credential is broken when it is not.
func googleGenericOAuthType() Type {
	credentialType := googleOAuthType(GoogleOAuth2Type, "Google OAuth2 API",
		"Connects to any Google API under the scopes you list. Client ID and secret can be from your Google Cloud project or the platform app.", "")
	credentialType.Test = nil
	for index, field := range credentialType.Properties {
		if field.Key == "scope" {
			field.Required = true
			field.Description = "The Google OAuth scopes to ask for, separated by spaces, such as " +
				"https://www.googleapis.com/auth/webmasters.readonly. Connect asks Google for exactly these; " +
				"change them and press Connect again to sign in under the new ones."
			credentialType.Properties[index] = field
		}
	}
	return credentialType
}

// googleAdsOAuthType is n8n's googleAdsOAuth2Api: a Google sign-in under the
// adwords scope, and the developer token from the Google Ads API Center.
// Google Ads refuses a call without that token, so the credential adds the
// developer-token header to any request that does not carry one already. It
// has no Test: the only cheap call, listAccessibleCustomers, sits under an
// API version Google retires every year, and a pinned version would start to
// fail a credential that still works.
func googleAdsOAuthType() Type {
	credentialType := googleOAuthType(GoogleAdsOAuthType, "Google Ads OAuth2",
		"Connects to the Google Ads API. Client ID and secret can be from your Google Cloud project or the platform app; the developer token is your Google Ads manager account's.",
		"https://www.googleapis.com/auth/adwords")
	credentialType.Test = nil
	credentialType.Properties = append(credentialType.Properties, property.PropertyDefinition{
		Key: "developerToken", Label: "Developer token", Kind: property.KindString, Required: true,
		TypeOptions: &property.TypeOptions{Password: true},
		Description: "From the API Center of your Google Ads manager account. Sent as the developer-token header unless a request sets its own.",
	})
	credentialType.Secrets = append(credentialType.Secrets, "developerToken")
	credentialType.Authenticate = &Authentication{
		Placement: PlacementBearer, Value: "{{ access_token }}",
		DefaultHeader: "developer-token", DefaultHeaderValue: "{{ developerToken }}",
	}
	return credentialType
}

// IsGoogleOAuth reports whether a stored credential type talks to Google.
func IsGoogleOAuth(typeID string) bool {
	switch typeID {
	case GoogleDriveOAuthType, GmailOAuthType, GoogleSheetsOAuthType, GoogleSheetsTriggerOAuthType,
		GoogleCalendarOAuthType, GoogleDocsOAuthType, GoogleTasksOAuthType, GoogleAnalyticsOAuthType, YouTubeOAuthType,
		GoogleOAuth2Type, GoogleAdsOAuthType:
		return true
	default:
		return false
	}
}

// OAuthConnected reports whether an OAuth credential has an account signed in,
// and whether the question applies to its type at all.
//
// It is answered from a record read without its payload: connected means the
// store recorded a refresh token as set, which is what lets the credential
// keep working after the first access token expires. A row written before the
// store kept that record cannot say, so it is read from the token expiry
// Connect writes beside the tokens, which is not secret.
//
// A generic OAuth2 credential is asked the same question only when its grant
// signs a person in; a client-credentials one has no account to connect. It
// counts as connected once it holds an access token, since a provider need not
// issue a refresh token at all.
func OAuthConnected(record Record) (connected, isOAuth bool) {
	if IsOAuth2(record.Type) {
		if !UsesConnect(record.Type, record.Fields) {
			return false, false
		}
		if record.SetSecrets == nil {
			return strings.TrimSpace(record.Fields["expiry"]) != "", true
		}
		for _, key := range record.SetSecrets {
			if key == "access_token" || key == "refresh_token" {
				return true, true
			}
		}
		return false, true
	}
	if !IsConnectOAuth(record.Type) {
		return false, false
	}
	// A Slack app issues a refresh token only when it rotates tokens; one
	// that does not holds a token that never expires. Either way the bot
	// token is what Connect wrote.
	connectedBy := "refresh_token"
	if IsSlackOAuth(record.Type) {
		connectedBy = "access_token"
	}
	if record.SetSecrets == nil {
		if IsSlackOAuth(record.Type) {
			return strings.TrimSpace(record.Fields[GoogleAccountField]) != "" || strings.TrimSpace(record.Fields["expiry"]) != "", true
		}
		return strings.TrimSpace(record.Fields["expiry"]) != "", true
	}
	for _, key := range record.SetSecrets {
		if key == connectedBy {
			return true, true
		}
	}
	return false, true
}

// GoogleDefaultScope is the scope list Connect asks for when a credential was
// saved with none: the default its own type declares. It is empty for a type
// that is not a Google one.
func GoogleDefaultScope(typeID string) string {
	if !IsGoogleOAuth(typeID) {
		return ""
	}
	definition, found := Lookup(typeID)
	if !found {
		return ""
	}
	for _, field := range definition.Fields {
		if field.Key == "scope" {
			return strings.TrimSpace(field.Default)
		}
	}
	return ""
}

// OAuthState is the CSRF payload the Connect popup round-trips through Google.
//
// The signature proves the server minted it; it does not prove who is holding
// it. NonceHash is what does: the start response sets the nonce as an HttpOnly
// cookie in the browser that asked, and the callback accepts the state only
// from a browser presenting that nonce. Without it, a state is a bearer token —
// anyone could send their authorize URL to someone else, and the victim's
// Google tokens would be stored in the sender's credential.
//
// The state carries the nonce's hash, not the nonce, because the state travels
// in URLs (Google's, the browser history, a proxy log) and the cookie value
// must not.
type OAuthState struct {
	TenantID     string `json:"tenantId"`
	CredentialID string `json:"credentialId"`
	Origin       string `json:"origin,omitempty"`
	NonceHash    string `json:"nonce,omitempty"`
	Expiry       int64  `json:"exp"`
}

// OAuthStateKeyInfo is the HKDF purpose the OAuth signing key is derived from
// the credential master key under. The state signature and the PKCE verifier
// are both made with that derived key, never with the master key itself, so
// nothing the Connect flow puts in a URL or a cookie was computed with the key
// that seals every stored secret.
const OAuthStateKeyInfo = "kilasflow/oauth-state/v1"

// OAuthStateTTL is how long a Connect popup has to come back.
const OAuthStateTTL = 10 * time.Minute

// NewOAuthNonce returns a fresh random nonce for one Connect popup.
func NewOAuthNonce() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("oauth nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// OAuthNonceHash is what a state carries in place of its nonce.
func OAuthNonceHash(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// MatchesNonce reports whether nonce is the one this state was signed with.
func (state OAuthState) MatchesNonce(nonce string) bool {
	if nonce == "" || state.NonceHash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(OAuthNonceHash(nonce)), []byte(state.NonceHash)) == 1
}

// PKCEVerifier derives the RFC 7636 code verifier for one Connect popup.
//
// It is derived rather than stored: HMAC of the browser's nonce under the
// server key, so the callback can recompute it from the cookie it is handed,
// nothing has to be kept between start and callback, and neither the nonce
// alone nor anything in a URL is enough to compute it. The label keeps this
// use of the key apart from the state signature.
func PKCEVerifier(secret []byte, nonce string) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte("kilasflow-oauth-pkce\x00" + nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// PKCEChallenge is the S256 transform of a verifier.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func SignOAuthState(secret []byte, state OAuthState) (string, error) {
	if len(secret) == 0 {
		return "", fmt.Errorf("oauth signing key is not configured")
	}
	if state.Expiry == 0 {
		state.Expiry = time.Now().Add(OAuthStateTTL).Unix()
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func ParseOAuthState(secret []byte, raw string) (OAuthState, error) {
	encoded, sig, ok := strings.Cut(raw, ".")
	if !ok {
		return OAuthState{}, fmt.Errorf("oauth state is malformed")
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(encoded))
	want := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(want, got) {
		return OAuthState{}, fmt.Errorf("oauth state is not valid")
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return OAuthState{}, fmt.Errorf("oauth state is malformed")
	}
	var state OAuthState
	if err := json.Unmarshal(payload, &state); err != nil {
		return OAuthState{}, fmt.Errorf("oauth state is malformed")
	}
	if time.Now().Unix() > state.Expiry {
		return OAuthState{}, fmt.Errorf("oauth state has expired")
	}
	if state.NonceHash == "" {
		// Minted before the browser binding existed, or by something that is
		// not this server's start: either way there is nothing to bind it to.
		return OAuthState{}, fmt.Errorf("oauth state is not bound to a browser: start Connect again")
	}
	return state, nil
}

// GoogleAuthorizeURL builds the consent URL. codeChallenge is the S256 PKCE
// challenge; Google then refuses to exchange the code without its verifier, so
// a code lifted from the redirect is useless to anyone but this server.
func GoogleAuthorizeURL(clientID, redirectURI, scope, state, codeChallenge string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("redirect_uri", redirectURI)
	values.Set("response_type", "code")
	values.Set("access_type", "offline")
	values.Set("prompt", "consent")
	values.Set("include_granted_scopes", "true")
	values.Set("scope", scope)
	values.Set("state", state)
	values.Set("code_challenge", codeChallenge)
	values.Set("code_challenge_method", "S256")
	return googleAuthURL + "?" + values.Encode()
}

// ExchangeGoogleCode trades an authorization code for tokens. codeVerifier is
// the PKCE verifier the authorize URL's challenge was made from, and it is
// required: every code this server asks for was requested with a challenge.
func ExchangeGoogleCode(ctxClient *http.Client, tokenURL, clientID, clientSecret, redirectURI, code, codeVerifier string) (map[string]string, error) {
	if strings.TrimSpace(codeVerifier) == "" {
		return nil, fmt.Errorf("google code exchange needs the PKCE code verifier")
	}
	return postGoogleToken(ctxClient, tokenURL, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"redirect_uri":  {redirectURI},
		"code_verifier": {codeVerifier},
	})
}

func RefreshGoogleToken(ctxClient *http.Client, tokenURL, clientID, clientSecret, refreshToken string) (map[string]string, error) {
	return postGoogleToken(ctxClient, tokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
	})
}

func TokenNeedsRefresh(fields map[string]string, now time.Time) bool {
	if strings.TrimSpace(fields["refresh_token"]) == "" {
		return false
	}
	raw := strings.TrimSpace(fields["expiry"])
	if raw == "" {
		return strings.TrimSpace(fields["access_token"]) == ""
	}
	expiry, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return true
	}
	return !expiry.After(now.Add(2 * time.Minute))
}

func MergeGoogleToken(fields, token map[string]string) map[string]string {
	merged := map[string]string{}
	for key, value := range fields {
		merged[key] = value
	}
	for key, value := range token {
		if strings.TrimSpace(value) != "" {
			merged[key] = value
		}
	}
	return merged
}

// postGoogleToken is the generic token request with Google's client: the ID
// and secret in the body, as Google's documentation sends them, and Google's
// own endpoint when the caller names none. The granted scope is kept, because
// a Google credential's scope field is what Connect reports back.
func postGoogleToken(client *http.Client, tokenURL string, values url.Values) (map[string]string, error) {
	if client == nil {
		return nil, fmt.Errorf("oauth token http client is not configured")
	}
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = googleTokenURL
	}
	form := url.Values{}
	for key, entries := range values {
		if key == "client_id" || key == "client_secret" {
			continue
		}
		form[key] = entries
	}
	fields, scope, err := requestOAuth2Token(context.Background(), client, nil, OAuth2Client{
		TokenURL: tokenURL, ClientID: values.Get("client_id"), ClientSecret: values.Get("client_secret"),
		ClientAuth: OAuth2ClientAuthBody,
	}, form)
	if err != nil {
		return nil, fmt.Errorf("oauth token request: %w", err)
	}
	if fields["expiry"] == "" {
		// Google always states a lifetime; an answer without one leaves the
		// stored expiry as it was rather than clearing it, as before.
		delete(fields, "expiry")
	}
	if scope != "" {
		fields["scope"] = scope
	}
	return fields, nil
}

// GoogleAccountField is the non-secret field Connect records the signed-in
// account's email address in. The server writes it; a client never does.
const GoogleAccountField = "account"

// googleIdentityTimeout bounds the identity call. A person is waiting on the
// Connect popup, and the answer is a label, not something worth waiting for.
const googleIdentityTimeout = 5 * time.Second

// googleIdentityURL is the call that names the signed-in account under the
// scopes a credential type already asks for, so no profile scope has to be
// added to the consent screen: Gmail's own profile for a Gmail credential, and
// Drive's "about" for the types that hold a Drive scope (the Sheets types ask
// for drive.metadata.readonly, which answers it).
func googleIdentityURL(typeID string) string {
	switch typeID {
	case GmailOAuthType:
		return "https://gmail.googleapis.com/gmail/v1/users/me/profile"
	case GoogleDriveOAuthType, GoogleSheetsOAuthType, GoogleSheetsTriggerOAuthType, GoogleDocsOAuthType:
		return "https://www.googleapis.com/drive/v3/about?fields=user(emailAddress)"
	case GoogleCalendarOAuthType:
		// A user's primary calendar is named by their address.
		return "https://www.googleapis.com/calendar/v3/calendars/primary?fields=id"
	case MicrosoftOutlookOAuthType, MicrosoftExcelOAuthType:
		return microsoftIdentityURL
	case RedditOAuthType:
		return redditIdentityURL
	case SlackOAuthType:
		return slackIdentityURL
	}
	return ""
}

// FetchGoogleAccount is FetchOAuthAccount, under the name the Google types
// first had it by.
func FetchGoogleAccount(ctx context.Context, client *http.Client, typeID, endpoint, accessToken string) (string, error) {
	return FetchOAuthAccount(ctx, client, typeID, endpoint, accessToken)
}

// FetchOAuthAccount asks the provider which account a fresh access token
// belongs to and returns its email address: Google for a Google type,
// Microsoft Graph's /me for a Microsoft one.
//
// endpoint is empty in production and a stub's URL in tests. The request is
// held to the host it is sent to: a redirect elsewhere stops the chain rather
// than carrying the token along. Nothing but the address is read from the
// answer, and an error never includes the token or the response body.
func FetchOAuthAccount(ctx context.Context, client *http.Client, typeID, endpoint, accessToken string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("account identity http client is not configured")
	}
	if IsSlackOAuth(typeID) {
		// auth.test names a workspace, not an address, and answers 200 to a
		// token it refused.
		return fetchSlackAccount(ctx, client, endpoint, accessToken)
	}
	if IsSupabaseOAuth(typeID) {
		// A list of projects, which names the organization that was connected.
		return fetchSupabaseAccount(ctx, client, endpoint, accessToken)
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = googleIdentityURL(typeID)
	}
	if endpoint == "" {
		return "", fmt.Errorf("credential type %q has no identity call", typeID)
	}
	ctx, cancel := context.WithTimeout(ctx, googleIdentityTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, safehttp.CredentialScope{Unbounded: true}),
		http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("account identity request could not be built")
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	if IsRedditOAuth(typeID) {
		request.Header.Set("User-Agent", RedditUserAgent)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("account identity request failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("account identity response could not be read")
	}
	if response.StatusCode >= 300 {
		return "", fmt.Errorf("account identity request answered %d", response.StatusCode)
	}
	// Gmail answers {"emailAddress": …}; Drive answers {"user": {"emailAddress": …}};
	// Calendar's primary calendar answers {"id": …}, the account's address;
	// Graph's /me answers {"mail": …, "userPrincipalName": …}, mail empty for
	// an account with no mailbox address of its own.
	var decoded struct {
		ID           string `json:"id"`
		EmailAddress string `json:"emailAddress"`
		User         struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"user"`
		Mail              string `json:"mail"`
		UserPrincipalName string `json:"userPrincipalName"`
		// Reddit's /api/v1/me names the user, not an address.
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return "", fmt.Errorf("account identity response is not JSON")
	}
	if IsRedditOAuth(typeID) {
		account := redditAccount(decoded.Name)
		if account == "" {
			return "", fmt.Errorf("account identity response names no account")
		}
		return account, nil
	}
	address := ""
	if IsMicrosoftOAuth(typeID) {
		address = strings.TrimSpace(decoded.Mail)
		if address == "" {
			address = strings.TrimSpace(decoded.UserPrincipalName)
		}
	} else {
		address = strings.TrimSpace(decoded.EmailAddress)
		if address == "" {
			address = strings.TrimSpace(decoded.User.EmailAddress)
		}
		if address == "" && typeID == GoogleCalendarOAuthType {
			address = strings.TrimSpace(decoded.ID)
		}
	}
	if !plausibleAddress(address) {
		return "", fmt.Errorf("account identity response names no account")
	}
	return address, nil
}

// SameOAuthAccount reports whether two recorded accounts are known to be the
// same: both named, and equal but for case. An account not named is never the
// same as another, because nothing says it is.
func SameOAuthAccount(stored, signedIn string) bool {
	stored, signedIn = strings.TrimSpace(stored), strings.TrimSpace(signedIn)
	return stored != "" && signedIn != "" && strings.EqualFold(stored, signedIn)
}

// plausibleAddress is a shape check on what will be stored and shown as an
// account label: an address of sane length with no control characters.
func plausibleAddress(address string) bool {
	if len(address) < 3 || len(address) > 320 || !strings.Contains(address, "@") {
		return false
	}
	for _, char := range address {
		if char < 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

// OAuthAccount is the account an OAuth credential is connected as, or empty:
// for a credential that is not connected, one connected before the account was
// recorded, and one whose identity call failed.
func OAuthAccount(record Record) string {
	if connected, _ := OAuthConnected(record); !connected {
		return ""
	}
	return strings.TrimSpace(record.Fields[GoogleAccountField])
}

// SameSignIn reports whether stored, a credential's payload as it is stored
// now, still holds the sign-in that held, its resolved payload from before a
// token request, was made with. It is asked before the request's answer is
// stored.
//
// The refresh token names the sign-in: a renewal is the only thing besides
// Connect and an edit that replaces it, and a renewal of one credential runs
// alone. An access token is no measure, since Connect can keep the refresh
// token of the same account beside a new one, and the answer then still
// belongs to it. A generic OAuth2 credential is also compared by its server,
// client, grant and scope, because a client-credentials token has no refresh
// token to tell it by.
//
// A field stored as an ext:// reference is the same: Connect writes tokens,
// never references.
func SameSignIn(typeID string, held, stored map[string]string) bool {
	keys := []string{"refresh_token"}
	if IsSlackOAuth(typeID) {
		keys = append(keys, slackUserRefreshField)
	}
	if IsOAuth2(typeID) {
		keys = append(keys, oAuth2IdentityFields...)
	}
	for _, key := range keys {
		if !IsReference(stored[key]) && strings.TrimSpace(held[key]) != strings.TrimSpace(stored[key]) {
			return false
		}
	}
	return true
}

// ForgetStaleGoogleAccount empties the recorded account in merged, the payload
// an update is about to store, when it no longer describes the credential: the
// refresh token is gone (disconnected), or the OAuth client changed, and a
// sign-in made through another client says nothing about this one. stored is
// the payload before the update.
func ForgetStaleGoogleAccount(typeID string, stored, merged map[string]string) {
	if !IsConnectOAuth(typeID) {
		return
	}
	if _, recorded := merged[GoogleAccountField]; !recorded {
		return
	}
	disconnected := strings.TrimSpace(merged["refresh_token"]) == ""
	if IsSlackOAuth(typeID) {
		// A Slack app that does not rotate tokens has no refresh token.
		disconnected = strings.TrimSpace(merged["access_token"]) == ""
	}
	clientChanged := strings.TrimSpace(merged["clientId"]) != strings.TrimSpace(stored["clientId"])
	if disconnected || clientChanged {
		merged[GoogleAccountField] = ""
	}
}
