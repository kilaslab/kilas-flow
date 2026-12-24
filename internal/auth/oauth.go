package auth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
)

// What an app that signed in to /mcp holds. Each has a prefix of its own, so
// none is ever taken for an API key: /api/v1 knows its keys by KeyVersion and
// has no other bearer credential.
const (
	// OAuthAccessVersion prefixes the token an app sends to /mcp.
	OAuthAccessVersion = "kfo1"
	// OAuthRefreshVersion prefixes the token it gets the next one with.
	OAuthRefreshVersion = "kfr1"
	// OAuthCodeVersion prefixes the authorization code a browser carries to it.
	OAuthCodeVersion = "kfc1"
)

// oauthSecretBytes is as wide as an API key's secret, for the same reason: a
// plain SHA-256 is enough of a stored form for it.
const oauthSecretBytes = 32

// MintOAuthSecret draws a new credential of a kind and returns it with its
// stored form. The credential itself exists only in the answer that hands it
// out.
func MintOAuthSecret(version string) (secret, hash string, err error) {
	raw := make([]byte, oauthSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate an OAuth credential: %w", err)
	}
	secret = version + "_" + base64.RawURLEncoding.EncodeToString(raw)
	return secret, HashKeySecret(secret), nil
}

// LooksLikeOAuthAccess reports whether a bearer token claims to be an app's
// access token, before anything about it is verified.
func LooksLikeOAuthAccess(token string) bool {
	return strings.HasPrefix(token, OAuthAccessVersion+"_")
}
