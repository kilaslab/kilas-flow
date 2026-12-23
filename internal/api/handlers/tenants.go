package handlers

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// PrincipalTenants resolves a request's tenant from whatever authenticated it.
//
// This is the seam every repository call already went through; it simply had
// nothing to read before. Nothing downstream changes.
type PrincipalTenants struct {
	// fallback is the tenant a request with no principal resolves to. It is
	// repository.DefaultTenantID only on an installation with authentication
	// turned off, where every caller is by definition the operator. With
	// authentication on it is empty, so a request that somehow reached a
	// handler unauthenticated scopes to a tenant that owns nothing rather than
	// to the tenant that owns everything.
	fallback string
	// signIn, when set, empties the fallback for as long as it says yes.
	signIn SignInGate
}

// SignInGate says whether the server asks for a sign-in now, and yes when it
// cannot find out. signin.Gate is one.
type SignInGate interface {
	On(ctx context.Context) bool
}

var _ TenantResolver = (*PrincipalTenants)(nil)

// NewPrincipalTenants builds the resolver.
func NewPrincipalTenants(fallbackTenantID string) *PrincipalTenants {
	return &PrincipalTenants{fallback: fallbackTenantID}
}

// NewSignInTenants builds the resolver of a server that may ask for a sign-in
// or not, and may start to while it runs: a request with no principal is the
// default tenant's only while the server asks for none.
func NewSignInTenants(signIn SignInGate) *PrincipalTenants {
	return &PrincipalTenants{fallback: repository.DefaultTenantID, signIn: signIn}
}

// Resolve returns the tenant this request may touch.
//
// An embed session wins over an API key. A request carrying both is inside an
// iframe the host opened, and the embed session is the narrower authority of
// the two — it names one workflow, where the key names a whole tenant. Reading
// the key instead would silently widen a request the host deliberately confined.
func (resolver *PrincipalTenants) Resolve(ctx context.Context) repository.TenantScope {
	if session, found := middleware.EmbedSessionFrom(ctx); found {
		return repository.TenantScope{ID: session.TenantID}
	}
	if principal, found := auth.PrincipalFrom(ctx); found {
		return repository.TenantScope{ID: principal.TenantID}
	}
	if resolver.signIn != nil && resolver.signIn.On(ctx) {
		return repository.TenantScope{}
	}
	return repository.TenantScope{ID: resolver.fallback}
}
