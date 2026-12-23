package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// SupabaseOAuthType is n8n's credential type ID for its Supabase node's OAuth2
// sign-in, byte for byte. Connect signs a person in to their Supabase account
// through an OAuth app they register in their organization, with the same popup
// and PKCE as the Google types.
//
// Its token is the account's, for Supabase's Management API: it reads which
// projects there are and their API keys. It is not what a project's own REST
// API is called with; the Supabase node reads the project's key with it and
// sends that key to that project alone.
const SupabaseOAuthType = "supabaseOAuth2Api"

const (
	supabaseManagementHost = "api.supabase.com"
	supabaseManagementURL  = "https://" + supabaseManagementHost + "/v1"
	supabaseAuthorizeURL   = supabaseManagementURL + "/oauth/authorize"
	// SupabaseTokenURL is the token endpoint, for the code exchange and every
	// refresh.
	SupabaseTokenURL = supabaseManagementURL + "/oauth/token"
)

// SupabaseDefaultDomains holds the account's token to the Management API. No
// *.supabase.co host is on it: those are projects, and anyone can own one.
var SupabaseDefaultDomains = []string{supabaseManagementHost}

func supabaseOAuthType() Type {
	return Type{
		ID: SupabaseOAuthType, DisplayName: "Supabase OAuth2 API",
		Description: "Connects to a Supabase account, for the Supabase node. In your Supabase organization's settings, add an OAuth app " +
			"with this instance's redirect URL and read access to Projects and Secrets, then enter its client ID and secret and press Connect.",
		Properties: []property.PropertyDefinition{
			{Key: "clientId", Label: "Client ID", Kind: property.KindString, Required: true,
				Description: "From the OAuth app in your Supabase organization's settings."},
			{Key: "clientSecret", Label: "Client secret", Kind: property.KindString, Required: true,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "The OAuth app's client secret."},
			{Key: "access_token", Label: "Access token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true},
				Description: "Filled by Connect. Do not paste tokens."},
			{Key: "refresh_token", Label: "Refresh token", Kind: property.KindString,
				TypeOptions: &property.TypeOptions{Password: true}},
			{Key: "expiry", Label: "Token expiry", Kind: property.KindString,
				Description: "RFC3339 timestamp written by Connect."},
			{Key: GoogleAccountField, Label: "Connected account", Kind: property.KindString,
				Description: "The Supabase organization that was connected. Written by Connect; a value sent by a client is ignored."},
		},
		Secrets: []string{"clientSecret", "access_token", "refresh_token"},
		// Not a bearer placement any request could take: the Management API
		// answers this token with the keys of the account's projects, and an
		// HTTP Request would put them in an item.
		Authenticate:   &Authentication{Placement: PlacementSupabaseManagement},
		Test:           &TestRequest{URL: supabaseManagementURL + "/projects"},
		DefaultDomains: SupabaseDefaultDomains,
		HTTPSOnly:      true,
	}
}

// IsSupabaseOAuth reports whether a stored credential type signs in to a
// Supabase account.
func IsSupabaseOAuth(typeID string) bool { return typeID == SupabaseOAuthType }

// SupabaseAuthorizeURL builds Supabase's consent URL. It names no scope: what
// the token may do is set on the OAuth app.
func SupabaseAuthorizeURL(clientID, redirectURI, state, codeChallenge string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("redirect_uri", redirectURI)
	values.Set("response_type", "code")
	values.Set("state", state)
	values.Set("code_challenge", codeChallenge)
	values.Set("code_challenge_method", "S256")
	return supabaseAuthorizeURL + "?" + values.Encode()
}

// ExchangeSupabaseCode trades an authorization code for tokens, the client
// authenticated with HTTP Basic. codeVerifier is the PKCE verifier the
// authorize URL's challenge was made from.
func ExchangeSupabaseCode(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret, redirectURI, code, codeVerifier string) (map[string]string, error) {
	if strings.TrimSpace(codeVerifier) == "" {
		return nil, fmt.Errorf("the Supabase code exchange needs the PKCE code verifier")
	}
	return postSupabaseToken(ctx, client, tokenURL, clientID, clientSecret, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {codeVerifier},
	})
}

// RefreshSupabaseToken asks for a new access token. The answer may carry a new
// refresh token, which replaces the one spent.
func RefreshSupabaseToken(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret, refreshToken string) (map[string]string, error) {
	return postSupabaseToken(ctx, client, tokenURL, clientID, clientSecret, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
}

func postSupabaseToken(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret string, form url.Values) (map[string]string, error) {
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = SupabaseTokenURL
	}
	fields, _, err := requestOAuth2Token(ctx, client, nil, OAuth2Client{
		TokenURL: tokenURL, ClientID: clientID, ClientSecret: clientSecret, ClientAuth: OAuth2ClientAuthHeader,
	}, form)
	if err != nil {
		return nil, err
	}
	if fields["expiry"] == "" {
		// Supabase always states a lifetime; an answer without one leaves the
		// stored expiry as it was rather than clearing it.
		delete(fields, "expiry")
	}
	return fields, nil
}

// supabaseRef is a project's reference: 20 lower-case letters and digits. It
// becomes the first label of the host a project's key is sent to, so nothing
// else may pass.
var supabaseRef = regexp.MustCompile(`^[a-z0-9]{20}$`)

// IsSupabaseProjectRef reports whether text is a project's reference.
func IsSupabaseProjectRef(text string) bool { return supabaseRef.MatchString(text) }

// SupabaseProjectURL is the address of the project ref names, or an error for
// text that is not a reference.
func SupabaseProjectURL(ref string) (string, error) {
	if !IsSupabaseProjectRef(ref) {
		return "", fmt.Errorf("%q is not a Supabase project reference, which is 20 lower-case letters and digits", printable(ref, 40))
	}
	return "https://" + ref + ".supabase.co", nil
}

// SupabaseProject is one project the connected account can see.
type SupabaseProject struct {
	Ref    string
	Name   string
	Region string
	Status string
	// Organization is the slug of the organization that owns it.
	Organization string
}

// Unavailable says why a project's API cannot answer, or "" when it may.
func (project SupabaseProject) Unavailable() string {
	switch project.Status {
	case "INACTIVE", "PAUSING":
		return "is paused: restore it in the Supabase dashboard"
	case "REMOVED", "GOING_DOWN":
		return "was removed from Supabase"
	}
	return ""
}

func decodeSupabaseProjects(body []byte) ([]SupabaseProject, error) {
	var listed []struct {
		// Ref replaced ID, which older answers carry alone.
		ID           string `json:"id"`
		Ref          string `json:"ref"`
		Name         string `json:"name"`
		Region       string `json:"region"`
		Status       string `json:"status"`
		Slug         string `json:"organization_slug"`
		Organization string `json:"organization_id"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		return nil, errors.New("Supabase's list of projects was not the JSON expected")
	}
	projects := make([]SupabaseProject, 0, len(listed))
	for _, entry := range listed {
		project := SupabaseProject{Ref: entry.Ref, Name: entry.Name, Region: entry.Region, Status: entry.Status, Organization: entry.Slug}
		if project.Ref == "" {
			project.Ref = entry.ID
		}
		if project.Organization == "" {
			project.Organization = entry.Organization
		}
		if IsSupabaseProjectRef(project.Ref) {
			projects = append(projects, project)
		}
	}
	return projects, nil
}

// SupabaseManagement reads Supabase's Management API with a connected
// credential. It only ever reads, and only from the API's own fixed host: the
// account's token goes nowhere else, whatever domains the credential lists.
// No error of its holds anything from an answer's body, since one of them is a
// list of keys.
type SupabaseManagement struct {
	policy safehttp.Policy
	client *http.Client
}

// NewSupabaseManagement builds a reader over the instance's egress policy.
// client is nil in production, for the policy's own; a test passes one that
// reaches its stand-in.
func NewSupabaseManagement(policy safehttp.Policy, client *http.Client) *SupabaseManagement {
	if client == nil {
		client = safehttp.NewClient(policy)
	}
	bound := *client
	bound.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &SupabaseManagement{policy: policy, client: &bound}
}

const (
	// supabaseRefusalWait is how long a refusal stands: long enough that a busy
	// workflow does not spend the account's requests on it, short enough that
	// whoever puts it right need not wait.
	supabaseRefusalWait = 10 * time.Second
	// supabaseThrottleWait is for a 429 that says nothing of when to come back.
	supabaseThrottleWait    = 30 * time.Second
	supabaseMaxThrottleWait = 5 * time.Minute
)

// SupabaseRefusal is an answer of the Management API that asking again at once
// would not change.
type SupabaseRefusal struct {
	reason string
	// Wait is how long it is of no use to ask again.
	Wait time.Duration
	// Throttled marks a 429, which is about the account and not about what was
	// asked for.
	Throttled bool
}

func (refusal *SupabaseRefusal) Error() string { return refusal.reason }

func refusedBySupabase(reason string) error {
	return &SupabaseRefusal{reason: reason, Wait: supabaseRefusalWait}
}

// supabaseStatusError is an answer with a status that has no meaning of its own
// here. One of 500 and up is a fault that may pass at once, not a refusal.
func supabaseStatusError(status int, wanted string) error {
	reason := fmt.Sprintf("Supabase answered %d when asked for %s", status, wanted)
	if status >= 400 && status < 500 {
		return refusedBySupabase(reason)
	}
	return errors.New(reason)
}

// supabaseRetryAfter reads a 429's Retry-After, in seconds or as a date, within
// bounds.
func supabaseRetryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	wait := supabaseThrottleWait
	if seconds, err := strconv.ParseFloat(header, 64); err == nil {
		wait = time.Duration(min(max(seconds, 0), supabaseMaxThrottleWait.Seconds()) * float64(time.Second))
	} else if date, err := http.ParseTime(header); err == nil {
		wait = date.Sub(now)
	}
	return min(max(wait, time.Second), supabaseMaxThrottleWait)
}

// get reads one path under /v1 as the credential's account.
func (management *SupabaseManagement) get(ctx context.Context, record Record, fields map[string]string, path string) (int, []byte, error) {
	target, err := url.Parse(supabaseManagementURL + path)
	if err != nil {
		return 0, nil, errors.New("the Supabase request could not be built")
	}
	if err := management.policy.CheckURL(target); err != nil {
		return 0, nil, fmt.Errorf("Supabase's Management API is not allowed by this deployment's outbound policy: %w", safehttp.RedactError(err))
	}
	if !record.AllowsHost(target.Hostname()) {
		return 0, nil, fmt.Errorf("the credential's allowed domains leave out %s, which its sign-in is for", supabaseManagementHost)
	}
	token := strings.TrimSpace(fields["access_token"])
	if token == "" {
		return 0, nil, errors.New("the Supabase credential is not connected: open it and press Connect")
	}
	request, err := http.NewRequestWithContext(safehttp.WithCredentialScope(ctx, safehttp.NoRedirects()), http.MethodGet, target.String(), nil)
	if err != nil {
		return 0, nil, errors.New("the Supabase request could not be built")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := management.client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("Supabase's Management API could not be reached: %w", safehttp.RedactError(err))
	}
	defer response.Body.Close()
	body, truncated, err := management.policy.ReadBody(response.Body)
	if err != nil {
		return 0, nil, errors.New("Supabase's answer could not be read")
	}
	switch status := response.StatusCode; {
	case status == http.StatusUnauthorized:
		return status, nil, refusedBySupabase("Supabase refused the sign-in: open the Supabase credential and press Connect again")
	case status == http.StatusTooManyRequests:
		return status, nil, &SupabaseRefusal{
			reason: "Supabase's Management API answered 429, too many requests: try again in a minute",
			Wait:   supabaseRetryAfter(response.Header.Get("Retry-After"), time.Now()), Throttled: true,
		}
	case status >= 300 && status < 400:
		return status, nil, fmt.Errorf("Supabase's Management API answered %d, a redirect, which was not followed", status)
	case status >= 200 && status < 300 && truncated:
		return status, nil, errors.New("Supabase's answer exceeds the configured response size limit")
	}
	return response.StatusCode, body, nil
}

const (
	supabaseProjectsPermission = "the Supabase OAuth app may not read projects: give it read access to Projects in the organization's settings, then press Connect again"
	supabaseSecretsPermission  = "the Supabase OAuth app may not read API keys: give it read access to Secrets in the organization's settings, then press Connect again"
)

// Projects lists the projects the credential's account can see, by name.
func (management *SupabaseManagement) Projects(ctx context.Context, record Record, fields map[string]string) ([]SupabaseProject, error) {
	status, body, err := management.get(ctx, record, fields, "/projects")
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusForbidden:
		return nil, refusedBySupabase(supabaseProjectsPermission)
	case status != http.StatusOK:
		return nil, supabaseStatusError(status, "the account's projects")
	}
	projects, err := decodeSupabaseProjects(body)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(projects, func(left, right int) bool {
		return strings.ToLower(projects[left].Name) < strings.ToLower(projects[right].Name)
	})
	return projects, nil
}

// FindSupabaseProject is the project ref names among an account's, or an error
// that says why its key cannot be read: the account cannot see it, or it is
// paused or gone.
func FindSupabaseProject(projects []SupabaseProject, ref string) (SupabaseProject, error) {
	for _, project := range projects {
		if project.Ref != ref {
			continue
		}
		if reason := project.Unavailable(); reason != "" {
			return SupabaseProject{}, fmt.Errorf("the Supabase project %s %s", ref, reason)
		}
		return project, nil
	}
	return SupabaseProject{}, fmt.Errorf("the connected Supabase account cannot see a project %s: choose one from the list, or connect the organization that owns it", printable(ref, 40))
}

// ProjectKey reads the key a project's REST API is called with; the project is
// one of the account's own (FindSupabaseProject). Nothing is ever created: an
// account with no usable key is told to make one.
//
// The key bypasses row-level security. The caller sends it to the project's own
// address and keeps it out of everything it writes.
func (management *SupabaseManagement) ProjectKey(ctx context.Context, record Record, fields map[string]string, project SupabaseProject) (string, error) {
	if _, err := SupabaseProjectURL(project.Ref); err != nil {
		return "", err
	}
	status, body, err := management.get(ctx, record, fields, "/projects/"+project.Ref+"/api-keys?reveal=true")
	switch {
	case err != nil:
		return "", err
	case status == http.StatusForbidden:
		return "", refusedBySupabase(supabaseSecretsPermission)
	case status != http.StatusOK:
		return "", supabaseStatusError(status, "the API keys of project "+project.Ref)
	}
	return chooseSupabaseKey(project.Ref, body)
}

// supabaseKeyText is a key as Supabase issues one: a secret key or a JWT. A
// key Supabase shows masked holds other characters, and is not one to send.
var supabaseKeyText = regexp.MustCompile(`^[A-Za-z0-9._-]{16,}$`)

// chooseSupabaseKey picks the key to use: a secret key named kilasflow, so an
// owner can give this server one of its own to revoke, then the one named
// default, then the first, then the legacy service_role key.
func chooseSupabaseKey(ref string, body []byte) (string, error) {
	var listed []struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Key  string `json:"api_key"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		return "", errors.New("Supabase's list of API keys was not the JSON expected")
	}
	key, rank, masked := "", 0, false
	for _, entry := range listed {
		found := 0
		switch {
		case entry.Type == "secret" && entry.Name == "kilasflow":
			found = 4
		case entry.Type == "secret" && entry.Name == "default":
			found = 3
		case entry.Type == "secret":
			found = 2
		case (entry.Type == "legacy" || entry.Type == "") && entry.Name == "service_role":
			found = 1
		}
		if found == 0 {
			continue
		}
		if !supabaseKeyText.MatchString(entry.Key) {
			masked = true
			continue
		}
		if found > rank {
			key, rank = entry.Key, found
		}
	}
	switch {
	case key != "":
		return key, nil
	case masked:
		return "", refusedBySupabase("Supabase listed the project's secret keys without showing them: " + supabaseSecretsPermission)
	}
	return "", refusedBySupabase("the Supabase project " + ref + " has no secret key: create one under API Keys in the project's settings")
}

// supabaseAccount names the organization a token was granted for, from the
// projects it can see. An account with none, or whose projects are in more
// than one, has no one name.
func supabaseAccount(projects []SupabaseProject) string {
	organization := ""
	for _, project := range projects {
		if project.Organization == "" || (organization != "" && organization != project.Organization) {
			return ""
		}
		organization = project.Organization
	}
	if !supabaseSlug.MatchString(organization) {
		return ""
	}
	return "organization " + organization
}

var supabaseSlug = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// fetchSupabaseAccount is FetchOAuthAccount for a Supabase account.
func fetchSupabaseAccount(ctx context.Context, client *http.Client, endpoint, accessToken string) (string, error) {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = supabaseManagementURL + "/projects"
	}
	ctx, cancel := context.WithTimeout(ctx, googleIdentityTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(safehttp.WithCredentialScope(ctx, safehttp.NoRedirects()), http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("account identity request could not be built")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+accessToken)
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("account identity request failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("account identity response could not be read")
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("account identity request answered %d", response.StatusCode)
	}
	projects, err := decodeSupabaseProjects(body)
	if err != nil {
		return "", fmt.Errorf("account identity response is not a list of projects")
	}
	account := supabaseAccount(projects)
	if account == "" {
		return "", fmt.Errorf("account identity response names no one organization")
	}
	return account, nil
}

// runSupabaseTest is the Test button of a Supabase account: it lists the
// projects, and asks for the names of one project's keys, not the keys, since
// a node needs both permissions.
func runSupabaseTest(ctx context.Context, management *SupabaseManagement, record Record, fields map[string]string) (string, error) {
	projects, err := management.Projects(ctx, record, fields)
	if err != nil {
		return "", err
	}
	for _, project := range projects {
		if project.Unavailable() != "" {
			continue
		}
		status, _, err := management.get(ctx, record, fields, "/projects/"+project.Ref+"/api-keys")
		switch {
		case err != nil:
			return "", err
		case status == http.StatusForbidden:
			return "", refusedBySupabase(supabaseSecretsPermission)
		case status != http.StatusOK:
			return "", fmt.Errorf("Supabase answered %d when asked for a project's API keys", status)
		}
		break
	}
	return fmt.Sprintf("Supabase accepted the sign-in; projects it can see: %d", len(projects)), nil
}
