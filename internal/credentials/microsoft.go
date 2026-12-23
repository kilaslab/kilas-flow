package credentials

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
)

// MicrosoftOutlookOAuthType is n8n's credential type ID for its Outlook node,
// byte for byte, so an imported workflow asks for a credential of the name it
// was authored against. It signs in through the Microsoft identity platform
// (v2.0 endpoints) with the same Connect popup, PKCE and state binding the
// Google types use; only the endpoints, the tenant and the scope differ.
const MicrosoftOutlookOAuthType = "microsoftOutlookOAuth2Api"

// MicrosoftExcelOAuthType is n8n's credential type ID for its Microsoft Excel
// node. It signs in exactly as the Outlook type does, and asks for the
// signed-in account's files instead of its mail.
const MicrosoftExcelOAuthType = "microsoftExcelOAuth2Api"

// microsoftLoginHost is the Microsoft identity platform's sign-in host. The
// tenant is a path segment under it, never a host, so no field can move the
// authorization code or the client secret elsewhere.
const microsoftLoginHost = "https://login.microsoftonline.com"

// MicrosoftDefaultScope is what Connect asks for when the credential names no
// scope: reading and changing mail, sending it, and offline_access, without
// which Microsoft issues no refresh token.
const MicrosoftDefaultScope = "openid offline_access User.Read Mail.ReadWrite Mail.Send"

// MicrosoftExcelDefaultScope is what Connect asks for on an Excel credential
// that names no scope: reading and changing the signed-in account's files,
// which is how Microsoft Graph reaches a workbook, User.Read so Connect can
// name the account, and offline_access for the refresh token.
const MicrosoftExcelDefaultScope = "openid offline_access User.Read Files.ReadWrite"

// MicrosoftDefaultDomains holds the token to Microsoft Graph when the author
// saved no allowlist. The sign-in host is not on it: the code exchange and the
// refresh are sent to the tenant's token endpoint by Connect and the refresh
// itself, never through the credential's allowlist, and nothing else of the
// credential's has any business there.
var MicrosoftDefaultDomains = []string{"graph.microsoft.com"}

// microsoftIdentityURL names the signed-in account under User.Read, which the
// default scope asks for.
const microsoftIdentityURL = "https://graph.microsoft.com/v1.0/me?$select=mail,userPrincipalName"

// microsoftOfflineScope is the scope without which Microsoft issues no
// refresh token. Microsoft leaves it out of the scope a token answer names,
// so the scope a credential records is the one it asked for.
const microsoftOfflineScope = "offline_access"

// microsoftTenantPattern is a tenant as the v2.0 endpoints take it: common,
// organizations, consumers, a directory GUID, or a verified domain name.
var microsoftTenantPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

// microsoftOAuthProperties are the fields every Microsoft type keeps: the
// app registration, the tenant, what Connect writes, and the scope, which
// starts as the type's default.
func microsoftOAuthProperties(defaultScope string) []property.PropertyDefinition {
	return []property.PropertyDefinition{
		{Key: "clientId", Label: "Client ID", Kind: property.KindString, Required: true,
			Description: "The Application (client) ID of your Microsoft Entra app registration."},
		{Key: "clientSecret", Label: "Client secret", Kind: property.KindString, Required: true,
			TypeOptions: &property.TypeOptions{Password: true},
			Description: "A client secret's value from the app registration's Certificates & secrets page."},
		{Key: "tenantId", Label: "Tenant", Kind: property.KindString, Default: "common",
			Description: "common for work and personal accounts, organizations, consumers, or your directory's ID or domain."},
		{Key: "access_token", Label: "Access token", Kind: property.KindString,
			TypeOptions: &property.TypeOptions{Password: true},
			Description: "Filled by Connect. Do not paste tokens."},
		{Key: "refresh_token", Label: "Refresh token", Kind: property.KindString,
			TypeOptions: &property.TypeOptions{Password: true}},
		{Key: "expiry", Label: "Token expiry", Kind: property.KindString,
			Description: "RFC3339 timestamp written by Connect."},
		{Key: "scope", Label: "Scope", Kind: property.KindString, Default: defaultScope},
	}
}

// microsoftAccountProperty is the field Connect names the signed-in account in.
func microsoftAccountProperty() property.PropertyDefinition {
	return property.PropertyDefinition{Key: GoogleAccountField, Label: "Connected account", Kind: property.KindString,
		Description: "Written by Connect; a value sent by a client is ignored."}
}

func microsoftOutlookOAuthType() Type {
	properties := append(microsoftOAuthProperties(MicrosoftDefaultScope),
		property.PropertyDefinition{Key: "useShared", Label: "Use shared mailbox", Kind: property.KindBoolean, Default: false,
			Description: "Read and send the mail of a mailbox shared with the signed-in account instead of its own. Needs the Mail.ReadWrite.Shared and Mail.Send.Shared scopes."},
		property.PropertyDefinition{Key: "userPrincipalName", Label: "Shared mailbox", Kind: property.KindString,
			Description: "The shared mailbox's address or object ID, when Use shared mailbox is on."},
		microsoftAccountProperty(),
	)
	return Type{
		ID: MicrosoftOutlookOAuthType, DisplayName: "Microsoft Outlook OAuth2",
		Description: "Connects to an Outlook or Microsoft 365 mailbox through Microsoft Graph. " +
			"Register an app in Microsoft Entra ID with this instance's redirect URL and a client secret.",
		Properties:     properties,
		Secrets:        []string{"clientSecret", "access_token", "refresh_token"},
		Authenticate:   &Authentication{Placement: PlacementBearer, Value: "{{ access_token }}"},
		Test:           &TestRequest{URL: "https://graph.microsoft.com/v1.0/me?$select=id"},
		DefaultDomains: MicrosoftDefaultDomains,
	}
}

func microsoftExcelOAuthType() Type {
	return Type{
		ID: MicrosoftExcelOAuthType, DisplayName: "Microsoft Excel OAuth2",
		Description: "Connects to the Excel workbooks in a OneDrive or Microsoft 365 account through Microsoft Graph. " +
			"Register an app in Microsoft Entra ID with this instance's redirect URL and a client secret.",
		Properties:     append(microsoftOAuthProperties(MicrosoftExcelDefaultScope), microsoftAccountProperty()),
		Secrets:        []string{"clientSecret", "access_token", "refresh_token"},
		Authenticate:   &Authentication{Placement: PlacementBearer, Value: "{{ access_token }}"},
		Test:           &TestRequest{URL: "https://graph.microsoft.com/v1.0/me/drive?$select=id"},
		DefaultDomains: MicrosoftDefaultDomains,
	}
}

// IsMicrosoftOAuth reports whether a stored credential type signs in through
// the Microsoft identity platform.
func IsMicrosoftOAuth(typeID string) bool {
	return typeID == MicrosoftOutlookOAuthType || typeID == MicrosoftExcelOAuthType
}

// IsConnectOAuth reports whether a credential type is one of the
// provider-fixed types connected with the Connect popup: a Google type, a
// Microsoft one, Reddit's, Slack's or Supabase's. The generic OAuth2 type also uses the popup (see
// UsesConnect) but names its own endpoints.
func IsConnectOAuth(typeID string) bool {
	return IsGoogleOAuth(typeID) || IsMicrosoftOAuth(typeID) || IsRedditOAuth(typeID) || IsSlackOAuth(typeID) || IsSupabaseOAuth(typeID)
}

// MicrosoftTenant is the credential's tenant, common when none is set, or an
// error naming why the value cannot be one.
func MicrosoftTenant(fields map[string]string) (string, bool) {
	tenant := strings.TrimSpace(fields["tenantId"])
	if tenant == "" {
		return "common", true
	}
	if !microsoftTenantPattern.MatchString(tenant) || strings.Contains(tenant, "..") {
		return "", false
	}
	return tenant, true
}

// MicrosoftTokenURL is the v2.0 token endpoint of a tenant.
func MicrosoftTokenURL(tenant string) string {
	return microsoftLoginHost + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"
}

// MicrosoftAuthorizeURL builds the consent URL. As with Google, the PKCE
// challenge makes a code lifted from the redirect useless without the
// verifier only this server can derive.
func MicrosoftAuthorizeURL(tenant, clientID, redirectURI, scope, state, codeChallenge string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("redirect_uri", redirectURI)
	values.Set("response_type", "code")
	values.Set("response_mode", "query")
	values.Set("prompt", "select_account")
	values.Set("scope", scope)
	values.Set("state", state)
	values.Set("code_challenge", codeChallenge)
	values.Set("code_challenge_method", "S256")
	return microsoftLoginHost + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/authorize?" + values.Encode()
}

// ConnectScope is the scope Connect asks for: the credential's own, or its
// type's default when it names none. A Microsoft credential always asks for
// offline_access besides, since without it there is no refresh token and the
// connection ends with its first access token.
func ConnectScope(typeID string, fields map[string]string) string {
	scope := strings.TrimSpace(fields["scope"])
	if scope == "" {
		scope = ConnectDefaultScope(typeID)
	}
	if IsMicrosoftOAuth(typeID) {
		for _, entry := range strings.Fields(scope) {
			if strings.EqualFold(entry, microsoftOfflineScope) {
				return scope
			}
		}
		scope = strings.TrimSpace(scope + " " + microsoftOfflineScope)
	}
	return scope
}

// ConnectDefaultScope is the scope Connect asks for when a credential was
// saved with none, for any provider. Slack's is its bot scope; its user scope
// is SlackUserScope. Supabase has none: its OAuth app carries the permissions.
func ConnectDefaultScope(typeID string) string {
	switch typeID {
	case SlackOAuthType:
		return SlackDefaultScope
	case MicrosoftOutlookOAuthType:
		return MicrosoftDefaultScope
	case MicrosoftExcelOAuthType:
		return MicrosoftExcelDefaultScope
	case RedditOAuthType:
		return RedditDefaultScope
	}
	return GoogleDefaultScope(typeID)
}
