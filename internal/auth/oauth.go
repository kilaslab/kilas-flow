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
	drawn, err := drawOAuthSecret()
	if err != nil {
		return "", "", err
	}
	secret = version + "_" + drawn
	return secret, HashKeySecret(secret), nil
}

func drawOAuthSecret() (string, error) {
	raw := make([]byte, oauthSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate an OAuth credential: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// MintOAuthRefresh draws a refresh token: "kfr1_<family>.<secret>". The family
// is shared by all refresh tokens that follow each other, and the secret is the
// token's own. By its family a token is still known when its own row is long
// gone. before is the token this one replaces; empty draws a new family.
func MintOAuthRefresh(before string) (token, hash string, err error) {
	family, found := oauthFamily(before)
	if !found {
		if family, _, err = MintOAuthSecret(OAuthRefreshVersion); err != nil {
			return "", "", err
		}
	}
	drawn, err := drawOAuthSecret()
	if err != nil {
		return "", "", err
	}
	token = family + "." + drawn
	return token, HashKeySecret(token), nil
}

// HashOAuthFamily returns the stored form of a refresh token's family. found is
// false for what is no refresh token.
func HashOAuthFamily(token string) (hash string, found bool) {
	family, found := oauthFamily(token)
	if !found {
		return "", false
	}
	return HashKeySecret(family), true
}

func oauthFamily(token string) (string, bool) {
	family, _, found := strings.Cut(token, ".")
	drawn, refresh := strings.CutPrefix(family, OAuthRefreshVersion+"_")
	return family, found && refresh && len(drawn) == base64.RawURLEncoding.EncodedLen(oauthSecretBytes)
}

// LooksLikeOAuthAccess reports whether a bearer token claims to be an app's
// access token, before anything about it is verified.
func LooksLikeOAuthAccess(token string) bool {
	return strings.HasPrefix(token, OAuthAccessVersion+"_")
}
