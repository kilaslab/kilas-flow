package credentials

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// A token request takes a moment, and the credential can be edited, connected
// again or pointed elsewhere while the answer is on its way. This file decides
// what of the answer is still the credential's.
//
// RenewedTokens and ConnectedTokens compare two states of the stored payload, with references to
// a secret manager as they are stored: the one the request was made from,
// held, and the one that is there now, stored.
//
// Neither lets a token into a credential that has been moved since. Whoever
// moves a credential has to send its secrets again (RequireSecretsOnNewTarget),
// but nobody checks that they are the right ones: a person who does not know
// them could enter anything, wait for a run's refresh, and have the real token
// sent where they like.

// oAuth2ClientFields are the fields beside oAuth2IdentityFields that name the
// client a sign-in belongs to, for the types that have them.
var oAuth2ClientFields = []string{"clientId", "tenantId"}

// RenewedTokens returns the part of token, the answer to a refresh, that still
// belongs to the credential, and whether the credential still holds the
// sign-in the refresh was made for. Without a token it only answers that.
//
// The refresh token names the sign-in: besides Connect and an edit, nothing
// but a refresh replaces it. An access token is no measure, since Connect can
// keep the refresh token of the same account beside a new one, and the answer
// is then the successor of what the credential holds. A client-credentials
// token has no refresh token, so its client is compared, secret included.
//
// Slack gives a credential a bot token and a user token, each with its own
// refresh token. Each is judged by its own: a renewed token whose predecessor
// is still there has to be stored, because Slack has retired that one.
func RenewedTokens(held, stored Record, token map[string]string) (map[string]string, bool) {
	if movedSince(held, stored) {
		return nil, false
	}
	same := func(keys ...string) bool { return sameFields(held, stored, keys) }
	if IsSlackOAuth(held.Type) {
		keep, whole := map[string]string{}, true
		for _, keys := range [][]string{
			{"refresh_token", "access_token", "expiry"},
			{slackUserRefreshField, SlackUserTokenField, slackUserExpiryField},
		} {
			if !same(keys[0]) {
				whole = false
				continue
			}
			for _, key := range keys {
				if value, renewed := token[key]; renewed {
					keep[key] = value
				}
			}
		}
		return keep, whole
	}
	if !same("refresh_token") {
		return nil, false
	}
	if IsOAuth2(held.Type) {
		if !same(oAuth2IdentityFields...) || OAuth2Grant(stored.Fields) == OAuth2GrantClientCredentials && !same("clientSecret") {
			return nil, false
		}
	}
	return token, true
}

// ConnectedTokens returns what to store of token, what a finished sign-in was
// given, and whether it may be stored at all: the credential still names the
// same client at the same server, and has not been moved.
//
// A sign-in without a refresh token leaves the stored one alone when it is the
// same account's, which was judged from held. One that another account's
// sign-in stored since is dropped, or the next refresh would switch the
// credential over to that account.
func ConnectedTokens(held, stored Record, token map[string]string) (map[string]string, bool) {
	if !sameFields(held, stored, clientFields(held.Type)) || movedSince(held, stored) {
		return nil, false
	}
	if _, answered := token["refresh_token"]; !answered && !sameFields(held, stored, []string{"refresh_token"}) &&
		!SameOAuthAccount(stored.Fields[GoogleAccountField], token[GoogleAccountField]) {
		token = maps.Clone(token)
		token["refresh_token"] = ""
	}
	return token, true
}

func clientFields(typeID string) []string {
	if IsOAuth2(typeID) {
		return oAuth2IdentityFields
	}
	return oAuth2ClientFields
}

// OAuthTarget names the client, the server and the hosts a sign-in is made for.
// Connect puts it into the state, so a credential that was moved while the
// person was at the provider is noticed before the code is sent anywhere. It is
// keyed, because the state travels in URLs.
func OAuthTarget(secret []byte, record Record, fields map[string]string) string {
	parts := []string{record.Type}
	for _, key := range clientFields(record.Type) {
		parts = append(parts, strings.TrimSpace(fields[key]))
	}
	hosts := scopeEntries(record.EffectiveDomains())
	slices.Sort(hosts)
	text, _ := json.Marshal([][]string{parts, hosts})
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(append([]byte("kilasflow-oauth-target\x00"), text...))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func sameFields(held, stored Record, keys []string) bool {
	for _, key := range keys {
		if strings.TrimSpace(held.Fields[key]) != strings.TrimSpace(stored.Fields[key]) {
			return false
		}
	}
	return true
}

// movedSince reports whether the credential's secrets go somewhere now where
// they did not go before.
func movedSince(held, stored Record) bool {
	credentialType, found := Default().Get(stored.Type)
	return found && targetMove(credentialType, held, stored) != ""
}
