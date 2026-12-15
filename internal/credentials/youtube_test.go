package credentials_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// The YouTube type carries n8n's ID byte for byte, so both an imported YouTube
// node and an HTTP Request node that names it as a predefined credential land
// on it, and it is a Google type: Connect and the token refresh apply.
func TestTheYouTubeCredentialTypeIsN8NsOwnGoogleType(t *testing.T) {
	t.Parallel()

	if credentials.YouTubeOAuthType != "youTubeOAuth2Api" {
		t.Fatalf("YouTubeOAuthType = %q", credentials.YouTubeOAuthType)
	}
	definition, found := credentials.Default().Get(credentials.YouTubeOAuthType)
	if !found {
		t.Fatal("youTubeOAuth2Api is not registered")
	}
	if !credentials.IsGoogleOAuth(credentials.YouTubeOAuthType) {
		t.Error("IsGoogleOAuth(youTubeOAuth2Api) = false, so Connect and the token refresh would skip it")
	}
	for _, secret := range []string{"clientSecret", "access_token", "refresh_token"} {
		if !slices.Contains(definition.Secrets, secret) {
			t.Errorf("%s is not sealed as a secret", secret)
		}
	}
	record := credentials.Record{Type: credentials.YouTubeOAuthType}
	for _, host := range []string{"www.googleapis.com", "youtube.googleapis.com"} {
		if !record.AllowsHost(host) {
			t.Errorf("AllowsHost(%q) = false, want the Google API hosts allowed by default", host)
		}
	}
	for _, host := range []string{"youtube.com", "attacker.test", "googleapis.com.attacker.test"} {
		if record.AllowsHost(host) {
			t.Errorf("AllowsHost(%q) = true", host)
		}
	}
}

// Every call the YouTube node makes is answered under the default scope, and
// the Test button probes the signed-in account's own channel.
func TestEveryCallTheYouTubeNodeMakesIsCoveredByItsDefaultScope(t *testing.T) {
	t.Parallel()

	const prefix = "https://www.googleapis.com/auth/"
	granted := strings.Fields(credentials.GoogleDefaultScope(credentials.YouTubeOAuthType))
	if want := []string{prefix + "youtube", prefix + "youtube.force-ssl"}; !reflect.DeepEqual(granted, want) {
		t.Fatalf("default scope = %q, want %q", granted, want)
	}
	// The scopes Google's reference accepts for each method the node calls.
	read := []string{"youtube", "youtube.force-ssl", "youtube.readonly", "youtubepartner"}
	write := []string{"youtube", "youtube.force-ssl", "youtubepartner"}
	for call, accepted := range map[string][]string{
		"channels.list": read, "videos.list": read, "search.list": read, "playlists.list": read,
		"playlistItems.list": read, "videoCategories.list": read,
		"videos.update": write, "videos.delete": write, "videos.rate": write,
		"videos.insert":    {"youtube", "youtube.force-ssl", "youtube.upload", "youtubepartner"},
		"playlists.insert": write, "playlists.update": write, "playlists.delete": write,
		"playlistItems.insert": write, "playlistItems.delete": write,
		// What an n8n HTTP Request node signed with this type commonly calls.
		"captions.download":   {"youtube.force-ssl", "youtubepartner"},
		"commentThreads.list": {"youtube.force-ssl"},
	} {
		covered := slices.ContainsFunc(granted, func(scope string) bool {
			return slices.ContainsFunc(accepted, func(name string) bool { return prefix+name == scope })
		})
		if !covered {
			t.Errorf("%s needs one of %q, and the default scope is %q", call, accepted, granted)
		}
	}

	definition, found := credentials.Default().Get(credentials.YouTubeOAuthType)
	if !found || definition.Test == nil {
		t.Fatal("youTubeOAuth2Api has no test probe")
	}
	probe, err := url.Parse(definition.Test.URL)
	if err != nil || probe.Host != "www.googleapis.com" || probe.Path != "/youtube/v3/channels" || probe.Query().Get("mine") != "true" {
		t.Errorf("probe = %q, want the signed-in account's own channel", definition.Test.URL)
	}
}

// Connect records no account label for a YouTube credential: no call the
// type's scopes answer names an address, and a channel ID is not one.
func TestAYouTubeCredentialIsNotNamedByAnythingItReads(t *testing.T) {
	t.Parallel()

	calls := 0
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"id":"UCchannel","emailAddress":""}`))
	}))
	t.Cleanup(identity.Close)
	if account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.YouTubeOAuthType, identity.URL, "ya29.token"); err == nil || account != "" {
		t.Errorf("FetchGoogleAccount(youtube) = %q, %v; want no account", account, err)
	}
	if account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.YouTubeOAuthType, "", "ya29.token"); err == nil || account != "" {
		t.Errorf("FetchGoogleAccount(youtube) with no stub = %q, %v; want no identity call", account, err)
	}
	if calls != 1 {
		t.Errorf("identity calls = %d, want only the stubbed one", calls)
	}
}
