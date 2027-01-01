package endpointaddr_test

import (
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
)

func TestTheBaseIsTheHostForItsWorkspaceAndTheHandleForOthers(t *testing.T) {
	address := endpointaddr.New("https://API.example.com/", "default")
	if got := address.Base("default", "k7m2q9x4tr"); got != "https://api.example.com" {
		t.Errorf("Base(default) = %q, want the host", got)
	}
	if got := address.Base("other", "K7M2Q9X4TR"); got != "/endpoints/k7m2q9x4tr" {
		t.Errorf("Base(other) = %q, want the handle path", got)
	}
	if got := endpointaddr.New("", "default").Base("default", "abc"); got != "/endpoints/abc" {
		t.Errorf("Base with no host = %q, want the handle path", got)
	}
}

func TestAHostWithAPortKeepsItInTheBase(t *testing.T) {
	address := endpointaddr.New("http://api.localhost:8080", "default")
	if got := address.Base("default", "abc"); got != "http://api.localhost:8080" {
		t.Errorf("Base = %q", got)
	}
}

func TestServesMatchesTheRequestHostWhateverItsPortAndCase(t *testing.T) {
	address := endpointaddr.New("http://api.localhost:8080", "default")
	for host, want := range map[string]bool{
		"api.localhost:8080": true,
		"API.localhost":      true,
		"api.localhost.":     true,
		"localhost:8080":     false,
		"api.localhost.evil": false,
		"":                   false,
	} {
		request := httptest.NewRequest("GET", "/v1/products", nil)
		request.Host = host
		if got := address.Serves(request); got != want {
			t.Errorf("Serves(%q) = %v, want %v", host, got, want)
		}
	}
	request := httptest.NewRequest("GET", "/v1/products", nil)
	request.Host = "api.localhost"
	if endpointaddr.New("", "default").Serves(request) {
		t.Error("an instance with no API host serves none")
	}
}

func TestStagingAddresses(t *testing.T) {
	hosted := endpointaddr.New("https://api.example.com", "default")
	if got := hosted.StagingBase("default", "staging-abcdefgh22223333"); got != "https://api.example.com/endpoints/staging-abcdefgh22223333" {
		t.Errorf("on the API host: %q", got)
	}
	for _, address := range []endpointaddr.Address{hosted, {}} {
		if got := address.StagingBase("other", "STAGING-abcdefgh22223333"); got != "/endpoints/staging-abcdefgh22223333" {
			t.Errorf("on the instance: %q", got)
		}
	}
	for segment, want := range map[string]bool{
		"staging-abcdefgh22223333": true, "Staging-ABCDEFGH22223333": true,
		"staging-": false, "staging-abcdefgh2222333": false, "staging-abcdefgh222233334": false,
		"staging-abcdefgh2222333!": false, "staging-abcdefgh11112222": false, "abcdefgh22": false, "": false,
	} {
		if endpointaddr.IsStagingHandle(segment) != want {
			t.Errorf("IsStagingHandle(%q) = %v", segment, !want)
		}
	}
}
