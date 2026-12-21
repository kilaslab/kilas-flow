package api_test

import (
	"net/http"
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
		{credentials.GoogleSheetsOAuthType, "https://www.googleapis.com/auth/spreadsheets https://www.googleapis.com/auth/drive.metadata.readonly https://www.googleapis.com/auth/drive.file"},
		{credentials.GoogleSheetsTriggerOAuthType, "https://www.googleapis.com/auth/spreadsheets.readonly https://www.googleapis.com/auth/drive.metadata.readonly"},
		{credentials.GoogleDriveOAuthType, "https://www.googleapis.com/auth/drive"},
		{credentials.GmailOAuthType, "https://www.googleapis.com/auth/gmail.modify"},
		{credentials.GoogleCalendarOAuthType, "https://www.googleapis.com/auth/calendar"},
		{credentials.GoogleDocsOAuthType, "https://www.googleapis.com/auth/documents https://www.googleapis.com/auth/drive.file"},
		{credentials.YouTubeOAuthType, "https://www.googleapis.com/auth/youtube"},
		{credentials.GoogleTasksOAuthType, "https://www.googleapis.com/auth/tasks"},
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

// n8n's generic Google type asks Google for exactly the scopes its owner
// typed, the Google Ads type for adwords, and a generic credential with no
// scope is refused when it is saved rather than at Google's consent screen.
func TestConnectAsksTheGenericAndAdsGoogleTypesForTheirScopes(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, _ := oauthAPI(t, "https://app.test", fake)

	generic := storeCredential(t, handler, "Search Console", credentials.GoogleOAuth2Type, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
		"scope": "https://www.googleapis.com/auth/webmasters.readonly",
	})
	if got := startConnect(t, handler, fake, generic.ID).authorize.Query().Get("scope"); got != "https://www.googleapis.com/auth/webmasters.readonly" {
		t.Errorf("generic scope = %q, want exactly the saved scope", got)
	}

	ads := storeCredential(t, handler, "Ads", credentials.GoogleAdsOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec", "developerToken": "dev-1",
	})
	if got := startConnect(t, handler, fake, ads.ID).authorize.Query().Get("scope"); got != "https://www.googleapis.com/auth/adwords" {
		t.Errorf("ads scope = %q, want adwords", got)
	}

	for _, scope := range []string{"", "   "} {
		requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
			"name": "No scope", "type": credentials.GoogleOAuth2Type,
			"fields": map[string]string{"clientId": "tenant-cid", "clientSecret": "tenant-csec", "scope": scope},
		}, http.StatusUnprocessableEntity)
	}
}
