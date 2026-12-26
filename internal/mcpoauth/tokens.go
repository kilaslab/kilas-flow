package mcpoauth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// token is where an app trades a code, and later its refresh token, for the
// next tokens.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Pragma", "no-cache")
	sent, refused := s.form(w, r)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	switch sent["grant_type"] {
	case "authorization_code":
		s.useCode(w, r, sent)
	case "refresh_token":
		s.refresh(w, r, sent)
	default:
		s.fail(w, r, &problem{http.StatusBadRequest, "unsupported_grant_type", "grant_type has to be authorization_code or refresh_token"})
	}
}

// fail refuses a request that brought no code and no token of anybody's, against
// the allowance of its address. One that did is never held up by what strangers
// at the same address do: behind a proxy that is everybody.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, refusal *problem) {
	if !allow(w, s.failures, network(r)) {
		tooMany(w)
		return
	}
	refusal.write(w)
}

// form reads a form post. Nothing is taken from the query of the address: a
// secret there would be in every log.
func (s *Server) form(w http.ResponseWriter, r *http.Request) (map[string]string, *problem) {
	body, refused := readBody(w, r, "application/x-www-form-urlencoded")
	if refused != nil {
		return nil, refused
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, &problem{http.StatusBadRequest, "invalid_request", "the body is not a form"}
	}
	sent, refused := single(values)
	if refused != nil {
		return nil, refused
	}
	for _, resource := range values["resource"] {
		if !s.isResource(resource) {
			return nil, &problem{http.StatusBadRequest, "invalid_target", "resource has to be " + s.resource}
		}
	}
	return sent, nil
}

// invalid is the one answer for a code or refresh token that gets nothing. It
// does not say why: whoever holds one that isn't theirs learns nothing from it.
//
// But an app whose registration is gone is told so, because it has to register
// again: signing in again with what it has would only end on an error page.
func (s *Server) invalid(ctx context.Context, clientID string) *problem {
	if !strings.HasPrefix(clientID, "https://") {
		switch _, err := s.options.Store.GetClient(ctx, clientID); {
		case errors.Is(err, repository.ErrNotFound):
			return &problem{http.StatusUnauthorized, "invalid_client", "this app is not registered here any more: register again"}
		case err != nil:
			return s.unavailable(ctx, err)
		}
	}
	return &problem{http.StatusBadRequest, "invalid_grant", "it is not valid, was used before or has run out: sign in again"}
}

func (s *Server) useCode(w http.ResponseWriter, r *http.Request, sent map[string]string) {
	for _, name := range []string{"code", "client_id", "code_verifier"} {
		if sent[name] == "" {
			s.fail(w, r, &problem{http.StatusBadRequest, "invalid_request", name + " is missing"})
			return
		}
	}
	ctx := r.Context()
	grant, err := s.options.Store.GrantByCode(ctx, auth.HashKeySecret(sent["code"]))
	switch {
	case errors.Is(err, repository.ErrNotFound):
		s.fail(w, r, s.invalid(ctx, sent["client_id"]))
		return
	case err != nil:
		s.unavailable(ctx, err).write(w)
		return
	}
	// One that was used ends the grant, whatever is left of the allowance:
	// whoever has the tokens could use it up to keep this from being seen.
	reused := grant.CodeUsedAt != nil && grant.RevokedAt == nil
	if !reused && !allow(w, s.grants, grant.ID) {
		tooMany(w)
		return
	}
	// A code that was used is reported by UseCode, whoever sends it and with
	// whatever: it is known to somebody it was not for, and that is enough.
	if grant.CodeUsedAt == nil {
		// OAuth 2.1 has no redirect_uri here any more: PKCE does what it was for.
		elsewhere := sent["redirect_uri"] != "" && sent["redirect_uri"] != grant.RedirectURI
		if grant.ClientID != sent["client_id"] || elsewhere ||
			!verifies(sent["code_verifier"], grant.Challenge) || !grant.CodeExpiresAt.After(s.options.Now()) {
			s.invalid(ctx, sent["client_id"]).write(w)
			return
		}
		if !s.stands(w, r, grant) {
			return
		}
	}
	s.handOut(w, r, grant, "", func(pair repository.OAuthPair) error { return s.options.Store.UseCode(ctx, grant, pair) })
}

// verifies checks PKCE: the code was asked for by whoever has the verifier.
func verifies(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request, sent map[string]string) {
	for _, name := range []string{"refresh_token", "client_id"} {
		if sent[name] == "" {
			s.fail(w, r, &problem{http.StatusBadRequest, "invalid_request", name + " is missing"})
			return
		}
	}
	ctx := r.Context()
	token, grant, err := s.find(ctx, sent["refresh_token"])
	now := s.options.Now()
	mine := grant.ClientID == sent["client_id"] && grant.Resource == s.resource
	// As with a code: one that was used is looked at before the allowance, and
	// also when its own time is over.
	reused := err == nil && mine && grant.Reused(token, now, refreshGrace)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		s.fail(w, r, s.invalid(ctx, sent["client_id"]))
		return
	case err != nil:
		s.unavailable(ctx, err).write(w)
		return
	case !reused && !allow(w, s.grants, grant.ID):
		tooMany(w)
		return
	case token.Kind != repository.OAuthRefresh, !mine, !reused && !token.ExpiresAt.After(now):
		s.invalid(ctx, sent["client_id"]).write(w)
		return
	}
	if !s.stands(w, r, grant) {
		return
	}
	// A scope sent along is not looked at. The app may name what it first asked
	// for, and what it has is what the person chose.
	s.handOut(w, r, grant, sent["refresh_token"], func(pair repository.OAuthPair) error {
		return s.options.Store.Refresh(ctx, grant, token, pair, refreshGrace)
	})
}

// find reads a token an app sent and its grant.
func (s *Server) find(ctx context.Context, token string) (repository.OAuthToken, repository.OAuthGrant, error) {
	hash := auth.HashKeySecret(token)
	if family, found := auth.HashOAuthFamily(token); found {
		return s.options.Store.FindRefresh(ctx, hash, family)
	}
	return s.options.Store.FindToken(ctx, hash)
}

// stands answers for a grant that is over.
func (s *Server) stands(w http.ResponseWriter, r *http.Request, grant repository.OAuthGrant) bool {
	switch err := s.options.Store.Stands(r.Context(), grant); {
	case errors.Is(err, repository.ErrUnavailable):
		s.unavailable(r.Context(), err).write(w)
		return false
	case err != nil:
		s.invalid(r.Context(), grant.ClientID).write(w)
		return false
	}
	return true
}

// handOut makes two tokens, stores their hashes with keep, and sends them.
// before is the refresh token they are for, if they are for one.
func (s *Server) handOut(w http.ResponseWriter, r *http.Request, grant repository.OAuthGrant, before string, keep func(repository.OAuthPair) error) {
	access, accessHash, err := auth.MintOAuthSecret(auth.OAuthAccessVersion)
	if err != nil {
		s.unavailable(r.Context(), err).write(w)
		return
	}
	refresh, refreshHash, err := auth.MintOAuthRefresh(before)
	if err != nil {
		s.unavailable(r.Context(), err).write(w)
		return
	}
	familyHash, _ := auth.HashOAuthFamily(refresh)
	now := s.options.Now().UTC()
	err = keep(repository.OAuthPair{
		AccessHash: accessHash, RefreshHash: refreshHash, FamilyHash: familyHash,
		AccessExpires: now.Add(accessLife), RefreshExpires: now.Add(refreshLife),
	})
	switch {
	case errors.Is(err, repository.ErrOAuthReused):
		s.options.Logger.WarnContext(r.Context(), "an app was signed out: its code or refresh token was used twice",
			"tenant", grant.TenantID, "grant", grant.ID, "app", grant.ClientName)
		s.invalid(r.Context(), grant.ClientID).write(w)
		return
	case err != nil:
		s.unavailable(r.Context(), err).write(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": int(accessLife / time.Second),
		"refresh_token": refresh, "scope": scopeText(offeredOf(grant.Scopes)),
	})
}

// revoke is an app signing itself out (RFC 7009). A refresh token ends all it
// was given with it, an access token only itself. The answer is the same for a
// token there never was.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	sent, refused := s.form(w, r)
	if refused == nil && sent["token"] == "" {
		refused = &problem{http.StatusBadRequest, "invalid_request", "token is missing"}
	}
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	ctx := r.Context()
	token, grant, err := s.find(ctx, sent["token"])
	switch {
	case errors.Is(err, repository.ErrNotFound):
		if !allow(w, s.failures, network(r)) {
			tooMany(w)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	case err != nil:
		s.unavailable(ctx, err).write(w)
		return
	case !allow(w, s.grants, grant.ID):
		tooMany(w)
		return
	case sent["client_id"] != "" && sent["client_id"] != grant.ClientID:
		refuse(w, http.StatusBadRequest, "invalid_client", "the token is not this client's")
		return
	}
	if token.Kind == repository.OAuthRefresh {
		err = s.options.Store.EndGrant(ctx, repository.TenantScope{ID: grant.TenantID}, grant.ID)
	} else {
		err = s.options.Store.DropToken(ctx, token.Hash)
	}
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		s.unavailable(ctx, err).write(w)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// Principal is the caller an access token stands for at /mcp: one like an API
// key with the scopes the person chose, in their workspace. The grant takes the
// place of the key, and stays the same when the tokens change, so an app keeps
// the workflows it made.
//
// Its error is a refusal, except repository.ErrUnavailable: then the token could
// not be looked up at all.
func (s *Server) Principal(ctx context.Context, token string) (auth.Principal, error) {
	if !auth.LooksLikeOAuthAccess(token) {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	stored, grant, err := s.options.Store.FindToken(ctx, auth.HashKeySecret(token))
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return auth.Principal{}, auth.ErrUnauthenticated
	case err != nil:
		return auth.Principal{}, err
	case stored.Kind != repository.OAuthAccess, !stored.ExpiresAt.After(s.options.Now()), grant.Resource != s.resource:
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	if err := s.options.Store.Stands(ctx, grant); err != nil {
		return auth.Principal{}, err
	}
	s.options.Store.Touch(ctx, grant)
	// offeredOf never returns none, which would read as a key without limits.
	return auth.Principal{
		TenantID: grant.TenantID, KeyID: grant.ID, Kind: auth.KindAPIKey,
		Label: strings.TrimSpace(grant.ClientName), Scopes: offeredOf(grant.Scopes),
	}, nil
}

// pruneInterval is how often Sweep comes by.
const pruneInterval = time.Hour

// Sweep deletes what has run out until ctx ends. The first pass is at once. It
// runs with mcp.oauth off too: what was allowed before that still ends.
func Sweep(ctx context.Context, store *repository.GORMOAuthStore, logger *slog.Logger) {
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()
	for {
		if _, err := store.Prune(ctx); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "what is left of ended app sign-ins could not be deleted", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
