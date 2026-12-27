package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// OwnerStore creates the account that owns a server, once.
// repository.GORMAuthStore is the store.
type OwnerStore interface {
	ClaimServer(ctx context.Context, owner repository.NewOwner) (repository.User, error)
	ClaimServerAs(ctx context.Context, tenant repository.TenantScope, userID string) error
}

// setup is what the setup operations work with.
type setup struct {
	owners OwnerStore
	gate   *signin.Gate
	server config.Server
	tenant string
}

// WithSetup lets the first visitor create this server's owner. tenant is the
// one a new server's owner belongs to. Without it the setup operations answer
// that there is nothing to set up.
func (handler *Auth) WithSetup(owners OwnerStore, gate *signin.Gate, server config.Server, tenant string) *Auth {
	if tenant == "" {
		tenant = repository.DefaultTenantID
	}
	handler.setup = setup{owners: owners, gate: gate, server: server, tenant: tenant}
	return handler
}

// The states GET /setup reports.
const (
	setupNew  = "new"
	setupOpen = "open"
	setupDone = "done"
)

type setupOutput struct {
	// NoStore keeps the answer out of every cache: the next one may differ.
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		State        string `json:"state" enum:"new,open,done" doc:"new: the server has no owner and answers nothing else until it has one. open: it runs without a sign-in, and creating the owner turns sign-in on. done: there is nothing to set up"`
		CodeRequired bool   `json:"codeRequired" doc:"Whether creating the owner takes the one-time code from the server's log. Not in the first hour of a new server that only this computer can reach"`
		Container    bool   `json:"container" doc:"Whether the server knows that it runs in a container whose port is published, so its log is the container's"`
	}
}

type createOwnerInput struct {
	Body struct {
		Name     string `json:"name,omitempty" maxLength:"255" doc:"The owner's name, as the dashboard shows it"`
		Email    string `json:"email" minLength:"3" maxLength:"255" pattern:"^[^@\\s]+@[^@\\s]+$" doc:"The address to sign in with. On a server that has accounts already it may be one of theirs, with its password"`
		Password string `json:"password" minLength:"8" maxLength:"1024" doc:"At least 8 characters. Hashed with PBKDF2 before it reaches the database"`
		Code     string `json:"code,omitempty" maxLength:"64" doc:"The one-time code from the server's log, where GET /setup says it is required"`
	}
}

func (handler *Auth) registerSetup(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-setup", Method: http.MethodGet, Path: "/setup",
		Summary: "Say whether this server still needs an owner",
		Description: "Public, because it is asked before anybody has an account. It says nothing about " +
			"who owns the server or whether it has other accounts.",
		Tags:        []string{"Auth"},
		Middlewares: withRequest,
	}, handler.GetSetup)

	huma.Register(api, huma.Operation{
		OperationID: "create-owner", Method: http.MethodPost, Path: "/setup/owner",
		Summary: "Create the owner account",
		Description: "Creates the account that owns this server, signs it in and turns sign-in on. It works " +
			"once: afterwards, and for the second of two requests that arrive together, the answer is 409. " +
			"Except in the first hour of a new server that only this computer can reach, it takes the one-time code that " +
			"the server prints in its log.",
		Tags:         []string{"Auth"},
		MaxBodyBytes: maxSignInBody,
		Middlewares:  withRequest,
		Metadata:     sensitiveBody(),
	}, handler.CreateOwner)
}

// GetSetup says whether the server waits for an owner, and whether this
// visitor needs the code.
func (handler *Auth) GetSetup(ctx context.Context, _ *struct{}) (*setupOutput, error) {
	out := &setupOutput{CacheControl: "no-store"}
	out.Body.State = setupDone
	state, claimable, err := handler.setup.gate.Claimable(ctx)
	if err != nil {
		return nil, unavailableProblem(ctx, "could not read the state of this server", err)
	}
	if !claimable || handler.setup.owners == nil {
		return out, nil
	}
	out.Body.State = setupNew
	if state.SignIn == repository.SignInOpen {
		out.Body.State = setupOpen
	}
	out.Body.CodeRequired = handler.codeRequired(ctx, state)
	out.Body.Container = handler.setup.server.PublishedOn != ""
	return out, nil
}

// codeRequired says whether the visitor has to show the code from the log.
//
// Everybody does on a server that was already in use: whoever takes its owner
// account locks out the people who use it, and it has had time to be published
// in ways this server cannot see. On a new one nothing is lost yet, and the
// person at the computer it runs on is spared the trip to the log for a while.
func (handler *Auth) codeRequired(ctx context.Context, state repository.Installation) bool {
	request := requestFrom(ctx)
	return state.InUse() || !isNew(state.CreatedAt, time.Now()) || request == nil ||
		!signin.FromThisComputer(request, handler.setup.server)
}

// codeFreeFor is how long the person at a new server's own computer is spared
// the code. Whoever starts a server opens it soon after. One that is forgotten,
// and later published through something that hides where its visitors come from,
// must not go to the first of them.
const codeFreeFor = time.Hour

// isNew says whether a server made at created is still in its first hour. A
// time that is still to come, from a clock that was wrong, is no first hour;
// the database's clock may be a little ahead of this one.
func isNew(created, now time.Time) bool {
	age := now.Sub(created)
	return age > -time.Minute && age <= codeFreeFor
}

// CreateOwner creates the owner account and signs it in.
func (handler *Auth) CreateOwner(ctx context.Context, input *createOwnerInput) (*loginOutput, error) {
	if handler.store == nil || handler.issuer == nil {
		return nil, huma.Error503ServiceUnavailable("authentication is not configured on this instance")
	}
	state, claimable, err := handler.setup.gate.Claimable(ctx)
	if err != nil {
		return nil, unavailableProblem(ctx, "could not read the state of this server", err)
	}
	if !claimable || handler.setup.owners == nil {
		return nil, ownerExists()
	}

	// The code is checked before anything that costs something, and a right one
	// is never made to wait: a stranger who keeps guessing must not be able to
	// use up the allowance of the operator behind the same proxy.
	if handler.codeRequired(ctx, state) && !signin.MatchCode(input.Body.Code, state.SetupCode) {
		return nil, handler.refuseCode(ctx, input.Body.Code)
	}

	user, err := handler.claim(ctx, state, input)
	if err != nil {
		return nil, err
	}
	handler.setup.gate.Forget()
	slog.InfoContext(ctx, "the owner account was created; this server now asks for a sign-in",
		slog.String("email", user.Email), slog.String("tenant", user.TenantID))
	return handler.startSession(ctx, user)
}

// claim makes the server the visitor's, with a new account or with the one
// they already have.
func (handler *Auth) claim(ctx context.Context, state repository.Installation, input *createOwnerInput) (repository.User, error) {
	// The data of a server that ran without a sign-in is all the default
	// tenant's, whatever auth.bootstrap_tenant says about a new one. An owner
	// anywhere else would sign in to an empty workspace.
	tenant := repository.TenantScope{ID: handler.setup.tenant}
	if state.InUse() {
		tenant.ID = repository.DefaultTenantID
	}

	existing, err := handler.store.FindUserForLogin(ctx, input.Body.Email)
	switch {
	case err == nil:
		// This checks the password of an account, so it is as slow to guess as
		// signing in is. Its allowance is its own: only somebody with the code
		// gets here, and a stranger who keeps failing to sign in must not hold
		// them up.
		account, clientIP := existing.Email, clientAddress(ctx)
		if err := handler.allowance("claim:" + account); err != nil {
			return repository.User{}, err
		}
		matched, busy := handler.matchPassword(ctx, input.Body.Password, existing.PasswordHash)
		if busy {
			return repository.User{}, handler.busyRefusal()
		}
		if !matched {
			handler.noteRefusal(ctx, account, clientIP, "wrong password")
			handler.limiter.Fail("claim:" + account)
		}
		if !matched || existing.DisabledAt != nil || existing.TenantID != tenant.ID {
			detail := "this server already has an account with that address: use its password, or another address"
			return repository.User{}, huma.Error409Conflict(detail, &huma.ErrorDetail{Location: "body.email", Message: detail})
		}
		if err := handler.setup.owners.ClaimServerAs(ctx, tenant, existing.ID); err != nil {
			return repository.User{}, handler.claimProblem(ctx, err)
		}
		return existing, nil
	case !errors.Is(err, repository.ErrNotFound):
		return repository.User{}, serverProblem(ctx, "could not read the account", err)
	}

	var hash string
	var hashErr error
	if !handler.inPasswordSlot(ctx, func() { hash, hashErr = auth.HashPassword(input.Body.Password) }) {
		return repository.User{}, handler.busyRefusal()
	}
	if hashErr != nil {
		return repository.User{}, serverProblem(ctx, "could not store the password", hashErr)
	}
	user, err := handler.setup.owners.ClaimServer(ctx, repository.NewOwner{
		Tenant: tenant, Email: input.Body.Email, Name: input.Body.Name, PasswordHash: hash,
	})
	if err != nil {
		return repository.User{}, handler.claimProblem(ctx, err)
	}
	user.PasswordHash = hash
	return user, nil
}

func (handler *Auth) claimProblem(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, repository.ErrOwnerExists):
		handler.setup.gate.Forget()
		return ownerExists()
	case errors.Is(err, repository.ErrAlreadyExists), errors.Is(err, repository.ErrNotFound):
		return huma.Error409Conflict("the accounts of this server changed while this one was created: try again")
	default:
		return serverProblem(ctx, "could not create the owner account", err)
	}
}

func ownerExists() error {
	return huma.Error409Conflict("there is nothing to set up here: this server already has an owner or keys in use, or runs with sign-in switched off")
}

// refuseCode answers a missing or wrong code, and slows down whoever keeps
// sending them.
func (handler *Auth) refuseCode(ctx context.Context, presented string) error {
	clientIP := clientAddress(ctx)
	if allowed, retryAfter := handler.limiter.Allow("setup:" + clientIP); !allowed {
		return huma.ErrorWithHeaders(
			huma.Error429TooManyRequests("too many attempts; wait and try again"),
			http.Header{"Retry-After": []string{strconv.Itoa(int(retryAfter / time.Second))}},
		)
	}
	if presented == "" {
		return codeRefusal("creating the owner account takes the setup code from the server's log")
	}
	slog.WarnContext(ctx, "a wrong setup code was refused",
		slog.String("client_ip", clientIP), slog.String("request_id", middleware.RequestIDFrom(ctx)))
	return codeRefusal("that is not this server's setup code")
}

// codeRefusal names the field, so the page can say it where the code is typed.
func codeRefusal(detail string) error {
	return huma.Error403Forbidden(detail, &huma.ErrorDetail{Location: "body.code", Message: detail})
}
