package credentials_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// A generic OAuth2 credential's stored client secret is sent to its token
// endpoint. An update that moves either URL to another origin while keeping
// the stored secret would aim it at a server the editor chose, so the secret
// has to come with the update.
func TestAnOAuth2UpdateMovingTheTokenURLNeedsTheClientSecret(t *testing.T) {
	t.Parallel()
	stored := map[string]string{
		"authUrl":        "https://id.example.com/oauth/authorize",
		"accessTokenUrl": "https://id.example.com/oauth/token",
		"clientId":       "cid", "clientSecret": "stored-secret",
	}
	for _, testCase := range []struct {
		name    string
		key     string // the URL field the update changes, if any
		value   string
		sent    map[string]string // beyond the URL, what the request sent
		refused bool
	}{
		{"a path change on the same origin", "accessTokenUrl", "https://id.example.com/v2/oauth/token", nil, false},
		{"a query added on the same origin", "accessTokenUrl", "https://id.example.com/oauth/token?tenant=a", nil, false},
		{"the default port written out", "accessTokenUrl", "https://id.example.com:443/oauth/token", nil, false},
		{"another case and a trailing dot", "accessTokenUrl", "https://ID.Example.com./oauth/token", nil, false},
		{"another host", "accessTokenUrl", "https://attacker.example.net/oauth/token", nil, true},
		{"a sibling subdomain", "accessTokenUrl", "https://evil.example.com/oauth/token", nil, true},
		{"userinfo that names the old host", "accessTokenUrl", "https://id.example.com@attacker.example.net/oauth/token", nil, true},
		{"the scheme stepped down", "accessTokenUrl", "http://id.example.com/oauth/token", nil, true},
		{"another port", "accessTokenUrl", "https://id.example.com:8443/oauth/token", nil, true},
		{"a URL that does not parse", "accessTokenUrl", "https://id.example.com:bad/oauth/token", nil, true},
		{"a URL with no host", "accessTokenUrl", "/oauth/token", nil, true},
		{"the authorization URL to another host", "authUrl", "https://attacker.example.net/authorize", nil, true},
		{"the placeholder sent for the secret", "accessTokenUrl", "https://attacker.example.net/oauth/token",
			map[string]string{"clientSecret": credentials.RedactedValue}, true},
		{"the secret typed again", "accessTokenUrl", "https://attacker.example.net/oauth/token",
			map[string]string{"clientSecret": "their-own-secret"}, false},
		{"the secret cleared", "accessTokenUrl", "https://attacker.example.net/oauth/token",
			map[string]string{"clientSecret": ""}, false},
		{"the authorization URL cleared", "authUrl", "", nil, false},
		{"nothing moved", "", "", nil, false},
	} {
		merged := map[string]string{}
		for key, value := range stored {
			merged[key] = value
		}
		sent := map[string]string{}
		for key, value := range testCase.sent {
			sent[key] = value
			if value != credentials.RedactedValue {
				merged[key] = value
			}
		}
		if testCase.key != "" {
			sent[testCase.key] = testCase.value
			merged[testCase.key] = testCase.value
		}
		err := requireOnUpdate(credentials.OAuth2Type, stored, sent, merged)
		if (err != nil) != testCase.refused {
			t.Errorf("%s: error = %v, want refused %v", testCase.name, err, testCase.refused)
			continue
		}
		if err == nil {
			continue
		}
		var located *fielderr.Error
		if !errors.As(err, &located) || located.Field != "fields.clientSecret" {
			t.Errorf("%s: error %v is not located on fields.clientSecret", testCase.name, err)
		}
		if strings.Contains(err.Error(), "stored-secret") || strings.Contains(err.Error(), testCase.value) && testCase.value != "" {
			t.Errorf("%s: error %q repeats a value", testCase.name, err)
		}
	}
}

func TestAnOAuth2UpdateRefusalNamesTheURLThatMoved(t *testing.T) {
	t.Parallel()
	stored := map[string]string{
		"authUrl": "https://id.example.com/authorize", "accessTokenUrl": "https://id.example.com/token",
		"clientSecret": "s",
	}
	merged := map[string]string{
		"authUrl": "https://other.example.net/authorize", "accessTokenUrl": "https://id.example.com/token",
		"clientSecret": "s",
	}
	err := requireOnUpdate(credentials.OAuth2Type, stored, map[string]string{"authUrl": merged["authUrl"]}, merged)
	if err == nil || !strings.Contains(err.Error(), "Authorization URL") || !strings.Contains(err.Error(), "Client secret") {
		t.Fatalf("error = %v, want it to name the Authorization URL and the Client secret", err)
	}
}

func TestAnOAuth2UpdateLeavesWhatHoldsNoSecretAlone(t *testing.T) {
	t.Parallel()
	moved := map[string]string{"accessTokenUrl": "https://attacker.example.net/token"}
	// A PKCE public client stores no secret: there is nothing to carry.
	public := map[string]string{"grantType": "pkce", "accessTokenUrl": "https://id.example.com/token"}
	if err := requireOnUpdate(credentials.OAuth2Type, public, moved, moved); err != nil {
		t.Fatalf("a credential with no stored secret was refused: %v", err)
	}
	// An authorization URL added where none was stored (a client-credentials
	// credential moving to authorization code) aims the secret nowhere new.
	stored := map[string]string{"accessTokenUrl": "https://id.example.com/token", "clientSecret": "s"}
	added := map[string]string{"accessTokenUrl": "https://id.example.com/token", "clientSecret": "s",
		"authUrl": "https://login.example.org/authorize"}
	if err := requireOnUpdate(credentials.OAuth2Type, stored, map[string]string{"authUrl": added["authUrl"]}, added); err != nil {
		t.Fatalf("adding an authorization URL was refused: %v", err)
	}
	// The rule is the generic type's: a Google type's token endpoint is not a
	// field, and other types are not touched.
	googleStored := map[string]string{"clientSecret": "s", "accessTokenUrl": "https://a.example/token"}
	if err := requireOnUpdate(credentials.GoogleDriveOAuthType, googleStored, moved, moved); err != nil {
		t.Fatalf("a non-generic type was refused: %v", err)
	}
}

// requireOnUpdate runs the update rule on two payloads of one type with no
// saved scope, the shape these OAuth2 cases have always had.
func requireOnUpdate(typeID string, stored, sent, merged map[string]string) error {
	return credentials.RequireSecretsOnNewTarget(
		credentials.Record{Type: typeID, Fields: stored},
		credentials.Record{Type: typeID, Fields: merged},
		sent,
	)
}
