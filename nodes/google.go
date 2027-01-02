package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/toomany"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	googleDriveAPIBase = "https://www.googleapis.com/drive/v3"
	gmailAPIBase       = "https://gmail.googleapis.com/gmail/v1"
)

var (
	driveAPIRoot       = googleDriveAPIBase
	driveUploadAPIRoot = "https://www.googleapis.com/upload/drive/v3"
	gmailAPIRoot       = gmailAPIBase
	// googleServiceAccountTokenURL is empty in production, which is Google's
	// fixed token endpoint; it is a variable only so a test can aim the
	// service-account exchange at a stub.
	googleServiceAccountTokenURL = ""
)

// GoogleClient calls Google APIs through the instance egress policy and the
// node's credential: an OAuth credential's stored token, or a token minted
// from a service account's key.
type GoogleClient struct {
	policy safehttp.Policy
	client *http.Client
	// serviceAccounts mints and caches service-account tokens. It is shared
	// by every run of the node this client serves; see ServiceAccountTokens
	// for why a cached token cannot reach another tenant.
	serviceAccounts *credentials.ServiceAccountTokens
	// rateLimitWaits are the waits before a call refused with a 429 is sent
	// again; see googleRateLimitWaits.
	rateLimitWaits []time.Duration
	// exhausted holds until when each credential that was refused all through
	// those waits is not waited for again.
	exhausted sync.Map
}

// googleExhausted is how long a credential whose limit outlasted a round of
// waits gets no other. Its quota is not one of a minute, such as the mail an
// account may send in a day, and a step that goes on after an error would wait
// the whole round for every item.
const googleExhausted = 5 * time.Minute

// send does request, waiting out a limit unless that was in vain for the
// credential a moment ago.
func (google *GoogleClient) send(httpRequest *http.Request, credential string) (*http.Response, error) {
	waits := google.rateLimitWaits
	if until, found := google.exhausted.Load(credential); found {
		if time.Now().Before(until.(time.Time)) {
			waits = nil
		} else {
			google.exhausted.Delete(credential)
		}
	}
	var round time.Duration
	for _, wait := range waits {
		round += wait
	}
	started := time.Now()
	response, err := toomany.Do(google.client, httpRequest, waits)
	if err == nil && response.StatusCode == http.StatusTooManyRequests && round > 0 && time.Since(started) >= round {
		google.exhausted.Store(credential, time.Now().Add(googleExhausted))
	}
	return response, err
}

// googleRateLimitWaits come to a minute, because Google counts its quotas by
// the minute (Sheets takes sixty reads) and says nothing of when to ask again.
var googleRateLimitWaits = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second}

// newGooglePollClient is the client of a trigger's poll, which does not wait
// out a limit: the next poll asks again.
func newGooglePollClient(policy safehttp.Policy) *GoogleClient {
	client := NewGoogleClient(policy)
	client.rateLimitWaits = nil
	return client
}

// NewGoogleClient builds the shared Drive/Gmail HTTP client.
func NewGoogleClient(policy safehttp.Policy) *GoogleClient {
	client := safehttp.NewClient(policy)
	client.Transport = googleRateLimits{client.Transport}
	return &GoogleClient{
		policy: policy, client: client,
		serviceAccounts: credentials.NewServiceAccountTokens(client, googleServiceAccountTokenURL),
		rateLimitWaits:  googleRateLimitWaits,
	}
}

// googleRateLimits answers 429 where Google refused a call for its rate with a
// 403. Google's guides for Calendar, Drive and Gmail say that both mean the same
// and are to be met the same way, by waiting; every other 403 stays one.
type googleRateLimits struct{ next http.RoundTripper }

func (limits googleRateLimits) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := limits.next.RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusForbidden {
		return response, err
	}
	// Google's errors are short; what follows the first part is left unread.
	start, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		_ = response.Body.Close()
		return nil, err
	}
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(start), response.Body), response.Body}
	if googleRateLimited(start) {
		response.StatusCode, response.Status = http.StatusTooManyRequests, "429 "+http.StatusText(http.StatusTooManyRequests)
	}
	return response, nil
}

// googleRateLimited reads the reason of a refusal: rateLimitExceeded,
// userRateLimitExceeded, or RATE_LIMIT_EXCEEDED in Google's newer errors. Drive's
// sharingRateLimitExceeded is none of them: that one is about the mails that
// sharing sends, and a minute does not end it.
func googleRateLimited(contents []byte) bool {
	return bytes.Contains(contents, []byte(`"rateLimitExceeded"`)) || bytes.Contains(contents, []byte(`"userRateLimitExceeded"`)) ||
		bytes.Contains(contents, []byte("RATE_LIMIT_EXCEEDED"))
}

// googleAuth names how one Google call is signed: the credential type the
// node attached, and, for a service account, the scopes its token is minted
// for. An OAuth credential carries its scopes from Connect and ignores scope.
type googleAuth struct {
	credentialType string
	scope          string
}

// googleMedia is a request body of a file's bytes.
type googleMedia struct {
	mediaType string
	contents  []byte
}

func irFromNode(node workflow.Node) workflow.IRNode {
	return workflow.IRNode{
		ID: node.ID, Name: node.Name, Type: node.Type, TypeVersion: node.TypeVersion,
		Parameters: node.Parameters, Credentials: node.Credentials, Disabled: node.Disabled,
	}
}

func locatorValue(raw any) string {
	switch typed := raw.(type) {
	case string:
		return strings.TrimSpace(typed)
	case map[string]any:
		if value := strings.TrimSpace(textValue(typed["value"], "")); value != "" {
			return value
		}
		if value := strings.TrimSpace(textValue(typed["id"], "")); value != "" {
			return value
		}
	default:
		return strings.TrimSpace(textValue(raw, ""))
	}
	return ""
}

// resolveGoogleIR resolves a Google node's parameters for one item, exactly
// once.
//
// The importer converts n8n's `=` prefix only on a top-level parameter, so a
// nested one (Gmail's `filters.sender: "={{ $json.from }}"`) arrives as a plain
// string. Those are the workflow author's own templates, so they are turned
// into expression markers in the *unresolved* tree and resolved together with
// everything else. Nothing is evaluated after resolution: a value an
// expression produced is data, and evaluating it again would run text an
// outsider controls (a webhook body, an email, a model's tool argument) with
// `$env` in reach (BUG-prhxdy).
func resolveGoogleIR(ir workflow.IRNode, item workflow.Item, input workflow.NodeInput, request engine.Request, index int) (workflow.IRNode, error) {
	ctx := expressionContext(item, input, request, index)
	authored, _ := templateStringsAsExpressions(ir.Parameters).(map[string]any)
	resolved, err := expression.Resolve(authored, ctx)
	if err != nil {
		return ir, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	ir.Parameters = resolved
	return ir, nil
}

// templateStringsAsExpressions returns a copy of an unresolved parameter tree
// in which every plain string holding `{{` is an expression marker. Existing
// markers are left as they are: their text is already an expression.
func templateStringsAsExpressions(value any) any {
	if expression.IsExpression(value) {
		return value
	}
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if !strings.Contains(trimmed, "{{") {
			return typed
		}
		return map[string]any{"mode": "expression", "value": strings.TrimPrefix(trimmed, "=")}
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, nested := range typed {
			out[key] = templateStringsAsExpressions(nested)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, nested := range typed {
			out[index] = templateStringsAsExpressions(nested)
		}
		return out
	default:
		return value
	}
}

// escapeDriveQueryValue makes a value safe inside a single-quoted Drive
// query string: a backslash is escaped first, or a value ending in one would
// escape the closing quote and let the rest of the value write query terms.
func escapeDriveQueryValue(value string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value)
}

func (google *GoogleClient) do(ctx context.Context, request engine.Request, ir workflow.IRNode, credentialType, method, rawURL string, query url.Values, body any) ([]byte, *http.Response, error) {
	return google.doAs(ctx, request, ir, googleAuthFor(ir, credentialType, method, rawURL), method, rawURL, query, body)
}

// doAs sends one call signed as auth says.
func (google *GoogleClient) doAs(ctx context.Context, request engine.Request, ir workflow.IRNode, auth googleAuth, method, rawURL string, query url.Values, body any) ([]byte, *http.Response, error) {
	if google == nil || google.client == nil {
		return nil, nil, fmt.Errorf("node %q: google http client is not configured", ir.Name)
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// An ID is escaped into one path segment, but escaping leaves "." and
	// ".." as they are, and a server that resolves them would act on another
	// resource than the one named (DELETE …/labels/.. is not a label).
	for _, segment := range strings.Split(target.EscapedPath(), "/") {
		if segment == "." || segment == ".." {
			return nil, nil, fmt.Errorf("node %q: %q is not a valid ID", ir.Name, segment)
		}
	}
	if query != nil {
		existing := target.Query()
		for key, values := range query {
			for _, value := range values {
				existing.Add(key, value)
			}
		}
		target.RawQuery = existing.Encode()
	}
	if err := google.policy.CheckURL(target); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	var payload io.Reader
	var contentType string
	switch typed := body.(type) {
	case nil:
	case []byte:
		payload = bytes.NewReader(typed)
		contentType = "application/octet-stream"
	case googleJSON:
		payload = bytes.NewReader(typed)
		contentType = "application/json"
	case googleMedia:
		payload = bytes.NewReader(typed.contents)
		contentType = typed.mediaType
	default:
		encoded, marshalErr := json.Marshal(typed)
		if marshalErr != nil {
			return nil, nil, fmt.Errorf("node %q: %w", ir.Name, marshalErr)
		}
		payload = bytes.NewReader(encoded)
		contentType = "application/json"
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if contentType != "" {
		httpRequest.Header.Set("Content-Type", contentType)
	}
	api := googleAPIOf(rawURL)
	var account *googleerr.Account
	if auth.credentialType == credentials.GoogleServiceAccountType {
		if account, err = google.authenticateServiceAccount(ctx, request, ir, api, auth.scope, httpRequest); err != nil {
			return nil, nil, err
		}
	} else if err := request.AuthenticateAs(ctx, ir, auth.credentialType, httpRequest); err != nil {
		return nil, nil, err
	}
	response, err := google.send(httpRequest, request.Execution.TenantID+"/"+ir.Credentials[auth.credentialType])
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	contents, truncated, err := google.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: read google response: %w", ir.Name, err)
	}
	if truncated {
		return nil, response, triggerproblem.As(triggerproblem.TooLarge, fmt.Errorf("node %q: %w", ir.Name, google.policy.TooLarge("Google's answer")))
	}
	if response.StatusCode >= 400 {
		return contents, response, triggerproblem.As(googleProblem(response.StatusCode, contents),
			googleerr.Call{
				Node: ir.Name, Service: api.name, API: api.api, Action: googleStep(ir, method),
				Scope: api.scopeOf(auth.credentialType, method, rawURL), Account: account,
			}.Refused(response.StatusCode, contents))
	}
	return contents, response, nil
}

// googleProblem is what a trigger shows of a refusal. Google answers 403 both to
// an account that may not see something and to one that asked too often.
func googleProblem(status int, contents []byte) triggerproblem.Code {
	if status == http.StatusForbidden && (googleRateLimited(contents) || bytes.Contains(contents, []byte("uotaExceeded"))) {
		return triggerproblem.RateLimited
	}
	return triggerproblem.OfStatus(status)
}

// authenticateServiceAccount signs a request with a token minted from the
// node's googleApi credential for scope. The credential is resolved and its
// host scope checked exactly as AuthenticateAs does for any other type, before
// a token is minted or placed: a workflow cannot aim the token at a host the
// credential's allowed domains do not name. It answers who the call acts as.
func (google *GoogleClient) authenticateServiceAccount(ctx context.Context, request engine.Request, ir workflow.IRNode, api googleAPI, scope string, httpRequest *http.Request) (*googleerr.Account, error) {
	if google.serviceAccounts == nil {
		return nil, fmt.Errorf("node %q: the Google service-account client is not configured", ir.Name)
	}
	account, resolved, err := google.serviceAccountOf(ctx, request, ir)
	if err != nil {
		return nil, err
	}
	if api.asUser != "" && account.Subject == "" {
		return nil, triggerproblem.As(triggerproblem.CredentialUnusable, fmt.Errorf("node %q: %s, so it has to act as a Workspace user: "+
			"fill in Impersonate a user in the credential, or sign in with OAuth2", ir.Name, api.asUser))
	}
	if err := resolved.ScopeRequest(httpRequest); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	token, err := google.serviceAccounts.Token(ctx, resolved.Fields, scope)
	if err != nil {
		problem := triggerproblem.Of(err)
		if problem == triggerproblem.Other {
			problem = triggerproblem.CredentialUnusable
		}
		return nil, triggerproblem.As(problem, fmt.Errorf("node %q: %w", ir.Name, err))
	}
	httpRequest.Header.Set("Authorization", "Bearer "+token)
	return &account, nil
}

func (google *GoogleClient) json(ctx context.Context, request engine.Request, ir workflow.IRNode, credentialType, method, rawURL string, query url.Values, body any, dest any) error {
	return google.jsonAs(ctx, request, ir, googleAuthFor(ir, credentialType, method, rawURL), method, rawURL, query, body, dest)
}

func (google *GoogleClient) jsonAs(ctx context.Context, request engine.Request, ir workflow.IRNode, auth googleAuth, method, rawURL string, query url.Values, body any, dest any) error {
	contents, _, err := google.doAs(ctx, request, ir, auth, method, rawURL, query, body)
	if err != nil {
		return err
	}
	if dest == nil || len(bytes.TrimSpace(contents)) == 0 {
		return nil
	}
	if err := json.Unmarshal(contents, dest); err != nil {
		return fmt.Errorf("node %q: decode google json: %w", ir.Name, err)
	}
	return nil
}

func stringList(raw any) []string {
	switch typed := raw.(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if value := strings.TrimSpace(textValue(item, "")); value != "" {
				out = append(out, value)
			}
		}
		return out
	case string:
		if value := strings.TrimSpace(typed); value != "" {
			return []string{value}
		}
	}
	return nil
}
