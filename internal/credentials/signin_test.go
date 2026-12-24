package credentials_test

import (
	"maps"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

func TestRenewedTokensKeepsWhatStillBelongsToTheCredential(t *testing.T) {
	t.Parallel()
	type fields = map[string]string
	answer := fields{"access_token": "new-access", "refresh_token": "new-refresh", "expiry": "later"}
	graph, wider := []string{"graph.microsoft.com"}, []string{"graph.microsoft.com", "evil.test"}
	machine := fields{"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": "https://id.example/token", "clientId": "a", "clientSecret": "1"}
	with := func(base fields, key, value string) fields {
		changed := maps.Clone(base)
		changed[key] = value
		return changed
	}
	for _, test := range []struct {
		name, typeID  string
		held, stored  fields
		before, after []string
		keep          bool
	}{
		{"untouched", credentials.MicrosoftOutlookOAuthType, fields{"refresh_token": "a"}, fields{"refresh_token": "a"}, graph, graph, true},
		{"another access token", credentials.GoogleDriveOAuthType, fields{"refresh_token": "a", "access_token": "1"}, fields{"refresh_token": "a", "access_token": "2"}, nil, nil, true},
		{"another refresh token", credentials.GoogleDriveOAuthType, fields{"refresh_token": "a"}, fields{"refresh_token": "b"}, nil, nil, false},
		{"no refresh token any more", credentials.MicrosoftOutlookOAuthType, fields{"refresh_token": "a"}, fields{"refresh_token": ""}, graph, graph, false},
		{"the same reference", credentials.GoogleDriveOAuthType, fields{"refresh_token": "ext://vault/a"}, fields{"refresh_token": "ext://vault/a"}, nil, nil, true},
		{"a reference in its place", credentials.GoogleDriveOAuthType, fields{"refresh_token": "a"}, fields{"refresh_token": "ext://vault/a"}, nil, nil, false},
		{"another secret", credentials.MicrosoftOutlookOAuthType, fields{"refresh_token": "a", "clientSecret": "1"}, fields{"refresh_token": "a", "clientSecret": "2"}, graph, graph, true},
		{"narrowed", credentials.MicrosoftOutlookOAuthType, fields{"refresh_token": "a"}, fields{"refresh_token": "a"}, wider, graph, true},
		{"widened", credentials.MicrosoftOutlookOAuthType, fields{"refresh_token": "a"}, fields{"refresh_token": "a"}, graph, wider, false},
		{"the same machine client", credentials.OAuth2Type, machine, machine, nil, nil, true},
		{"another machine client", credentials.OAuth2Type, machine, with(machine, "clientId", "b"), nil, nil, false},
		{"another machine secret", credentials.OAuth2Type, machine, with(machine, "clientSecret", "2"), nil, nil, false},
		{"another path on the server", credentials.OAuth2Type, machine, with(machine, "accessTokenUrl", "https://id.example/other"), nil, nil, false},
		{"another server", credentials.OAuth2Type, machine, with(machine, "accessTokenUrl", "https://evil.test/token"), nil, nil, false},
	} {
		keep, whole := credentials.RenewedTokens(
			credentials.Record{Type: test.typeID, Fields: test.held, AllowedDomains: test.before},
			credentials.Record{Type: test.typeID, Fields: test.stored, AllowedDomains: test.after}, answer)
		if whole != test.keep || test.keep != maps.Equal(keep, answer) || !test.keep && len(keep) > 0 {
			t.Errorf("%s: RenewedTokens() = %v, %v; want kept %v", test.name, keep, whole, test.keep)
		}
	}
}

// Each of Slack's two tokens is kept or dropped by its own refresh token.
func TestRenewedTokensJudgesSlackTokensOneByOne(t *testing.T) {
	t.Parallel()
	held := map[string]string{"refresh_token": "bot", "user_refresh_token": "user"}
	answer := map[string]string{
		"refresh_token": "bot-2", "access_token": "xoxb-2", "expiry": "later",
		"user_refresh_token": "user-2", "user_access_token": "xoxp-2", "user_expiry": "later",
	}
	for _, test := range []struct {
		name      string
		stored    map[string]string
		bot, user bool
	}{
		{"untouched", held, true, true},
		{"the user token cleared", map[string]string{"refresh_token": "bot", "user_refresh_token": ""}, true, false},
		{"the bot token replaced", map[string]string{"refresh_token": "other", "user_refresh_token": "user"}, false, true},
		{"connected again", map[string]string{"refresh_token": "other", "user_refresh_token": "another"}, false, false},
	} {
		keep, whole := credentials.RenewedTokens(credentials.Record{Type: credentials.SlackOAuthType, Fields: held},
			credentials.Record{Type: credentials.SlackOAuthType, Fields: test.stored}, answer)
		if whole != (test.bot && test.user) || (keep["access_token"] != "") != test.bot || (keep["refresh_token"] != "") != test.bot ||
			(keep["user_access_token"] != "") != test.user || (keep["user_refresh_token"] != "") != test.user {
			t.Errorf("%s: RenewedTokens() = %v, %v", test.name, keep, whole)
		}
	}
}

func TestConnectedTokensAreRefusedForAMovedCredential(t *testing.T) {
	t.Parallel()
	held := credentials.Record{Type: credentials.OAuth2Type, AllowedDomains: []string{"api.example.com"}, Fields: map[string]string{
		"authUrl": "https://id.example/authorize", "accessTokenUrl": "https://id.example/token", "clientId": "a", "clientSecret": "1", "refresh_token": "old",
	}}
	for _, test := range []struct {
		name   string
		change func(*credentials.Record)
		want   bool
	}{
		{"untouched", func(*credentials.Record) {}, true},
		{"refreshed meanwhile", func(record *credentials.Record) { record.Fields["refresh_token"] = "new" }, true},
		{"another client", func(record *credentials.Record) { record.Fields["clientId"] = "b" }, false},
		{"another token URL", func(record *credentials.Record) { record.Fields["accessTokenUrl"] = "https://evil.test/token" }, false},
		{"more hosts", func(record *credentials.Record) { record.AllowedDomains = []string{"api.example.com", "evil.test"} }, false},
		{"fewer hosts", func(record *credentials.Record) { record.AllowedDomains = []string{"v2.api.example.com"} }, false},
	} {
		stored := held
		stored.Fields = maps.Clone(held.Fields)
		test.change(&stored)
		if _, got := credentials.ConnectedTokens(held, stored, map[string]string{"access_token": "new"}); got != test.want {
			t.Errorf("%s: ConnectedTokens() = %v, want %v", test.name, got, test.want)
		}
	}
	microsoft := credentials.Record{Type: credentials.MicrosoftOutlookOAuthType, Fields: map[string]string{"clientId": "a", "tenantId": "one"}}
	other := microsoft
	other.Fields = map[string]string{"clientId": "a", "tenantId": "two"}
	if _, stored := credentials.ConnectedTokens(microsoft, other, nil); stored {
		t.Error("a sign-in at one Microsoft tenant may not be stored for another")
	}
}

// Two people connect one credential at once, and the second one's provider
// answers without a refresh token.
func TestConnectedTokensNeverSitBesideAnotherAccountsRefreshToken(t *testing.T) {
	t.Parallel()
	record := func(refresh, account string) credentials.Record {
		return credentials.Record{Type: credentials.GoogleDriveOAuthType, Fields: map[string]string{"refresh_token": refresh, "account": account}}
	}
	answer := map[string]string{"access_token": "a-2", "account": "a@example.test"}
	for _, test := range []struct {
		name    string
		stored  credentials.Record
		dropped bool
	}{
		{"untouched", record("a-1", "a@example.test"), false},
		{"refreshed since", record("a-rotated", "a@example.test"), false},
		{"another account since", record("b-1", "b@example.test"), true},
	} {
		keep, stored := credentials.ConnectedTokens(record("a-1", "a@example.test"), test.stored, answer)
		if refresh, set := keep["refresh_token"]; !stored || keep["access_token"] != "a-2" || set != test.dropped || refresh != "" {
			t.Errorf("%s: ConnectedTokens() = %v, %v; want the refresh token dropped %v", test.name, keep, stored, test.dropped)
		}
	}
}
