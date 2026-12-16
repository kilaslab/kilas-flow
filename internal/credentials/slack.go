package credentials

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// SlackOAuthType is n8n's credential type ID for a Slack app connected with
// OAuth, byte for byte, so an imported workflow asks for a credential of the
// name it was authored against. It signs in through Slack's OAuth v2 install
// flow with the same Connect popup and browser-bound state as the Google,
// Microsoft and Reddit types, against an app the owner creates at
// api.slack.com/apps.
//
// One sign-in can issue two tokens. The bot token (xoxb-) answers the bot
// scopes and is what the Slack node sends by default; the user token (xoxp-)
// answers the user scopes and is what message search needs, because Slack's
// search.messages takes no bot token. Both are stored.
const SlackOAuthType = "slackOAuth2Api"

// SlackDefaultScope is the bot scope Connect asks for when the credential
// names none: posting (and under a custom name and icon), reading the
// channels the bot is in and their threads, and reading members, their
// presence and their profiles. Everything the Slack node runs with a bot
// token.
const SlackDefaultScope = "chat:write chat:write.customize channels:read channels:history groups:read groups:history " +
	"im:history mpim:history users:read users.profile:read"

// SlackDefaultUserScope is the user scope asked for beside it, which is what
// message search needs. Clearing it connects the bot alone.
const SlackDefaultUserScope = "search:read"

const (
	// slackAuthorizeURL is where Connect sends the browser.
	slackAuthorizeURL = "https://slack.com/oauth/v2/authorize"
	// SlackTokenURL is oauth.v2.access, for the code exchange and, for an app
	// with token rotation on, every refresh.
	SlackTokenURL = "https://slack.com/api/oauth.v2.access"
	// slackIdentityURL names the workspace and the identity a token belongs
	// to, and needs no scope.
	slackIdentityURL = "https://slack.com/api/auth.test"
)

// SlackUserTokenField and the two beside it hold the user token Connect was
// issued for the user scopes, its refresh token when the app rotates tokens,
// and its expiry. The bot token is access_token, as on every Connect type.
const (
	SlackUserTokenField   = "user_access_token"
	slackUserRefreshField = "user_refresh_token"
	slackUserExpiryField  = "user_expiry"
	slackUserScopeField   = "userScope"
)

// slackErrorCode is the shape of a Slack error code. Only a code of this
// shape is repeated in an error.
var slackErrorCode = regexp.MustCompile(`^[a-z_.]{1,64}$`)

func slackOAuthType() Type {
	return Type{
		ID: SlackOAuthType, DisplayName: "Slack OAuth2 API",
		Description: "Connects a Slack app to a workspace. Create an app at api.slack.com/apps, add this instance's redirect URL " +
			"under OAuth & Permissions (Slack requires https), then enter its client ID and secret and press Connect.",
		Properties: []property.PropertyDefinition{
			{Key: "clientId", Label: "Client ID", Kind: property.KindString, Required: true,
				Description: "From your Slack app's Basic Information page."},
			{Key: "clientSecret", Label: "Client secret", Kind: property.KindString, Required: true,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "From your Slack app's Basic Information page."},
			{Key: "scope", Label: "Bot scopes", Kind: property.KindString, Default: SlackDefaultScope,
				Description: "Bot token scopes to ask for, separated by spaces or commas. The Slack node acts as the app's bot with them."},
			{Key: slackUserScopeField, Label: "User scopes", Kind: property.KindString, Default: SlackDefaultUserScope,
				Description: "User token scopes to ask for besides, separated by spaces or commas. Message search needs search:read, " +
					"which Slack grants only to a user token. Leave it empty to connect the bot alone."},
			{Key: "signatureSecret", Label: "Signing secret", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "From your Slack app's Basic Information page, as n8n's credential has it. The Slack node does not use it."},
			{Key: "access_token", Label: "Bot token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect. Do not paste tokens."},
			{Key: "refresh_token", Label: "Bot refresh token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect when the app has token rotation on."},
			{Key: "expiry", Label: "Bot token expiry", Kind: property.KindString,
				Description: "RFC3339 timestamp written by Connect when the app has token rotation on."},
			{Key: SlackUserTokenField, Label: "User token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect when user scopes were granted."},
			{Key: slackUserRefreshField, Label: "User refresh token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true}},
			{Key: slackUserExpiryField, Label: "User token expiry", Kind: property.KindString},
			{Key: GoogleAccountField, Label: "Connected account", Kind: property.KindString,
				Description: "The workspace and bot Connect signed in as. Written by Connect; a value sent by a client is ignored."},
		},
		Secrets: []string{"clientSecret", "signatureSecret", "access_token", "refresh_token", SlackUserTokenField, slackUserRefreshField},
		// The bot token. A node that needs the user token (message search)
		// places it itself, after the same host check.
		Authenticate:   &Authentication{Placement: PlacementBearer, Value: "{{ access_token }}"},
		Test:           &TestRequest{Method: "POST", URL: slackIdentityURL, ExpectJSONTrue: "ok"},
		DefaultDomains: []string{"slack.com"},
		HTTPSOnly:      true,
	}
}

// IsSlackOAuth reports whether a stored credential type signs in through
// Slack's OAuth v2 flow.
func IsSlackOAuth(typeID string) bool { return typeID == SlackOAuthType }

// slackScopeList is a scope field as Slack's authorize URL takes it: entries
// separated by commas, whatever the owner separated them with.
func slackScopeList(raw string) string {
	entries := strings.FieldsFunc(raw, func(char rune) bool { return char == ',' || char == ' ' || char == '\t' || char == '\n' })
	return strings.Join(entries, ",")
}

// SlackUserScope is the user scope Connect asks for: the credential's own, or
// the default when the field was never saved. A saved empty field asks for
// none, which connects the bot alone.
func SlackUserScope(fields map[string]string) string {
	value, saved := fields[slackUserScopeField]
	if !saved {
		return SlackDefaultUserScope
	}
	return strings.TrimSpace(value)
}

// SlackAuthorizeURL builds Slack's install URL.
//
// No PKCE challenge is sent. Slack offers PKCE only to an app that declares
// itself a public client, a switch Slack's support has to turn back, and
// such an app's refresh tokens then expire after 30 days. This server is a
// confidential client: the code is useless without the client secret only it
// holds, and the state is signed and bound to the browser that pressed
// Connect, as it is for every provider.
func SlackAuthorizeURL(clientID, redirectURI, botScope, userScope, state string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("scope", slackScopeList(botScope))
	if user := slackScopeList(userScope); user != "" {
		values.Set("user_scope", user)
	}
	values.Set("redirect_uri", redirectURI)
	values.Set("state", state)
	return slackAuthorizeURL + "?" + values.Encode()
}

// ExchangeSlackCode trades an authorization code for the bot token and, when
// user scopes were granted, the user token. The answer is the fields to store,
// every token field present so a reconnect never keeps a token the new
// sign-in did not issue.
func ExchangeSlackCode(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret, redirectURI, code string) (map[string]string, error) {
	answer, err := postSlackToken(ctx, client, tokenURL, clientID, clientSecret, url.Values{
		"code":         {code},
		"redirect_uri": {redirectURI},
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(answer.AccessToken) == "" || answer.TokenType != "bot" {
		return nil, fmt.Errorf("slack issued no bot token: add at least one bot scope to the credential and press Connect again")
	}
	fields := slackTokenFields(answer.slackToken, "access_token", "refresh_token", "expiry")
	fields["scope"] = strings.Join(strings.Split(strings.TrimSpace(answer.Scope), ","), " ")
	for key, value := range slackTokenFields(answer.AuthedUser, SlackUserTokenField, slackUserRefreshField, slackUserExpiryField) {
		fields[key] = value
	}
	return fields, nil
}

// RefreshSlackTokens renews a rotating credential's tokens that are close to
// expiry: the bot token with its refresh token, and the user token with its
// own. The answer is the fields Slack renewed, and it may be non-empty beside
// an error: Slack retires a refresh token the moment it answers, so a bot
// token renewed before the user token's refresh failed must still be stored.
// The caller holds the credential's renewal lease and stores the answer even
// when the run that asked has gone.
func RefreshSlackTokens(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret string, fields map[string]string, now time.Time) (map[string]string, error) {
	renewed := map[string]string{}
	for _, token := range []struct{ access, refresh, expiry, kind string }{
		{"access_token", "refresh_token", "expiry", "bot"},
		{SlackUserTokenField, slackUserRefreshField, slackUserExpiryField, "user"},
	} {
		refreshToken := strings.TrimSpace(fields[token.refresh])
		if !TokenNeedsRefresh(map[string]string{
			"refresh_token": refreshToken, "expiry": fields[token.expiry], "access_token": fields[token.access],
		}, now) {
			continue
		}
		answer, err := postSlackToken(ctx, client, tokenURL, clientID, clientSecret, url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {refreshToken},
		})
		if err == nil && (strings.TrimSpace(answer.AccessToken) == "" || (answer.TokenType != "" && answer.TokenType != token.kind)) {
			err = fmt.Errorf("slack answered the %s token refresh with no %s token", token.kind, token.kind)
		}
		if err != nil {
			return renewed, fmt.Errorf("the %s token: %w", token.kind, err)
		}
		for key, value := range slackTokenFields(answer.slackToken, token.access, token.refresh, token.expiry) {
			if value != "" {
				renewed[key] = value
			}
		}
	}
	return renewed, nil
}

// SlackTokenNeedsRefresh reports whether either token of a rotating Slack
// credential is within two minutes of its expiry. A credential whose app does
// not rotate tokens holds no refresh token and never needs one.
func SlackTokenNeedsRefresh(fields map[string]string, now time.Time) bool {
	if TokenNeedsRefresh(fields, now) {
		return true
	}
	return TokenNeedsRefresh(map[string]string{
		"refresh_token": fields[slackUserRefreshField],
		"expiry":        fields[slackUserExpiryField],
		"access_token":  fields[SlackUserTokenField],
	}, now)
}

// slackToken is one token in an oauth.v2.access answer: the bot's at the top
// level, the signed-in user's under authed_user.
type slackToken struct {
	AccessToken  string  `json:"access_token"`
	TokenType    string  `json:"token_type"`
	Scope        string  `json:"scope"`
	RefreshToken string  `json:"refresh_token"`
	ExpiresIn    float64 `json:"expires_in"`
}

type slackTokenAnswer struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	slackToken
	AuthedUser slackToken `json:"authed_user"`
}

// slackTokenFields names one token's fields: the token, its refresh token and
// its expiry, each written even when empty, so an answer without rotation
// clears what an earlier one with it left.
func slackTokenFields(token slackToken, access, refresh, expiry string) map[string]string {
	fields := map[string]string{access: strings.TrimSpace(token.AccessToken), refresh: strings.TrimSpace(token.RefreshToken), expiry: ""}
	if token.ExpiresIn > 0 {
		fields[expiry] = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	return fields
}

// postSlackToken calls oauth.v2.access. The client authenticates in the body,
// as Slack's documentation sends it. Slack answers 200 to a refused request
// and names the refusal in `error`, so the body is read whatever the status;
// no error carries the body, a token or the secret, only Slack's error code.
func postSlackToken(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret string, form url.Values) (slackTokenAnswer, error) {
	if client == nil {
		return slackTokenAnswer{}, fmt.Errorf("oauth token http client is not configured")
	}
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = SlackTokenURL
	}
	target, err := url.Parse(tokenURL)
	if err != nil || target.Host == "" {
		return slackTokenAnswer{}, fmt.Errorf("the Slack token URL is not a valid URL")
	}
	body := url.Values{}
	for key, values := range form {
		body[key] = append([]string(nil), values...)
	}
	body.Set("client_id", clientID)
	body.Set("client_secret", clientSecret)
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, oAuth2TokenTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, safehttp.CredentialScope{Unbounded: true}),
		http.MethodPost, target.String(), strings.NewReader(body.Encode()))
	if err != nil {
		return slackTokenAnswer{}, fmt.Errorf("the Slack token request could not be built")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return slackTokenAnswer{}, fmt.Errorf("the Slack token request failed: %w", safehttp.RedactError(err))
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return slackTokenAnswer{}, fmt.Errorf("the Slack token response could not be read")
	}
	var answer slackTokenAnswer
	parseErr := json.Unmarshal(raw, &answer)
	if response.StatusCode >= 300 {
		if parseErr == nil && slackErrorCode.MatchString(answer.Error) {
			return slackTokenAnswer{}, fmt.Errorf("slack's token endpoint answered %d (%s)", response.StatusCode, answer.Error)
		}
		return slackTokenAnswer{}, fmt.Errorf("slack's token endpoint answered %d", response.StatusCode)
	}
	if parseErr != nil {
		return slackTokenAnswer{}, fmt.Errorf("slack's token endpoint answered with a body that is not JSON")
	}
	if !answer.OK {
		if slackErrorCode.MatchString(answer.Error) {
			return slackTokenAnswer{}, fmt.Errorf("slack refused the token request (%s)", answer.Error)
		}
		return slackTokenAnswer{}, fmt.Errorf("slack refused the token request")
	}
	return answer, nil
}

// fetchSlackAccount names the workspace and the identity a token belongs to,
// with auth.test, as "Workspace (name)". Slack answers 200 to a refused
// token, so `ok` decides.
func fetchSlackAccount(ctx context.Context, client *http.Client, endpoint, accessToken string) (string, error) {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = slackIdentityURL
	}
	ctx, cancel := context.WithTimeout(ctx, googleIdentityTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(
		safehttp.WithCredentialScope(ctx, safehttp.CredentialScope{Unbounded: true}),
		http.MethodPost, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("account identity request could not be built")
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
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
	var decoded struct {
		OK   bool   `json:"ok"`
		Team string `json:"team"`
		User string `json:"user"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil || !decoded.OK {
		return "", fmt.Errorf("account identity response names no account")
	}
	account := slackAccount(decoded.Team, decoded.User)
	if account == "" {
		return "", fmt.Errorf("account identity response names no account")
	}
	return account, nil
}

// slackAccount is the label a workspace and identity are recorded under, or
// empty when the answer named no workspace or holds something that is not a
// plain name.
func slackAccount(team, user string) string {
	team, user = strings.TrimSpace(team), strings.TrimSpace(user)
	if team == "" || len(team)+len(user) > 200 {
		return ""
	}
	for _, char := range team + user {
		if char < 0x20 || char == 0x7f {
			return ""
		}
	}
	if user == "" {
		return team
	}
	return team + " (" + user + ")"
}
