package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// A Sheets credential saved without a scope used to fall through the
// Gmail-or-else-Drive branch and ask Google for Drive access. Connect now asks
// for the scope its own type declares: the least the node needs.
func TestConnectAsksForTheSheetsScopeWhenTheCredentialSavedNone(t *testing.T) {
	for _, test := range []struct {
		typeID string
		want   string
	}{
		{credentials.GoogleSheetsOAuthType, "https://www.googleapis.com/auth/spreadsheets https://www.googleapis.com/auth/drive.metadata.readonly"},
		{credentials.GoogleSheetsTriggerOAuthType, "https://www.googleapis.com/auth/spreadsheets.readonly https://www.googleapis.com/auth/drive.metadata.readonly"},
		{credentials.GoogleDriveOAuthType, "https://www.googleapis.com/auth/drive"},
		{credentials.GmailOAuthType, "https://www.googleapis.com/auth/gmail.modify"},
		{credentials.GoogleCalendarOAuthType, "https://www.googleapis.com/auth/calendar"},
	} {
		t.Run(test.typeID, func(t *testing.T) {
			fake := newFakeGoogle(t)
			handler, _ := oauthAPI(t, "https://app.test", fake)
			created := storeCredential(t, handler, "Google", test.typeID, map[string]string{
				"clientId": "tenant-cid", "clientSecret": "tenant-csec",
			})
			start := startConnect(t, handler, fake, created.ID)
			if got := start.authorize.Query().Get("scope"); got != test.want {
				t.Errorf("scope = %q, want %q", got, test.want)
			}
		})
	}
}

// A scope the credential saved still wins over the type's default.
func TestConnectKeepsAScopeTheCredentialSaved(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Sheets", credentials.GoogleSheetsOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
		"scope": "https://www.googleapis.com/auth/spreadsheets.readonly",
	})
	start := startConnect(t, handler, fake, created.ID)
	if got := start.authorize.Query().Get("scope"); got != "https://www.googleapis.com/auth/spreadsheets.readonly" {
		t.Errorf("scope = %q, want the saved read-only scope", got)
	}
}

// A Calendar credential goes through the whole Connect flow like the other
// Google types: it is stored with the Google hosts, sent to Google with the
// calendar scope, and comes back connected as the account that signed in.
func TestACalendarCredentialConnectsThroughGoogle(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)
	created := storeCredential(t, handler, "Calendar", credentials.GoogleCalendarOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	if !slices.Equal(created.AllowedDomains, credentials.GoogleDefaultDomains) {
		t.Errorf("allowedDomains = %v, want the Google defaults", created.AllowedDomains)
	}
	start := startConnect(t, handler, fake, created.ID)
	if got := start.authorize.Query().Get("access_type"); got != "offline" {
		t.Errorf("access_type = %q, want a refresh token asked for", got)
	}
	if !connected(finishConnect(t, handler, start.state(), start.cookies)) {
		t.Fatal("the callback did not report the credential connected")
	}
	if tokens := storedGoogleTokens(t, store, created.ID); tokens["access_token"] != "ya29.secret" || tokens["refresh_token"] != "1//refresh" {
		t.Errorf("stored tokens = %v, want the exchanged pair", tokens)
	}
	listed := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if listed.Connected == nil || !*listed.Connected || listed.ConnectedAs != "ada@example.test" {
		t.Errorf("connected = %v as %q, want connected as the account that signed in", listed.Connected, listed.ConnectedAs)
	}
}
