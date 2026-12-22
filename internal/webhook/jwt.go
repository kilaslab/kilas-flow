package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"github.com/kilaslab/kilas-flow/internal/jwtkey"
)

// verifyJWT answers who the caller is, or why not. The status split matches the
// rest of Handler.authenticate: 401 is the caller's fault (no token, bad
// signature, expired), 500 is this endpoint's (algorithm missing, key material
// missing or unreadable).
func verifyJWT(r *http.Request, fields map[string]string) (map[string]any, int, error) {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	scheme, presented, found := strings.Cut(authorization, " ")
	if !found || !strings.EqualFold(strings.TrimSpace(scheme), "Bearer") || strings.TrimSpace(presented) == "" {
		return nil, http.StatusUnauthorized, errors.New("This endpoint requires a bearer token.")
	}

	algorithm, key, err := jwtkey.Verifying(fields)
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("This webhook's JWT credential %w.", err)
	}

	// The token's own `exp` and `nbf` are checked when it carries them, which is
	// what n8n's jwt.verify does; a token with no `exp` never expires and is
	// accepted, as it is there. `iat` is not checked — the library validates it
	// only under jwt.WithIssuedAt(), which this server does not pass.
	parsed, err := jwt.Parse(strings.TrimSpace(presented), func(*jwt.Token) (any, error) { return key, nil }, jwt.WithValidMethods([]string{algorithm}), jwt.WithJSONNumber())
	if err != nil {
		return nil, http.StatusUnauthorized, errors.New("This token was not accepted.")
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, http.StatusInternalServerError, errors.New("This token's payload could not be read.")
	}
	return jwtkey.Claims(claims), 0, nil
}

// jwtClaimsKey carries a verified token's payload from admit to the item shape.
type jwtClaimsKey struct{}

func withJWTClaims(r *http.Request, claims map[string]any) {
	*r = *r.WithContext(context.WithValue(r.Context(), jwtClaimsKey{}, claims))
}

func jwtClaims(r *http.Request) map[string]any {
	claims, _ := r.Context().Value(jwtClaimsKey{}).(map[string]any)
	return claims
}
