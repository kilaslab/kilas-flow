package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/mcpoauth"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// ConnectedApps serves the web app's half of an app signing in to /mcp: the
// page where a person answers the app, and the list of the apps they let in.
// The app's own half is internal/mcpoauth.
type ConnectedApps struct {
	apps      *mcpoauth.Server
	grants    *repository.GORMOAuthStore
	store     repository.AuthRepository
	tenants   TenantResolver
	publicURL string
}

// NewConnectedApps builds the handler. Without apps, which is mcp.oauth off,
// nobody can let one in. Those of before are still listed from grants, and can
// be disconnected: they would be back when it is turned on again.
func NewConnectedApps(apps *mcpoauth.Server, grants *repository.GORMOAuthStore, store repository.AuthRepository, tenants TenantResolver, publicURL string) *ConnectedApps {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &ConnectedApps{apps: apps, grants: grants, store: store, tenants: tenants, publicURL: publicURL}
}

// AppRequestResource is an app waiting for the signed-in person's answer.
type AppRequestResource struct {
	Name           string    `json:"name" doc:"What the app calls itself. Nobody has checked it"`
	Host           string    `json:"host" doc:"Where the answer goes. This is what tells one app from another that uses its name"`
	OnThisComputer bool      `json:"onThisComputer" doc:"Whether that is a program on the computer the browser runs on"`
	Scopes         []string  `json:"scopes" doc:"What the app asked for"`
	Email          string    `json:"email" doc:"The account that would let it in"`
	Workspace      string    `json:"workspace" doc:"The workspace it would get into"`
	Viewer         string    `json:"viewer" doc:"Stands for the account and the workspace shown here. Send it back with the answer"`
	ExpiresAt      time.Time `json:"expiresAt" doc:"When the request runs out"`
}

// AppAnswerResource is where the browser goes with the answer.
type AppAnswerResource struct {
	RedirectTo string `json:"redirectTo" doc:"The app's own address, with the answer in it. Good for one minute and one use"`
}

// ConnectedAppResource is an app that can use /mcp in this workspace.
type ConnectedAppResource struct {
	ID         string     `json:"id" doc:"Also the actorKeyId of what the app does"`
	Name       string     `json:"name" doc:"What the app calls itself"`
	Host       string     `json:"host" doc:"Where the app was answered when it was let in"`
	Scopes     []string   `json:"scopes" doc:"What it may do"`
	Email      string     `json:"email" doc:"The account that let it in"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty" doc:"Accurate to about a minute"`
}

type getAppRequestInput struct {
	Request string `query:"request" required:"true" minLength:"1" maxLength:"128" doc:"The request, from the address of the page"`
}

type getAppRequestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         AppRequestResource
}

type answerAppRequestInput struct {
	Body struct {
		Request string   `json:"request" minLength:"1" maxLength:"128" doc:"The request, from the address of the page"`
		Viewer  string   `json:"viewer" minLength:"1" maxLength:"64" doc:"The viewer of the request that was shown"`
		Allow   bool     `json:"allow" doc:"Whether to let the app in"`
		Scopes  []string `json:"scopes,omitempty" maxItems:"4" enum:"workflow:read,workflow:write,workflow:run,workflow:activate" doc:"What the app may do. Reading is always part of it"`
	}
}

type answerAppRequestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         AppAnswerResource
}

type listConnectedAppsOutput struct {
	Body struct {
		Items []ConnectedAppResource `json:"items"`
	}
}

type disconnectAppInput struct {
	ID string `path:"id" maxLength:"64"`
}

// Register wires the operations.
func (handler *ConnectedApps) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-app-request", Method: http.MethodGet, Path: "/oauth/request",
		Summary: "Describe an app that asks to sign in",
		Description: "What the page shows that asks a person whether an app may use `/mcp` in their workspace. " +
			"Only a browser signed in to the dashboard gets it.",
		Tags:        []string{"Auth"},
		Middlewares: withRequest,
		Security:    sessionOnly(),
	}, handler.Request)

	huma.Register(api, huma.Operation{
		OperationID: "answer-app-request", Method: http.MethodPost, Path: "/oauth/request",
		Summary: "Answer an app that asks to sign in",
		Description: "Lets the app in or turns it away, once. It takes the browser of a signed-in person, on a page " +
			"of this server: a key can't, nor another site. It answers 409 when another account " +
			"is signed in by now than the one that was shown the request.",
		Tags:        []string{"Auth"},
		Middlewares: withRequest,
		Metadata:    sensitiveBody(),
		Security:    sessionOnly(),
	}, handler.Answer)

	huma.Register(api, huma.Operation{
		OperationID: "list-connected-apps", Method: http.MethodGet, Path: "/oauth/grants",
		Summary: "List connected apps",
		Description: "Lists the apps that were let in to `/mcp` and whose access has not ended, newest first. " +
			"While `mcp.oauth` is off they can't use it, and are listed so that they can be disconnected.",
		Tags: []string{"Auth"},
	}, handler.List)

	huma.Register(api, huma.Operation{
		OperationID: "disconnect-app", Method: http.MethodDelete, Path: "/oauth/grants/{id}",
		DefaultStatus: http.StatusNoContent,
		Summary:       "Disconnect an app",
		Description:   "Ends the app's access at once, also for a call that is under way. The workflows it made stay.",
		Tags:          []string{"Auth"},
	}, handler.Disconnect)
}

// sessionOnly says in the document that a key doesn't do. The name is that of
// the session scheme the API package declares.
func sessionOnly() []map[string][]string { return []map[string][]string{{"session": {}}} }

func (handler *ConnectedApps) off() error {
	if handler.apps == nil {
		return huma.Error404NotFound("apps cannot sign in to this server: mcp.oauth is off")
	}
	return nil
}

// person is the signed-in person behind a request. An API key doesn't do, not
// even the workspace's own: this is a decision for whoever sees the page.
func (handler *ConnectedApps) person(ctx context.Context) (auth.Principal, error) {
	if err := handler.off(); err != nil {
		return auth.Principal{}, err
	}
	principal, found := auth.PrincipalFrom(ctx)
	if !found || principal.Kind != auth.KindSession || principal.UserID == "" {
		return auth.Principal{}, huma.Error403Forbidden("only somebody signed in to the dashboard can answer an app")
	}
	return principal, nil
}

// viewerOf stands for who is shown a request. A page can stay open while the
// browser is signed in to another account in another tab, and what it says then
// is not what an answer would do.
func viewerOf(person auth.Principal, request string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{person.UserID, person.TenantID, request}, "\x00")))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Request describes a waiting request.
func (handler *ConnectedApps) Request(ctx context.Context, input *getAppRequestInput) (*getAppRequestOutput, error) {
	person, err := handler.person(ctx)
	if err != nil {
		return nil, err
	}
	waiting, err := handler.apps.Request(ctx, input.Request)
	if err != nil {
		return nil, appRequestProblem(ctx, err)
	}
	workspace := person.TenantID
	if handler.store != nil {
		if tenant, err := handler.store.GetTenant(ctx, person.TenantID); err == nil && tenant.Name != "" {
			workspace = tenant.Name
		}
	}
	return &getAppRequestOutput{CacheControl: "no-store", Body: AppRequestResource{
		Name: waiting.ClientName, Host: waiting.Host, OnThisComputer: waiting.OnThisComputer,
		Scopes: scopeNames(waiting.Scopes), Email: person.Label, Workspace: workspace,
		Viewer: viewerOf(person, input.Request), ExpiresAt: waiting.ExpiresAt,
	}}, nil
}

// Answer lets an app in or turns it away.
//
// The session cookie is SameSite=Lax, which keeps other sites out but not a
// page on a sibling host. So the page that asks has to be one of this server's:
// a browser names it in Origin on every POST and lets no script change it.
func (handler *ConnectedApps) Answer(ctx context.Context, input *answerAppRequestInput) (*answerAppRequestOutput, error) {
	person, err := handler.person(ctx)
	if err != nil {
		return nil, err
	}
	request := requestFrom(ctx)
	if request == nil || !embed.IsSelfOrigin(request, handler.publicURL, request.Header.Get("Origin")) {
		return nil, huma.Error403Forbidden("only this server's own page can answer an app")
	}
	if input.Body.Viewer != viewerOf(person, input.Body.Request) {
		// The page tells this from a full workspace by the field.
		return nil, huma.Error409Conflict("the page was shown to another account: load the request again", &huma.ErrorDetail{
			Message: "another account is signed in by now", Location: "body.viewer",
		})
	}
	var redirectTo string
	if input.Body.Allow {
		scopes := make([]embed.Scope, len(input.Body.Scopes))
		for index, scope := range input.Body.Scopes {
			scopes[index] = embed.Scope(scope)
		}
		redirectTo, err = handler.apps.Allow(ctx, person, input.Body.Request, scopes)
	} else {
		redirectTo, err = handler.apps.Deny(ctx, input.Body.Request)
	}
	if err != nil {
		return nil, appRequestProblem(ctx, err)
	}
	return &answerAppRequestOutput{CacheControl: "no-store", Body: AppAnswerResource{RedirectTo: redirectTo}}, nil
}

func appRequestProblem(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, mcpoauth.ErrNoRequest):
		return huma.Error404NotFound("this request was answered already or has run out: connect again from the app")
	case errors.Is(err, repository.ErrOAuthGrantsFull):
		return huma.Error409Conflict(fmt.Sprintf("this workspace has %d connected apps and can't have more: disconnect one in Settings first",
			repository.MaxOAuthGrantsPerTenant))
	case errors.Is(err, auth.ErrUnauthenticated):
		return huma.Error403Forbidden("only somebody signed in to the dashboard can answer an app")
	default:
		return serverProblem(ctx, "could not read or answer the app's request", err)
	}
}

// List returns the connected apps of the caller's workspace.
func (handler *ConnectedApps) List(ctx context.Context, _ *struct{}) (*listConnectedAppsOutput, error) {
	if err := fullAuthority(ctx); err != nil {
		return nil, err
	}
	var grants []repository.OAuthGrant
	if handler.grants != nil {
		var err error
		if grants, err = handler.grants.ListGrants(ctx, handler.tenants.Resolve(ctx)); err != nil {
			return nil, serverProblem(ctx, "could not list the connected apps", err)
		}
	}
	out := &listConnectedAppsOutput{}
	out.Body.Items = make([]ConnectedAppResource, 0, len(grants))
	for _, grant := range grants {
		out.Body.Items = append(out.Body.Items, ConnectedAppResource{
			ID: grant.ID, Name: grant.ClientName, Host: mcpoauth.HostOf(grant.RedirectURI),
			Scopes: scopeNames(grant.Scopes), Email: grant.Email, CreatedAt: grant.CreatedAt, LastUsedAt: grant.LastUsedAt,
		})
	}
	return out, nil
}

// Disconnect ends an app's access.
func (handler *ConnectedApps) Disconnect(ctx context.Context, input *disconnectAppInput) (*struct{}, error) {
	if err := fullAuthority(ctx); err != nil {
		return nil, err
	}
	err := repository.ErrNotFound
	if handler.grants != nil && mcpoauth.IsText(input.ID) {
		err = handler.grants.EndGrant(ctx, handler.tenants.Resolve(ctx), input.ID)
	}
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("connected app not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "could not disconnect the app", err)
	}
	return nil, nil
}

// fullAuthority refuses a key with scopes in depth: the scope gate has no arm
// for these paths, and refuses them by default.
func fullAuthority(ctx context.Context) error {
	if principal, found := auth.PrincipalFrom(ctx); found && principal.Scoped() {
		return huma.Error403Forbidden("scope_denied: a scoped key cannot see or change the connected apps")
	}
	return nil
}

func scopeNames(scopes []embed.Scope) []string {
	names := make([]string, len(scopes))
	for index, scope := range scopes {
		names[index] = string(scope)
	}
	return names
}
