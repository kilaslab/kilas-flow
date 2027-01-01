package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// CredentialTypeResource describes one credential type so the editor can
// render its form without a per-type implementation.
type CredentialTypeResource struct {
	ID          string              `json:"id"`
	DisplayName string              `json:"displayName"`
	Description string              `json:"description,omitempty"`
	Fields      []credentials.Field `json:"fields"`
	// DefaultDomains is the host scope an empty allowed-domains list means for
	// this type. Absent for a type with no fixed home.
	DefaultDomains []string `json:"defaultDomains,omitempty" doc:"Hosts a credential of this type is confined to when it is saved with no allowed domains"`
	// DefaultDomainsFrom names the field whose URL host is the default scope,
	// for a type whose address is part of the credential.
	DefaultDomainsFrom string `json:"defaultDomainsFrom,omitempty" doc:"Field whose URL host is the default scope when the credential is saved with no allowed domains"`
	// DefaultDomainPatterns spells the default scope of a type whose
	// DefaultDomainsFrom field is one label of its hosts rather than a URL.
	DefaultDomainPatterns []string `json:"defaultDomainPatterns,omitempty" doc:"Hosts of the default scope when the defaultDomainsFrom field holds one label of them rather than a URL, with {field} where its value goes, such as sts.{region}.amazonaws.com"`
	// Testable says whether the test endpoints can probe this type. A type
	// with no probe answers untestable rather than failed, and an editor that
	// knows in advance can leave the Test action off instead of offering one
	// that cannot pass.
	Testable bool `json:"testable" doc:"Whether this server can test a credential of this type; one that cannot is answered untestable"`
	// OAuthRedirectURL is the redirect URI an OAuth type's sign-in returns to,
	// the one its owner registers with the provider. It is the URL Connect
	// itself sends, so the two cannot disagree. Absent for a type that does
	// not sign in through OAuth.
	OAuthRedirectURL string `json:"oauthRedirectUrl,omitempty" doc:"Redirect URI to register with the OAuth provider for this type: server.public_url when set, otherwise the address this request arrived at. Present only for an OAuth type."`
}

// CredentialResource is one stored credential.
//
// Fields carries non-secret values as stored and a set/unset marker for secret
// ones. A secret is never returned after it is written, not even to the client
// that wrote it.
//
// AllowedDomains is the scope the server enforces, not only the list the author
// typed: a credential saved with none reads back with its type's default, so a
// row stored before that default existed does not claim "any host" while
// being held to one.
type CredentialResource struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Fields         map[string]string `json:"fields"`
	AllowedDomains []string          `json:"allowedDomains" doc:"Hosts this credential may be sent to, including its type's default when none were saved. Empty means any host."`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
	// Connected says whether an OAuth credential has an account signed in. It
	// is read from the store's record of which secrets are set, so answering
	// it decrypts nothing and returns no part of a token.
	Connected *bool `json:"connected,omitempty" doc:"For an OAuth credential, whether an account is connected: a refresh token is stored. Left out for a type that does not sign in through OAuth."`
	// ConnectedAs is the email address of the connected account, read from the
	// non-secret field Connect writes. It is never derived from a token here.
	ConnectedAs string `json:"connectedAs,omitempty" doc:"Email address of the connected account, recorded when Connect finished. Left out for a credential that is not connected, one connected before the address was recorded, and one whose provider did not name the account."`
	// UsedBy is filled only by a single read, and only for a caller that is
	// not confined to some workflows: a listing would scan every workflow
	// once per credential, and a scoped key must not learn the names of
	// workflows outside its grant through a credential they share.
	UsedBy []CredentialUsageResource `json:"usedBy,omitempty" doc:"Workflows whose draft or published version attaches this credential. Returned by a single read only, and left out when nothing uses it or the caller's API key is scoped."`
}

// CredentialUsageResource is one workflow that would break if the credential
// were deleted.
type CredentialUsageResource struct {
	WorkflowID string   `json:"workflowId"`
	Name       string   `json:"name"`
	Active     bool     `json:"active" doc:"Whether the workflow is active now"`
	Nodes      []string `json:"nodes" doc:"Names of the nodes that attach the credential, in the draft or the published version"`
}

// Credentials is the REST surface over encrypted credential storage.
type Credentials struct {
	store   repository.CredentialRepository
	tenants TenantResolver
	// repairs learns of a changed credential; nil tells nobody.
	repairs repository.CredentialRepairs
	// policy is the instance egress policy a credential test runs under. A
	// probe that bypassed it would be a credential-shaped hole into the
	// internal network.
	policy safehttp.Policy
	// guard is the same one the database executors receive, so a SQLite
	// credential naming KilasFlow's own database is refused here too. Testing
	// through a laxer guard than the one that will run the workflow would
	// report reachable for a path a node then refuses.
	guard sqlnode.Guard
	// timeout bounds one test end to end. A target that accepts a connection
	// and never answers otherwise holds the request for the server's window.
	timeout time.Duration
	// inFlight holds the tests currently running, keyed by tenant and subject,
	// and tenantTests counts them per tenant, so a client cannot fan a loop of
	// concurrent probes out of one instance. testMu guards both: the two have
	// to change together or the count drifts from the set. Each claim stores a
	// token of its own, so a late release can only ever remove its own claim.
	testMu      sync.Mutex
	inFlight    map[string]*byte
	tenantTests map[string]int
	// probeFunc replaces probe; nil runs probe. It exists so a test can stand
	// in for a probe that never returns.
	probeFunc func(ctx context.Context, tenant repository.TenantScope, record credentials.Record, fields map[string]string, fromStorage []string) *testCredentialOutput
	// oauthSigningKey HMAC-signs the Connect popup's state. Empty disables start.
	oauthSigningKey      []byte
	oauthPublicURL       string
	oauthHTTP            *http.Client
	oauthTokenURL        string
	oauthIdentityURL     string
	microsoftTokenURL    func(tenant string) string
	microsoftIdentityURL string
	redditTokenURL       string
	redditIdentityURL    string
	slackTokenURL        string
	slackIdentityURL     string
	supabaseTokenURL     string
	supabaseIdentityURL  string
	googleClientID       string
	googleClientSecret   string
	// oauthStates records used Connect states so each callback runs once. Set
	// through WithOAuthStateLedger, and defaulted lazily to an in-process one.
	oauthStates     OAuthStateLedger
	oauthStatesOnce sync.Once
}

// WithHTTPPolicy sets the egress policy credential tests run under.
func (handler *Credentials) WithHTTPPolicy(policy safehttp.Policy) *Credentials {
	handler.policy = policy
	return handler
}

// WithDatabaseGuard sets the guard a database credential test opens under.
func (handler *Credentials) WithDatabaseGuard(guard sqlnode.Guard) *Credentials {
	handler.guard = guard
	return handler
}

// WithTestTimeout bounds one credential test.
func (handler *Credentials) WithTestTimeout(timeout time.Duration) *Credentials {
	handler.timeout = timeout
	return handler
}

// NewCredentials constructs the credential handler.
func NewCredentials(store repository.CredentialRepository, tenants TenantResolver) *Credentials {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Credentials{store: store, tenants: tenants}
}

// WithRepairs gives the handler who to tell that a person changed a credential.
func (handler *Credentials) WithRepairs(repairs repository.CredentialRepairs) *Credentials {
	handler.repairs = repairs
	return handler
}

// repaired says a person changed a credential. The change is stored already, so a
// failure is logged: what it costs is a trigger that waits for its next try.
func (handler *Credentials) repaired(ctx context.Context, tenant repository.TenantScope) {
	if handler.repairs == nil {
		return
	}
	if err := handler.repairs.RetryRepaired(ctx, tenant); err != nil {
		slog.ErrorContext(ctx, "retrying the triggers of a changed credential failed", slog.String("error", err.Error()))
	}
}

type credentialBody struct {
	Name           string            `json:"name" minLength:"1" doc:"Display name, trimmed of surrounding whitespace and at most 120 characters. An update that sends back a credential's current name is accepted even if that name is longer, so credentials saved before the limit keep working."`
	Type           string            `json:"type,omitempty" doc:"Credential type ID; immutable after creation"`
	Fields         map[string]string `json:"fields" doc:"Field values for the credential type. On create, every value is stored as sent and the redaction placeholder is refused. On update, a field left out, or sent as the redaction placeholder, keeps its stored value; send an empty string to clear one."`
	AllowedDomains []string          `json:"allowedDomains,omitempty" doc:"Hosts this credential may be sent to. An empty list means the type's default scope, or any host for a type that has none. On update, leaving this out keeps the stored scope and an explicit empty list resets it to that default."`
}

type createCredentialInput struct {
	// SkillsUsed is what the caller reported using to make this write,
	// recorded on the row it appends to the credential's audit trail.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail"`
	Body       credentialBody
}

type credentialPathInput struct {
	ID string `path:"id" minLength:"1" doc:"Credential identifier"`
}

type updateCredentialInput struct {
	ID string `path:"id" minLength:"1" doc:"Credential identifier"`
	// SkillsUsed is what the caller reported using to make this write,
	// recorded on the row it appends to the credential's audit trail.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail"`
	Body       credentialBody
}

type credentialOutput struct {
	Body CredentialResource
}

type createdCredentialOutput struct {
	Status   int    `status:"201"`
	Location string `header:"Location"`
	Body     CredentialResource
}

type credentialListInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"500" doc:"Maximum credentials to return (default 100)"`
	Cursor string `query:"cursor" doc:"Opaque cursor from a previous listing's X-Next-Cursor header"`
}

type credentialListOutput struct {
	// NextCursor is a response header rather than a body field: the body is
	// still a bare JSON array, so the dashboard's existing client keeps
	// working while a caller that wants the next page reads this.
	NextCursor string               `header:"X-Next-Cursor"`
	Body       []CredentialResource `json:"body"`
}

// credentialTypeListInput carries where the request arrived, which is what an
// OAuth type's redirect URL is built from when no public URL is configured.
type credentialTypeListInput struct {
	requestAddress
}

type credentialTypeListOutput struct {
	Body []CredentialTypeResource
}

type deletedCredentialOutput struct {
	Status int `status:"204"`
}

type deleteCredentialInput struct {
	ID    string `path:"id" minLength:"1" doc:"Credential identifier"`
	Force bool   `query:"force" doc:"Delete the credential even though workflows attach it. Without it, deleting a credential in use is refused with 409 and the workflows named."`
	// SkillsUsed is what the caller reported using to make this write,
	// recorded on the row it appends to the credential's audit trail.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail"`
}

// Register wires credential types and CRUD.
func (handler *Credentials) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-credential-types", Method: http.MethodGet, Path: "/credential-types",
		Summary: "List credential types", Description: "Returns the server-defined credential types and their editor field metadata.", Tags: []string{"Credentials"},
	}, handler.ListTypes)
	huma.Register(api, huma.Operation{
		OperationID: "list-credentials", Method: http.MethodGet, Path: "/credentials",
		Summary: "List credentials", Description: "Returns stored credentials without any secret value.", Tags: []string{"Credentials"},
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "create-credential", Method: http.MethodPost, Path: "/credentials", DefaultStatus: http.StatusCreated,
		Summary: "Create a credential", Description: "Stores an encrypted credential payload.", Tags: []string{"Credentials"},
		Metadata: sensitiveBody(),
	}, handler.Create)
	huma.Register(api, huma.Operation{
		OperationID: "get-credential", Method: http.MethodGet, Path: "/credentials/{id}",
		Summary: "Get a credential", Description: "Returns one credential without any secret value.", Tags: []string{"Credentials"},
	}, handler.Get)
	huma.Register(api, huma.Operation{
		OperationID: "update-credential", Method: http.MethodPut, Path: "/credentials/{id}",
		Summary: "Update a credential", Description: "Replaces the name, and the scope and fields the request sends. A field or scope the request leaves out keeps its stored value. " +
			"An update that moves where the stored secrets are sent must send every stored secret again in the same request (typed again, or cleared with an empty string), " +
			"or it is refused with 422 and one error on each fields.<key> not sent: a stored secret is not sent where it was not saved for. " +
			"It moves them when a field the type declares as its address (its defaultDomainsFrom field, url, baseUrl, host, port, or a field its test URL builds the host from; " +
			"for oAuth2Api, accessTokenUrl and authUrl) points at another origin (scheme, host or port), or when allowedDomains admits a host the stored scope did not. " +
			"Such a move clears the tokens Connect stored for a Google or OAuth2 credential.", Tags: []string{"Credentials"},
		Metadata: sensitiveBody(),
	}, handler.Update)
	huma.Register(api, huma.Operation{
		OperationID: "test-credential", Method: http.MethodPost, Path: "/credentials/{id}/test",
		Summary:     "Test a credential",
		Description: "Runs the credential type's declared probe and reports pass or fail. No secret and no remote response body is returned.",
		Tags:        []string{"Credentials"},
	}, handler.Test)
	huma.Register(api, huma.Operation{
		OperationID: "test-credential-payload", Method: http.MethodPost, Path: "/credential-types/{type}/test",
		Summary: "Test an unsaved credential",
		Description: "Runs a credential type's probe against a payload that has not been saved. " +
			"Send credentialId alongside the redaction placeholder to test an edit against stored secrets. " +
			"A placeholder is filled only while host, port, baseUrl and url match the stored values, and a test " +
			"that uses a stored secret runs under the stored allowedDomains narrowed by the ones sent. " +
			"A tenant runs at most four tests at once; one more is answered 429.",
		Tags:     []string{"Credentials"},
		Metadata: sensitiveBody(),
	}, handler.TestPayload)
	huma.Register(api, huma.Operation{
		OperationID: "delete-credential", Method: http.MethodDelete, Path: "/credentials/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a credential",
		Description: "Permanently removes a stored credential. A credential that a workflow's draft or published version attaches is not deleted: " +
			"the request is refused with 409, one error per workflow, unless force=true is sent.",
		Tags: []string{"Credentials"},
	}, handler.Delete)
	handler.registerOAuth(api)
}

// WithOAuth configures the Google Connect popup. signingKey HMAC-protects
// state; publicURL is the exact registered redirect origin; tokenURL is empty
// in production (Google's token endpoint) and an httptest URL in tests.
func (handler *Credentials) WithOAuth(signingKey []byte, publicURL, clientID, clientSecret, tokenURL string, client *http.Client) *Credentials {
	handler.oauthSigningKey = signingKey
	handler.oauthPublicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	handler.googleClientID = clientID
	handler.googleClientSecret = clientSecret
	handler.oauthTokenURL = tokenURL
	handler.oauthHTTP = client
	return handler
}

// ListTypes returns the credential catalogue.
func (handler *Credentials) ListTypes(_ context.Context, input *credentialTypeListInput) (*credentialTypeListOutput, error) {
	definitions := credentials.List()
	resources := make([]CredentialTypeResource, 0, len(definitions))
	for _, definition := range definitions {
		resource := CredentialTypeResource{
			ID: definition.ID, DisplayName: definition.DisplayName,
			Description: definition.Description, Fields: definition.Fields,
			DefaultDomains: definition.DefaultDomains, DefaultDomainsFrom: definition.DefaultDomainsFrom,
			DefaultDomainPatterns: definition.DefaultDomainPatterns,
			Testable:              testable(definition.ID),
		}
		if credentials.IsOAuth(definition.ID) {
			// Built by the function StartOAuth sends to Google with, from the
			// same two headers, so what the form shows is what is sent.
			resource.OAuthRedirectURL = handler.oauthRedirectURL(input.Proto, input.Host, input.TLS)
		}
		resources = append(resources, resource)
	}
	return &credentialTypeListOutput{Body: resources}, nil
}

// testable mirrors probe's branches: a database type is tested by connecting,
// and any other type only by the HTTP probe it declares.
func testable(typeID string) bool {
	if _, isDatabase := sqlnode.DriverForCredential(typeID); isDatabase {
		return true
	}
	credentialType, known := credentials.Default().Get(typeID)
	return known && (credentialType.Test != nil || credentialType.Dial != nil)
}

// List returns every credential in the tenant.
//
// An embed session gets the subset its confinement names. The endpoint is
// reachable by an embedded editor on read scope because a credential picker
// needs names to render the current value — but "the names this workflow's own
// document may attach" and "every credential this tenant stores" are two very
// different disclosures, and a guest page has no business with the second.
func (handler *Credentials) List(ctx context.Context, input *credentialListInput) (*credentialListOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	filter := repository.CredentialFilter{Limit: input.Limit, Cursor: input.Cursor}
	// An embed session's subset is chosen in the query, not by filtering the
	// page afterwards: the page's cursor names its last row, and a page cut
	// from the whole tenant ends on a sibling the session may not see — its
	// name and id, base64'd into a header. Restricting first means every row
	// and every cursor come from the grant.
	//
	// A session its host minted with credentials "tenant" is granted the
	// whole tenant's list, so it is not restricted: the store lists inside
	// the session's tenant either way.
	if session, embedded := middleware.EmbedSessionFrom(ctx); embedded && !session.Confinement.TenantCredentials {
		filter.Restricted = true
		filter.IDs = session.Confinement.Credentials
	}
	page, err := handler.store.ListPage(ctx, handler.tenants.Resolve(ctx), filter)
	// A cursor the client did not receive from this API is a bad request, not
	// a server fault.
	if errors.Is(err, repository.ErrInvalidCursor) {
		return nil, huma.Error400BadRequest("credential cursor is invalid")
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resources := make([]CredentialResource, 0, len(page.Credentials))
	for _, record := range page.Credentials {
		// Kept behind the query's restriction as a second fence: a store that
		// ignored the filter would then return a short page, never a row.
		if !embedAllowsCredential(ctx, record.ID) {
			continue
		}
		resources = append(resources, credentialResource(record))
	}
	return &credentialListOutput{NextCursor: page.NextCursor, Body: resources}, nil
}

// rejectSQLiteScope refuses a host scope on a credential that names a file.
// A SQLite credential has no host for AllowedDomains to match, so a stored
// scope would be a promise nothing keeps: sqlnode refuses the connection at
// open, and saving it at all is the defect. Blank entries are ignored the
// way the store's own normalization ignores them.
func rejectSQLiteScope(credentialType string, domains []string) error {
	driver, isDatabase := sqlnode.DriverForCredential(credentialType)
	if !isDatabase || driver != sqlnode.DriverSQLite {
		return nil
	}
	for _, domain := range domains {
		if strings.TrimSpace(domain) != "" {
			return fieldProblem(http.StatusUnprocessableEntity, "allowedDomains",
				"Allowed hosts must be empty for a SQLite credential: it names a file, not a host.")
		}
	}
	return nil
}

// dropConnectedAccount removes the connected account from a Google credential
// a client sends. Connect is the only writer of that field: a form sends back
// the value it was shown, which then keeps what is stored, and a typed one
// would let anyone label a credential with an account it is not signed in as.
func dropConnectedAccount(credentialType string, fields map[string]string) {
	if credentials.IsConnectOAuth(credentialType) {
		delete(fields, credentials.GoogleAccountField)
	}
}

// Create stores a new encrypted credential.
func (handler *Credentials) Create(ctx context.Context, input *createCredentialInput) (*createdCredentialOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	if err := rejectSQLiteScope(input.Body.Type, input.Body.AllowedDomains); err != nil {
		return nil, err
	}
	dropConnectedAccount(input.Body.Type, input.Body.Fields)
	fields, err := credentials.NewHMACFields(input.Body.Type, input.Body.Fields)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	record := credentials.Record{
		Name: input.Body.Name, Type: input.Body.Type,
		Fields: fields, AllowedDomains: input.Body.AllowedDomains,
	}
	// A fixed-host type saved with no scope stores its default, the way the
	// Google types always have, so the row says what bounds it.
	credentials.ApplyDefaultDomains(&record)
	tenant := handler.tenants.Resolve(ctx)
	created, err := handler.store.Create(ctx, tenant, record)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	handler.audit(ctx, tenant, created, repository.CredentialEventCreated, "", reportedActor(ctx, input.SkillsUsed))
	return &createdCredentialOutput{
		Status: http.StatusCreated, Location: "/api/v1/credentials/" + created.ID,
		Body: credentialResource(created),
	}, nil
}

// Get returns one credential's metadata.
func (handler *Credentials) Get(ctx context.Context, input *credentialPathInput) (*credentialOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	record, err := handler.store.Get(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resource := credentialResource(record)
	if principal, _ := auth.PrincipalFrom(ctx); !principal.Scoped() {
		users, err := handler.store.CredentialUsers(ctx, tenant, record.ID)
		if err != nil {
			return nil, handler.problem(ctx, err)
		}
		resource.UsedBy = credentialUsageResources(users)
	}
	return &credentialOutput{Body: resource}, nil
}

func credentialUsageResources(users []repository.CredentialUser) []CredentialUsageResource {
	if len(users) == 0 {
		return nil
	}
	resources := make([]CredentialUsageResource, 0, len(users))
	for _, user := range users {
		resources = append(resources, CredentialUsageResource{
			WorkflowID: user.WorkflowID, Name: user.Name, Active: user.Active, Nodes: user.Nodes,
		})
	}
	return resources
}

// inUseProblem refuses the deletion of a credential workflows still attach,
// naming each one: a delete that only said "in use" would send the caller
// looking for what to fix.
func inUseProblem(users []repository.CredentialUser) error {
	noun := "workflows"
	if len(users) == 1 {
		noun = "workflow"
	}
	problem := &huma.ErrorModel{
		Status: http.StatusConflict,
		Title:  "Conflict",
		Detail: fmt.Sprintf("this credential is attached by %d %s, which would fail without it: "+
			"attach another credential to them first, or delete with force=true", len(users), noun),
	}
	for _, user := range users {
		state := "inactive"
		if user.Active {
			state = "active"
		}
		problem.Errors = append(problem.Errors, &huma.ErrorDetail{
			Message:  fmt.Sprintf("%s workflow %q uses it in %s", state, user.Name, strings.Join(quoted(user.Nodes), ", ")),
			Location: "workflows/" + user.WorkflowID,
		})
	}
	return problem
}

func quoted(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, fmt.Sprintf("%q", value))
	}
	return out
}

// Update replaces a credential's name, scope, and supplied field values.
func (handler *Credentials) Update(ctx context.Context, input *updateCredentialInput) (*credentialOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	credentialType := input.Body.Type
	domains := input.Body.AllowedDomains
	_, sendsAccount := input.Body.Fields[credentials.GoogleAccountField]
	// The stored row is read when the type must come from it, or when a sent
	// scope has to be compared with the row's default below.
	if (credentialType == "" && (domains != nil || sendsAccount)) || len(domains) > 0 {
		stored, err := handler.store.Get(ctx, handler.tenants.Resolve(ctx), input.ID)
		if err != nil {
			return nil, handler.problem(ctx, err)
		}
		// The type is immutable after creation, so an update may omit it.
		// The stored type decides: a scope added to a SQLite credential
		// through a typeless update is the same defect as one set at create.
		if credentialType == "" {
			credentialType = stored.Type
		}
		// The form sends back the scope it was shown, and what it was shown
		// includes a default the author never typed. Storing that copy would
		// pin a scope derived from the base URL to the old host, so the
		// credential would be refused the very server its owner just pointed
		// it at. A list equal to the stored row's default is the default.
		// It is stored as an explicit empty list: nil would mean "keep the
		// stored scope" to the store.
		if sameDomains(domains, credentials.DefaultDomains(stored)) {
			domains = []string{}
		}
	}
	if err := rejectSQLiteScope(credentialType, domains); err != nil {
		return nil, err
	}
	dropConnectedAccount(credentialType, input.Body.Fields)
	update := credentials.Record{
		Name: input.Body.Name, Type: input.Body.Type,
		Fields: input.Body.Fields, AllowedDomains: domains,
	}
	if update.Type == "" {
		update.Type = credentialType
	}
	// Only a scope the caller sent is defaulted. A nil one means "keep what is
	// stored", and filling it with a type's default here would replace a
	// narrower stored scope with the wider default on every rename.
	if update.AllowedDomains != nil {
		credentials.ApplyDefaultDomains(&update)
	}
	tenant := handler.tenants.Resolve(ctx)
	record, err := handler.store.Update(ctx, tenant, input.ID, update)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	handler.audit(ctx, tenant, record, repository.CredentialEventUpdated, "", reportedActor(ctx, input.SkillsUsed))
	handler.repaired(ctx, tenant)
	return &credentialOutput{Body: credentialResource(record)}, nil
}

// Delete removes a credential, unless a workflow attaches it and the caller
// did not ask to force it.
//
// The check and the delete are two statements, not one transaction: a
// workflow saved between them can still end up attaching a deleted
// credential. Activation refuses such a workflow, and a run names the
// missing credential, so the window costs a clear error rather than a silent
// one.
func (handler *Credentials) Delete(ctx context.Context, input *deleteCredentialInput) (*deletedCredentialOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	// Read first so the trail can name what was deleted: after the delete
	// there is no row left to name it from.
	record, err := handler.store.Get(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	users, err := handler.store.CredentialUsers(ctx, tenant, record.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	if len(users) > 0 && !input.Force {
		return nil, inUseProblem(users)
	}
	if err := handler.store.Delete(ctx, tenant, input.ID); err != nil {
		return nil, handler.problem(ctx, err)
	}
	detail := ""
	if len(users) > 0 {
		noun := "workflows"
		if len(users) == 1 {
			noun = "workflow"
		}
		detail = fmt.Sprintf("forced; used by %d %s", len(users), noun)
	}
	handler.audit(ctx, tenant, record, repository.CredentialEventDeleted, detail, reportedActor(ctx, input.SkillsUsed))
	return &deletedCredentialOutput{Status: http.StatusNoContent}, nil
}

// audit appends one event to a credential's trail.
//
// A failure is logged and swallowed. The operation it describes has already
// happened, and answering it as failed now would tell the caller a write did
// not happen when it did. The write and its audit row are therefore not
// atomic, and this is the direction that trade goes.
func (handler *Credentials) audit(ctx context.Context, tenant repository.TenantScope, record credentials.Record, action, detail string, actor repository.Actor) {
	err := handler.store.RecordCredentialEvent(ctx, tenant, repository.CredentialEvent{
		CredentialID: record.ID, CredentialName: record.Name, CredentialType: record.Type,
		Action: action, Actor: actor, Detail: detail,
	})
	if err != nil {
		slog.ErrorContext(ctx, "recording a credential event failed",
			slog.String("action", action),
			slog.String("credential", record.ID),
			slog.String("request_id", middleware.RequestIDFrom(ctx)),
			slog.String("error", err.Error()),
		)
	}
}

// testVerdict is the detail a tested event records.
func testVerdict(output *testCredentialOutput) string {
	switch {
	case output == nil:
		return "failed"
	case output.Body.Untestable:
		return "untestable"
	case output.Body.OK:
		return "ok"
	}
	return "failed"
}

func (handler *Credentials) problem(ctx context.Context, err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("credential not found")
	}
	if errors.Is(err, repository.ErrCredentialContention) {
		return huma.Error409Conflict(repository.ErrCredentialContention.Error())
	}
	// A failure underneath the store — the database, the cipher, a secret
	// manager — is a server fault. It is logged with its cause and answered
	// generically, because its message can name a table, a host, or the tenant.
	if internalFailure(err) || connectionLost(err) {
		return serverProblem(ctx, "credential operation failed", err)
	}
	// What is left is about the submitted payload — an unknown type, a missing
	// required field — so it belongs to the client, located on the field it
	// names when the validation said which.
	return invalidProblem(err, err.Error())
}

// sameDomains reports whether two host lists name the same hosts, compared the
// way the store normalises them: case, surrounding space and blank entries do
// not count, and neither does order.
func sameDomains(left, right []string) bool {
	normalise := func(domains []string) []string {
		out := make([]string, 0, len(domains))
		for _, domain := range domains {
			if domain = strings.ToLower(strings.TrimSpace(domain)); domain != "" {
				out = append(out, domain)
			}
		}
		sort.Strings(out)
		return out
	}
	a, b := normalise(left), normalise(right)
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

func credentialResource(record credentials.Record) CredentialResource {
	// The enforced scope, default included: an empty list on a type with a
	// default would otherwise read as "any host" while being held to one.
	domains := record.EffectiveDomains()
	if domains == nil {
		domains = []string{}
	}
	resource := CredentialResource{
		ID: record.ID, Name: record.Name, Type: record.Type,
		Fields:         credentials.RedactedRecord(record),
		AllowedDomains: domains,
		CreatedAt:      record.CreatedAt, UpdatedAt: record.UpdatedAt,
	}
	if connected, isOAuth := credentials.OAuthConnected(record); isOAuth {
		resource.Connected = &connected
		resource.ConnectedAs = credentials.OAuthAccount(record)
	}
	return resource
}

// testCredentialInput identifies the credential to probe.
type testCredentialInput struct {
	ID string `path:"id"`
	// SkillsUsed is what the caller reported using to make this write,
	// recorded on the row it appends to the credential's audit trail.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail"`
}

// testPayloadInput carries an unsaved credential to probe.
type testPayloadInput struct {
	Type string `path:"type" minLength:"1" doc:"Credential type ID"`
	Body testPayloadBody
}

type testPayloadBody struct {
	Fields map[string]string `json:"fields" doc:"Field values to test. Send the redaction placeholder to use a stored secret."`
	// CredentialID names the stored credential a redacted field is taken from.
	// Without it a placeholder has nothing to resolve against, and the test
	// would authenticate with eight bullet characters.
	CredentialID   string   `json:"credentialId,omitempty" doc:"Stored credential the redaction placeholder resolves against. It must name a credential of this type in the caller's tenant."`
	AllowedDomains []string `json:"allowedDomains,omitempty" doc:"Hosts the probe may reach. Empty means the type's default scope, or any host for a type that has none, unless a stored secret was used: the stored credential's effective scope then applies, narrowed by these."`
}

// TestCredentialResource reports whether a credential actually works.
//
// It carries no secret and no remote body: a probe that echoed the response
// would be a way to read whatever the credential can reach.
type TestCredentialResource struct {
	OK bool `json:"ok"`
	// Detail explains a failure in terms the user can act on.
	Detail string `json:"detail,omitempty"`
	// ResolvedFromStorage names the fields whose value came from the stored
	// credential rather than the submitted payload.
	//
	// Without it, "it works" is ambiguous in the one case that matters: an edit
	// that changed the host and left the password as the placeholder was tested
	// against a password the user cannot see and did not send.
	ResolvedFromStorage []string `json:"resolvedFromStorage,omitempty"`
	// Untestable marks a type this server has no probe for, as against a probe
	// that ran and failed. The two are different answers and a client showing
	// a red cross for both would be lying about one of them.
	Untestable bool `json:"untestable,omitempty"`
}

type testCredentialOutput struct {
	Body TestCredentialResource
}

// Test runs the credential type's declared probe.
//
// It goes through internal/safehttp under the credential's own AllowedDomains,
// exactly as an HTTP node would. A probe that bypassed the egress policy would
// be a credential-shaped hole straight into the internal network: anyone able
// to store a credential could point its probe at a metadata endpoint and read
// the result through the pass/fail signal.
func (handler *Credentials) Test(ctx context.Context, input *testCredentialInput) (*testCredentialOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	record, fields, err := handler.store.Resolve(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}

	release, err := handler.claim(tenant, input.ID)
	if err != nil {
		return nil, err
	}
	defer release()

	probeCtx, cancel := handler.bounded(ctx)
	defer cancel()
	output := handler.runProbe(probeCtx, tenant, record, fields, nil)
	handler.audit(ctx, tenant, record, repository.CredentialEventTested, testVerdict(output), reportedActor(ctx, input.SkillsUsed))
	return output, nil
}

// TestPayload probes a credential that has not been saved.
//
// Split from Test because it takes a different input and a different authority:
// one names something already stored, the other carries a body whose secrets
// may not exist yet. A single endpoint doing both would have to guess which it
// was given.
func (handler *Credentials) TestPayload(ctx context.Context, input *testPayloadInput) (*testCredentialOutput, error) {
	if _, known := credentials.Default().Get(input.Type); !known {
		// 422 rather than the untestable verdict Test returns for the same
		// thing: there, the type came from a stored record and the client is
		// being told about its data; here it came from the URL, and an unknown
		// type in the request is the request being wrong.
		return nil, huma.Error422UnprocessableEntity("credential type " + input.Type + " is not registered on this server")
	}

	tenant := handler.tenants.Resolve(ctx)
	// A named credential is checked before anything else uses the name: it is
	// the claim key below, and an unchecked one let a random id per request
	// buy a fresh slot per request.
	stored, err := handler.storedForTest(ctx, tenant, input)
	if err != nil {
		return nil, err
	}
	fields, fromStorage, err := handler.mergeStoredSecrets(ctx, tenant, input, stored)
	if err != nil {
		return nil, err
	}
	credentials.Complete(input.Type, fields)
	if err := credentials.Validate(input.Type, fields); err != nil {
		return nil, invalidProblem(err, err.Error())
	}
	scope, err := payloadTestScope(stored, fromStorage, input.Body.AllowedDomains)
	if err != nil {
		return nil, err
	}

	subject := input.CredentialIDOrType()
	release, err := handler.claim(tenant, subject)
	if err != nil {
		return nil, err
	}
	defer release()

	probeCtx, cancel := handler.bounded(ctx)
	defer cancel()
	record := credentials.Record{
		ID: input.Body.CredentialID, Type: input.Type,
		Fields: fields, AllowedDomains: scope,
	}
	output := handler.runProbe(probeCtx, tenant, record, fields, fromStorage)
	// A test that names a stored credential is a use of that credential,
	// whether or not a placeholder pulled its secret in; an unsaved one is
	// nobody's.
	if stored != nil {
		handler.audit(ctx, tenant, *stored, repository.CredentialEventTested, testVerdict(output), requestActor(ctx))
	}
	return output, nil
}

// CredentialIDOrType names what a payload test is a test of, for the in-flight
// claim.
//
// An edit of a stored credential is that credential; a brand new one has no
// identity yet and is only ever its type, so two people in one tenant creating
// two different PostgreSQL credentials at the same moment will make each other
// wait. That is the deliberate trade: the unsaved route is the one where the
// caller supplies the host, which makes it the more useful of the two to fan
// out, and a spurious wait is a smaller cost than an unbounded probe.
func (input *testPayloadInput) CredentialIDOrType() string {
	if input.Body.CredentialID != "" {
		return input.Body.CredentialID
	}
	return "type:" + input.Type
}

// storedForTest reads the credential a payload test names, in the caller's
// tenant, and refuses one of another type. It returns nil when none is named.
func (handler *Credentials) storedForTest(ctx context.Context, tenant repository.TenantScope, input *testPayloadInput) (*credentials.Record, error) {
	if input.Body.CredentialID == "" {
		return nil, nil
	}
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	stored, err := handler.store.Get(ctx, tenant, input.Body.CredentialID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	if stored.Type != input.Type {
		return nil, huma.Error422UnprocessableEntity(
			"credential " + input.Body.CredentialID + " is a " + stored.Type + " credential, not " + input.Type)
	}
	return &stored, nil
}

// mergeStoredSecrets replaces every redaction placeholder with its stored value.
//
// Field by field, the way Update already merges them. Passing the submitted
// body straight through would authenticate with eight bullet characters and
// report a password failure for a credential that is perfectly good; falling
// back to the whole stored record whenever anything is redacted is worse, and
// reports success for an edit that was never tested.
//
// A placeholder is refused when the edit moves the target. Merging it there
// would send the stored password to a host the caller just typed, which is a
// way to read any stored secret without ever being shown it.
func (handler *Credentials) mergeStoredSecrets(ctx context.Context, tenant repository.TenantScope, input *testPayloadInput, stored *credentials.Record) (map[string]string, []string, error) {
	fields := make(map[string]string, len(input.Body.Fields))
	redacted := make([]string, 0, len(input.Body.Fields))
	for key, value := range input.Body.Fields {
		if value == credentials.RedactedValue {
			redacted = append(redacted, key)
			continue
		}
		fields[key] = value
	}
	if len(redacted) == 0 {
		return fields, nil, nil
	}
	if stored == nil {
		return nil, nil, huma.Error422UnprocessableEntity(
			"a redacted field needs credentialId, naming the stored credential its value comes from")
	}
	_, storedFields, err := handler.store.Resolve(ctx, tenant, stored.ID)
	if err != nil {
		return nil, nil, handler.problem(ctx, err)
	}
	credentialType, _ := credentials.Default().Get(stored.Type)
	// The fields that say where a secret goes (credentials.TargetFields) are
	// compared exactly here: a stored secret was entrusted to the stored
	// target, so a placeholder is only resolved while every one of them still
	// matches what is stored. The port is among them: a different port on the
	// same host can be a different service.
	for _, key := range credentials.TargetFields(credentialType) {
		if strings.TrimSpace(fields[key]) != strings.TrimSpace(storedFields[key]) {
			return nil, nil, huma.Error422UnprocessableEntity(
				"this edit changes " + key + ", so a stored secret cannot be used to test it: " +
					"type the secret again, or save the credential and test it")
		}
	}
	sort.Strings(redacted)
	resolved := make([]string, 0, len(redacted))
	for _, key := range redacted {
		value, found := storedFields[key]
		if !found {
			// Nothing stored under that name: leaving it absent lets Validate
			// report a missing required field, which is the true diagnosis.
			continue
		}
		fields[key] = value
		resolved = append(resolved, key)
	}
	return fields, resolved, nil
}

// payloadTestScope is the scope a payload test runs under.
//
// Once a stored secret is in the payload, the stored scope — its type's default
// when none was saved — is where it may go,
// and the body's scope can narrow it but never widen it — so the test runs
// under their intersection. With nothing taken from storage, the payload is
// the caller's own and its scope is the body's, exactly as for a credential
// that was never saved.
func payloadTestScope(stored *credentials.Record, fromStorage []string, requested []string) ([]string, error) {
	if stored == nil || len(fromStorage) == 0 {
		return requested, nil
	}
	// The stored side is its effective scope: a stored OpenAI key with no list
	// is still held to api.openai.com, and a probe must not treat it as
	// unrestricted where every run would not.
	scope, ok := credentials.IntersectDomains(stored.EffectiveDomains(), requested)
	if !ok {
		return nil, huma.Error422UnprocessableEntity(
			"the allowed domains sent share no host with the stored credential's, " +
				"so its stored secret cannot be tested under them")
	}
	return scope, nil
}

// probe runs whichever kind of test the credential type declares.
func (handler *Credentials) probe(ctx context.Context, tenant repository.TenantScope, record credentials.Record, fields map[string]string, fromStorage []string) *testCredentialOutput {
	answer := func(resource TestCredentialResource) *testCredentialOutput {
		resource.ResolvedFromStorage = fromStorage
		return &testCredentialOutput{Body: resource}
	}

	credentialType, known := credentials.Default().Get(record.Type)
	if !known {
		return answer(TestCredentialResource{
			Untestable: true,
			Detail:     "this credential's type is not registered on this server",
		})
	}

	// A database credential is tested by connecting, not by an HTTP request:
	// there is no URL to fetch, and the driver's own handshake is what a node
	// would do. sqlnode owns the mapping so this package never assembles a DSN.
	if driver, isDatabase := sqlnode.DriverForCredential(record.Type); isDatabase {
		// The same guard the executors receive, narrowed to this tenant (whose
		// directory a SQLite path is read under) and to this credential's own
		// scope: a probe held to a laxer guard would report reachable for a
		// target a node then refuses.
		guard := handler.guard.ForTenant(tenant.ID)
		guard.AllowedDomains = record.AllowedDomains
		if err := sqlnode.Test(ctx, driver, fields, guard); err != nil {
			return answer(TestCredentialResource{Detail: err.Error()})
		}
		return answer(TestCredentialResource{OK: true, Detail: "the database accepted the connection"})
	}

	if credentialType.Dial != nil {
		// A dial credential (SMTP, IMAP, Redis) is tested by the same handshake its
		// node's send performs: the type declares the protocol and the host
		// fields, and RunDialTest speaks it. The credential's own scope
		// applies, exactly as it does for the send.
		detail, err := credentials.RunDialTest(ctx, credentialType, record, fields, handler.policy)
		if err != nil {
			// The message is the probe's own diagnosis, never the remote body.
			return answer(TestCredentialResource{Detail: err.Error()})
		}
		return answer(TestCredentialResource{OK: true, Detail: detail})
	}

	if credentialType.Test == nil {
		return answer(TestCredentialResource{
			Untestable: true,
			Detail:     "this credential type has no test defined",
		})
	}
	detail, err := credentials.RunTest(ctx, credentialType, record, fields, handler.policy)
	if err != nil {
		// The message is the probe's own diagnosis, never the remote body.
		return answer(TestCredentialResource{Detail: err.Error()})
	}
	return answer(TestCredentialResource{OK: true, Detail: detail})
}

// runProbe runs the probe and answers by the test's deadline whether or not
// the probe has returned.
//
// The probe's own drivers are meant to honour the deadline, and the database
// ones now do. This is the backstop for one that does not: live, a SQLite
// driver blocked in its open and the probe never returned, so the claim below
// was never released and every later test of that credential answered 409 for
// the life of the process. Whatever the probe does, the handler returns, and
// its deferred release runs.
func (handler *Credentials) runProbe(ctx context.Context, tenant repository.TenantScope, record credentials.Record, fields map[string]string, fromStorage []string) *testCredentialOutput {
	probe := handler.probeFunc
	if probe == nil {
		probe = handler.probe
	}
	answer := make(chan *testCredentialOutput, 1)
	go func() {
		// A panic in this goroutine is out of reach of the server's recovery
		// middleware and would take the whole process down with it.
		defer func() {
			if recovered := recover(); recovered != nil {
				answer <- &testCredentialOutput{Body: TestCredentialResource{
					Detail: "the test failed unexpectedly", ResolvedFromStorage: fromStorage,
				}}
			}
		}()
		answer <- probe(ctx, tenant, record, fields, fromStorage)
	}()
	select {
	case output := <-answer:
		return output
	case <-ctx.Done():
		select {
		case output := <-answer:
			// It finished as the deadline fired; its answer is the true one.
			return output
		default:
		}
		return &testCredentialOutput{Body: TestCredentialResource{
			Detail: "the test did not finish before its deadline", ResolvedFromStorage: fromStorage,
		}}
	}
}

// bounded gives one test its own deadline.
//
// The server's window is far longer, and a target that accepts a connection and
// then says nothing would hold the request — and the worker behind it — for all
// of it. A person is waiting on this answer.
func (handler *Credentials) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := handler.timeout
	if timeout <= 0 {
		timeout = defaultCredentialTestTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

// claim admits one test at a time per credential, and a few at a time per
// tenant.
//
// Not a rate limit: sequential tests are the normal way to fix a credential.
// What this stops is fan-out — without it, anyone who can reach the API can aim
// a few hundred concurrent probes at a network and read the results off the
// timing. The per-credential slot alone does not bound that, because a caller
// can name as many subjects as it has credentials and types; the tenant cap
// does, whatever the subjects are called.
//
// The release is safe to call more than once and only ever removes its own
// claim: each claim stores a token of its own, so a late or repeated release
// can never delete a newer test's claim and let a second one run beside it.
func (handler *Credentials) claim(tenant repository.TenantScope, subject string) (func(), error) {
	handler.testMu.Lock()
	defer handler.testMu.Unlock()
	if handler.inFlight == nil {
		handler.inFlight = map[string]*byte{}
		handler.tenantTests = map[string]int{}
	}
	key := tenant.ID + "\x00" + subject
	if _, running := handler.inFlight[key]; running {
		return nil, huma.Error409Conflict("a test of this credential is already running")
	}
	if handler.tenantTests[tenant.ID] >= maxConcurrentTestsPerTenant {
		return nil, huma.NewError(http.StatusTooManyRequests, fmt.Sprintf(
			"%d credential tests are already running for this tenant: wait for one to finish", maxConcurrentTestsPerTenant))
	}
	token := new(byte)
	handler.inFlight[key] = token
	handler.tenantTests[tenant.ID]++
	var once sync.Once
	return func() {
		once.Do(func() {
			handler.testMu.Lock()
			defer handler.testMu.Unlock()
			if handler.inFlight[key] == token {
				delete(handler.inFlight, key)
			}
			if handler.tenantTests[tenant.ID]--; handler.tenantTests[tenant.ID] <= 0 {
				delete(handler.tenantTests, tenant.ID)
			}
		})
	}, nil
}

// maxConcurrentTestsPerTenant bounds how many credential tests one tenant can
// have running at once, across every credential and type. Enough for a person
// fixing a few credentials side by side; far too few to scan a network with.
const maxConcurrentTestsPerTenant = 4

// defaultCredentialTestTimeout bounds a test when nothing is configured.
const defaultCredentialTestTimeout = 10 * time.Second
