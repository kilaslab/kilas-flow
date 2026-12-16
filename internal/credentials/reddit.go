package credentials

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
)

// RedditOAuthType is n8n's credential type ID for its Reddit node, byte for
// byte, so an imported workflow asks for a credential of the name it was
// authored against. It signs in through Reddit's own OAuth2 endpoints with the
// same Connect popup and browser-bound state as the Google and Microsoft
// types, against a "web app" the owner registers at reddit.com/prefs/apps.
const RedditOAuthType = "redditOAuth2Api"

// RedditUserAgent is the User-Agent every request this server sends to Reddit
// carries: the token requests, the account call and the API calls a node or
// an HTTP Request makes with the credential. Reddit asks every client to send
// a unique, descriptive one and throttles generic ones. It names the software
// and nothing about whoever runs it.
const RedditUserAgent = "server:kilasflow-reddit:v1 (+https://github.com/kilaslab/kilas-flow)"

// RedditDefaultScope is what Connect asks for when the credential names no
// scope: identity (the account, its preferences and trophies), mysubreddits
// (its karma), read (posts, comments, subreddits and users), history (a
// user's comments and submissions), submit (posts and comments) and edit
// (deleting them).
const RedditDefaultScope = "identity edit history mysubreddits read submit"

const (
	// redditAuthorizeURL is where Connect sends the browser. Reddit's sign-in
	// and token endpoints live on www.reddit.com; the API is on
	// oauth.reddit.com.
	redditAuthorizeURL = "https://www.reddit.com/api/v1/authorize"
	// RedditTokenURL is Reddit's token endpoint, for the code exchange and
	// every refresh.
	RedditTokenURL = "https://www.reddit.com/api/v1/access_token"
	// redditIdentityURL names the signed-in account under the identity scope.
	redditIdentityURL = "https://oauth.reddit.com/api/v1/me"
)

// RedditDefaultDomains holds the token to Reddit's API host when the author
// saved no allowlist. The sign-in host is not on it: the code exchange and the
// refresh go to the token endpoint by Connect and the refresh itself, never
// through the credential's allowlist.
var RedditDefaultDomains = []string{"oauth.reddit.com"}

// redditUsernamePattern is a Reddit username as Reddit allows one.
var redditUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,20}$`)

func redditOAuthType() Type {
	return Type{
		ID: RedditOAuthType, DisplayName: "Reddit OAuth2 API",
		Description: "Connects to a Reddit account. Create a \"web app\" at reddit.com/prefs/apps with this instance's redirect URL, " +
			"then enter its client ID (under the app's name) and secret and press Connect.",
		Properties: []property.PropertyDefinition{
			{Key: "clientId", Label: "Client ID", Kind: property.KindString, Required: true,
				Description: "The ID shown under your Reddit app's name."},
			{Key: "clientSecret", Label: "Client secret", Kind: property.KindString, Required: true,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Your Reddit app's secret. Only a \"web app\" has one; an installed or script app cannot connect here."},
			{Key: "access_token", Label: "Access token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect. Do not paste tokens."},
			{Key: "refresh_token", Label: "Refresh token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true}},
			{Key: "expiry", Label: "Token expiry", Kind: property.KindString,
				Description: "RFC3339 timestamp written by Connect."},
			{Key: "scope", Label: "Scope", Kind: property.KindString, Default: RedditDefaultScope,
				Description: "Reddit scopes to ask for, separated by spaces. Change them and press Connect again to sign in under the new ones."},
			{Key: GoogleAccountField, Label: "Connected account", Kind: property.KindString,
				Description: "The signed-in Reddit user. Written by Connect; a value sent by a client is ignored."},
		},
		Secrets: []string{"clientSecret", "access_token", "refresh_token"},
		// Reddit refuses or throttles a request without a descriptive
		// User-Agent, so the credential adds one to any request that names
		// none, an HTTP Request in Predefined Credential Type mode included.
		Authenticate: &Authentication{
			Placement: PlacementBearer, Value: "{{ access_token }}",
			DefaultHeader: "User-Agent", DefaultHeaderValue: RedditUserAgent,
		},
		Test:           &TestRequest{URL: redditIdentityURL},
		DefaultDomains: RedditDefaultDomains,
		HTTPSOnly:      true,
	}
}

// IsRedditOAuth reports whether a stored credential type signs in through
// Reddit's OAuth2 endpoints.
func IsRedditOAuth(typeID string) bool { return typeID == RedditOAuthType }

// RedditAuthorizeURL builds Reddit's consent URL. duration=permanent is what
// makes Reddit issue a refresh token; without it the connection ends with the
// first access token, an hour later.
//
// No PKCE challenge is sent: Reddit documents none, and a confidential web
// app's code is useless without the client secret, which only this server
// holds. The state is signed and bound to the browser that pressed Connect,
// as it is for every provider.
func RedditAuthorizeURL(clientID, redirectURI, scope, state string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("response_type", "code")
	values.Set("state", state)
	values.Set("redirect_uri", redirectURI)
	values.Set("duration", "permanent")
	values.Set("scope", scope)
	return redditAuthorizeURL + "?" + values.Encode()
}

// ExchangeRedditCode trades an authorization code for tokens at Reddit's
// token endpoint, the client authenticated with HTTP Basic as Reddit requires.
func ExchangeRedditCode(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret, redirectURI, code string) (map[string]string, error) {
	return postRedditToken(ctx, client, tokenURL, clientID, clientSecret, url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {redirectURI},
	})
}

// RefreshRedditToken asks Reddit for a new access token.
func RefreshRedditToken(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret, refreshToken string) (map[string]string, error) {
	return postRedditToken(ctx, client, tokenURL, clientID, clientSecret, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
}

func postRedditToken(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret string, form url.Values) (map[string]string, error) {
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = RedditTokenURL
	}
	fields, scope, err := requestOAuth2Token(ctx, client, nil, OAuth2Client{
		TokenURL: tokenURL, ClientID: clientID, ClientSecret: clientSecret,
		ClientAuth: OAuth2ClientAuthHeader, UserAgent: RedditUserAgent,
	}, form)
	if err != nil {
		return nil, err
	}
	if fields["expiry"] == "" {
		// Reddit always states a lifetime; an answer without one leaves the
		// stored expiry as it was rather than clearing it.
		delete(fields, "expiry")
	}
	if scope != "" {
		fields["scope"] = scope
	}
	return fields, nil
}

// redditAccount is the label a Reddit username is recorded under, or empty
// when the name is not one.
func redditAccount(name string) string {
	name = strings.TrimSpace(name)
	if !redditUsernamePattern.MatchString(name) {
		return ""
	}
	return "u/" + name
}
