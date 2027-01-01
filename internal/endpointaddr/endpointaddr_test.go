package endpointaddr_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
)

// hostStore is the workspace hosts as the store gives them.
type hostStore struct {
	hosts map[string]string
	err   error
}

func (store hostStore) EndpointHosts(context.Context) (map[string]string, error) {
	return store.hosts, store.err
}

func TestTheBaseIsTheHostForItsWorkspaceAndTheHandleForOthers(t *testing.T) {
	ctx := context.Background()
	address := endpointaddr.New("https://API.example.com/", "default")
	if got := address.Base(ctx, "default", "k7m2q9x4tr"); got != "https://api.example.com" {
		t.Errorf("Base(default) = %q, want the host", got)
	}
	if got := address.Base(ctx, "other", "K7M2Q9X4TR"); got != "/endpoints/k7m2q9x4tr" {
		t.Errorf("Base(other) = %q, want the handle path", got)
	}
	if got := endpointaddr.New("", "default").Base(ctx, "default", "abc"); got != "/endpoints/abc" {
		t.Errorf("Base with no host = %q, want the handle path", got)
	}
}

func TestAHostWithAPortKeepsItInTheBase(t *testing.T) {
	address := endpointaddr.New("http://api.localhost:8080", "default")
	if got := address.Base(context.Background(), "default", "abc"); got != "http://api.localhost:8080" {
		t.Errorf("Base = %q", got)
	}
}

// A workspace's own host comes before the API host, and is reached with the
// API host's scheme and port, else the instance's.
func TestAWorkspaceHostIsItsBase(t *testing.T) {
	ctx := context.Background()
	hosts := endpointaddr.NewHosts(hostStore{hosts: map[string]string{"api.acme.localhost": "acme", "api.home.localhost": "default"}}, nil)
	address := endpointaddr.New("http://api.localhost:8080", "default").WithHosts(hosts, "http://localhost:8080")
	for tenant, want := range map[string]string{
		"acme":    "http://api.acme.localhost:8080",
		"default": "http://api.home.localhost:8080",
		"other":   "/endpoints/abc",
	} {
		if got := address.Base(ctx, tenant, "abc"); got != want {
			t.Errorf("Base(%s) = %q, want %q", tenant, got, want)
		}
	}
	noAPIHost := endpointaddr.New("", "default").WithHosts(hosts, "https://flows.example.com")
	if got := noAPIHost.Base(ctx, "acme", "abc"); got != "https://api.acme.localhost" {
		t.Errorf("Base with only the instance = %q, want its scheme and no port", got)
	}
	failing := endpointaddr.New("https://api.example.com", "default").
		WithHosts(endpointaddr.NewHosts(hostStore{err: errors.New("down")}, nil), "")
	if got := failing.Base(ctx, "default", "abc"); got != "https://api.example.com" {
		t.Errorf("Base with hosts unreadable = %q, want the API host, which answers too", got)
	}
}

func TestTenantIsTheWorkspaceARequestsHostServes(t *testing.T) {
	hosts := endpointaddr.NewHosts(hostStore{hosts: map[string]string{"api.acme.com": "acme"}}, nil)
	address := endpointaddr.New("http://api.localhost:8080", "default").WithHosts(hosts, "https://flows.example.com")
	for host, want := range map[string]string{
		"api.localhost:8080": "default",
		"API.localhost":      "default",
		"api.localhost.":     "default",
		"api.acme.com":       "acme",
		"API.ACME.COM:443":   "acme",
		"localhost:8080":     "",
		"flows.example.com":  "",
		"api.localhost.evil": "",
		"":                   "",
	} {
		request := httptest.NewRequest("GET", "/v1/products", nil)
		request.Host = host
		got, served, err := address.Tenant(request)
		if err != nil || got != want || served != (want != "") {
			t.Errorf("Tenant(%q) = %q, %v, %v; want %q", host, got, served, err, want)
		}
	}
	request := httptest.NewRequest("GET", "/v1/products", nil)
	request.Host = "api.localhost"
	if _, served, _ := endpointaddr.New("", "default").Tenant(request); served {
		t.Error("an instance with no API host serves none")
	}
	failing := endpointaddr.New("", "default").WithHosts(endpointaddr.NewHosts(hostStore{err: errors.New("down")}, nil), "https://flows.example.com")
	request.Host = "api.acme.com"
	if _, _, err := failing.Tenant(request); err == nil {
		t.Error("hosts that cannot be read are an error, not a host that serves nothing")
	}
	request.Host = "flows.example.com"
	if _, served, err := failing.Tenant(request); served || err != nil {
		t.Errorf("the instance's own host is not looked up: %v, %v", served, err)
	}
}

func TestReservedIsTheInstanceAndItsAPIHost(t *testing.T) {
	address := endpointaddr.New("https://api.example.com", "default").WithHosts(nil, "https://flows.example.com")
	for host, want := range map[string]bool{"api.example.com": true, "flows.example.com": true, "api.acme.com": false} {
		if got := address.Reserved(host); got != want {
			t.Errorf("Reserved(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestCheckHostTakesOnlyAHostName(t *testing.T) {
	for raw, want := range map[string]string{
		"api.acme.com":   "api.acme.com",
		" API.Acme.COM.": "api.acme.com",
		"acme.localhost": "acme.localhost",
		"a-b.example.io": "a-b.example.io",
	} {
		if got, err := endpointaddr.CheckHost(raw); err != nil || got != want {
			t.Errorf("CheckHost(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"", "localhost", "acme", "https://api.acme.com", "api.acme.com:8080", "api.acme.com/v1",
		"127.0.0.1", "::1", "-api.acme.com", "api..acme.com", "api_acme.com", "*.acme.com",
	} {
		if got, err := endpointaddr.CheckHost(raw); err == nil {
			t.Errorf("CheckHost(%q) = %q, want it refused", raw, got)
		}
	}
}

func TestStagingAddresses(t *testing.T) {
	hosted := endpointaddr.New("https://api.example.com", "default")
	if got := hosted.StagingBase(t.Context(), "default", "staging-abcdefgh22223333"); got != "https://api.example.com/endpoints/staging-abcdefgh22223333" {
		t.Errorf("on the API host: %q", got)
	}
	named := hosted.WithHosts(endpointaddr.NewHosts(hostStore{hosts: map[string]string{"api.acme.com": "acme"}}, nil), "https://flows.example.com")
	if got := named.StagingBase(t.Context(), "acme", "staging-abcdefgh22223333"); got != "https://api.acme.com/endpoints/staging-abcdefgh22223333" {
		t.Errorf("on the workspace's own host: %q", got)
	}
	for _, address := range []endpointaddr.Address{hosted, named, {}} {
		if got := address.StagingBase(t.Context(), "other", "STAGING-abcdefgh22223333"); got != "/endpoints/staging-abcdefgh22223333" {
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
