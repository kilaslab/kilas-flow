package nodes

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Signing in with a service account, for every Google node but Sheets, which
// has its own (google_sheets_exec.go): which nodes offer it, the scope each
// call is signed for, and what an account that acts as itself cannot do.

// The Authentication values are n8n's own.
const (
	GoogleAuthOAuth2         = SheetsAuthOAuth2
	GoogleAuthServiceAccount = SheetsAuthServiceAccount
)

// googleServiceAccountNodes are the OAuth types whose nodes also take a service
// account. YouTube and Analytics are not among them: YouTube has none.
var googleServiceAccountNodes = map[string]bool{
	GoogleDriveCredentialType: true, GoogleCalendarCredentialType: true, GoogleDocsCredentialType: true,
	GoogleTasksCredentialType: true, GmailCredentialType: true,
}

// googleCredentials are the credentials of a node that signs in with OAuth2 or
// a service account. Until 0.2.0 these nodes knew OAuth2 alone and read past an
// imported "authentication": "serviceAccount", so an OAuth credential attached
// by itself still meets the other choice; see googleAuthFor.
func googleCredentials(oauthType string) []node.CredentialRequirement {
	requirements := sheetsCredentials(oauthType, GoogleAuthOAuth2)
	requirements[1].StandIn = oauthType
	return requirements
}

// googleAuthentication is the Authentication picker. How says what a service
// account needs at this service.
func googleAuthentication(how string) node.PropertyDefinition {
	property := sheetsAuthentication(GoogleAuthOAuth2)
	property.Description = how
	return property
}

const (
	googleAuthOnFiles = "OAuth2 acts as the Google account you connect. A service account acts as itself, on the files and folders shared with its address. " +
		"It has no storage of its own, so put new files in a folder of a shared drive."
	googleAuthOnCalendars = "OAuth2 acts as the Google account you connect. A service account acts as itself, on the calendars shared with its address. " +
		"Give such a calendar by its ID."
	googleAuthAsUser = "OAuth2 acts as the Google account you connect. A service account has to act as a Workspace user here: " +
		"fill in Impersonate a user in its credential."
)

// googleToolStructuralKeys: who a tool acts as is the author's, never the
// model's.
var googleToolStructuralKeys = []string{"authentication"}

// googleAuthFor is how a step's call to rawURL is signed: its OAuth credential,
// or the service account its Authentication names, with a token for the scope
// the call needs.
func googleAuthFor(ir workflow.IRNode, oauthType, method, rawURL string) googleAuth {
	oauth := googleAuth{credentialType: oauthType}
	if !googleServiceAccountNodes[oauthType] || strings.TrimSpace(textValue(ir.Parameters["authentication"], "")) != GoogleAuthServiceAccount {
		return oauth
	}
	attached := func(credentialType string) bool { return strings.TrimSpace(ir.Credentials[credentialType]) != "" }
	if !attached(credentials.GoogleServiceAccountType) && attached(oauthType) {
		return oauth
	}
	api := googleAPIOf(rawURL)
	scope := api.scopeOf(oauthType, method, rawURL)
	if scope == credentials.GoogleDriveFileScope {
		// drive.file does not reach a folder that a person shared, and a
		// service account can make a document nowhere else.
		scope = credentials.GoogleDriveScope
	}
	return googleAuth{credentialType: credentials.GoogleServiceAccountType, scope: scope}
}

// googleAPI is one of Google's APIs, as its errors name it.
type googleAPI struct {
	name string // "Google Drive"
	// api is the name it is switched on under in a Cloud project.
	api   string
	scope string
	// asUser says why a service account cannot act as itself there.
	asUser string
}

// googleAPIOf is the API an address belongs to.
func googleAPIOf(rawURL string) googleAPI {
	under := func(roots ...string) bool {
		for _, root := range roots {
			if strings.HasPrefix(rawURL, root+"/") {
				return true
			}
		}
		return false
	}
	switch {
	case under(driveAPIRoot, driveUploadAPIRoot):
		return googleAPI{name: "Google Drive", api: "Google Drive API", scope: credentials.GoogleDriveScope}
	case under(sheetsAPIRoot):
		return googleAPI{name: "Google Sheets", api: "Google Sheets API", scope: credentials.GoogleSheetsScope}
	case under(calendarAPIRoot):
		return googleAPI{name: "Google Calendar", api: "Google Calendar API", scope: credentials.GoogleCalendarScope}
	case under(docsAPIRoot):
		return googleAPI{name: "Google Docs", api: "Google Docs API", scope: credentials.GoogleDocsScope}
	case under(gmailAPIRoot):
		return googleAPI{name: "Gmail", api: "Gmail API", scope: credentials.GmailModifyScope, asUser: "a service account has no mailbox"}
	case under(tasksAPIRoot):
		return googleAPI{name: "Google Tasks", api: "Google Tasks API", scope: credentials.GoogleTasksScope, asUser: "a service account has no task lists that a person sees"}
	case under(youTubeAPIRoot, youTubeUploadAPIRoot):
		return googleAPI{name: "YouTube", api: "YouTube Data API v3", scope: credentials.GoogleYouTubeScope}
	case under(analyticsAPIRoot):
		return googleAPI{name: "Google Analytics", api: "Google Analytics Data API", scope: credentials.GoogleAnalyticsReadonlyScope}
	}
	return googleAPI{name: "Google", api: "the API this step calls"}
}

// scopeOf is the scope one call needs from a credential of oauthType.
func (api googleAPI) scopeOf(oauthType, method, rawURL string) string {
	switch {
	case api.scope == credentials.GoogleDriveScope && oauthType != GoogleDriveCredentialType:
		// Sheets and Docs reach Drive for the files they made or opened.
		return credentials.GoogleDriveFileScope
	case api.scope == credentials.GoogleSheetsScope && oauthType == GoogleSheetsTriggerCredentialType:
		return credentials.GoogleSheetsReadonlyScope
	case api.scope == credentials.GmailModifyScope && method == http.MethodDelete &&
		(strings.Contains(rawURL, "/messages/") || strings.Contains(rawURL, "/threads/")):
		return credentials.GmailDeleteScope
	}
	return api.scope
}

// serviceAccountOf reads the service account attached to a node. It answers the
// credential too, whose fields hold the key.
func (google *GoogleClient) serviceAccountOf(ctx context.Context, request engine.Request, ir workflow.IRNode) (googleerr.Account, engine.Credential, error) {
	resolved, found, err := request.ResolveAttachedCredential(ctx, ir, credentials.GoogleServiceAccountType)
	if err != nil {
		return googleerr.Account{}, engine.Credential{}, err
	}
	if !found {
		return googleerr.Account{}, engine.Credential{}, triggerproblem.As(triggerproblem.CredentialMissing,
			fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, credentials.GoogleServiceAccountType))
	}
	key, err := credentials.ParseServiceAccount(resolved.Fields)
	if err != nil {
		return googleerr.Account{}, engine.Credential{}, triggerproblem.As(triggerproblem.CredentialUnusable, fmt.Errorf("node %q: %w", ir.Name, err))
	}
	return googleerr.Account{Email: key.Email(), Subject: key.Subject()}, resolved, nil
}

// refusePrimaryCalendar stops a service account that acts as itself from
// working on "primary": that is a calendar of its own, which nobody sees, so an
// event there would be lost without an error.
func (google *GoogleClient) refusePrimaryCalendar(ctx context.Context, request engine.Request, ir workflow.IRNode, calendarID string) error {
	if calendarID != "primary" ||
		googleAuthFor(ir, GoogleCalendarCredentialType, http.MethodGet, eventsURL(calendarID)).credentialType != credentials.GoogleServiceAccountType {
		return nil
	}
	account, _, err := google.serviceAccountOf(ctx, request, ir)
	if err != nil || account.Subject != "" {
		return err
	}
	return fmt.Errorf("node %q: primary is the service account's own calendar, which nobody sees. Share a calendar with %s and give its ID here; "+
		"a personal calendar's ID is its owner's email address", ir.Name, account.Email)
}
