package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// hostStore is the workspace hosts as the store gives them.
type hostStore struct {
	hosts map[string]string
	err   error
}

func (store hostStore) EndpointHosts(context.Context) ([]repository.EndpointHost, error) {
	now, held := time.Now(), []repository.EndpointHost{}
	for host, tenant := range store.hosts {
		held = append(held, repository.EndpointHost{Host: host, TenantID: tenant, ProvenAt: &now})
	}
	return held, store.err
}

// Every path on an API host, the instance's or a workspace's own, /api and the
// dashboard's included, reaches the endpoint router; every other host reaches
// the instance. No existing server test builds Deps with an API host, so this
// checks the middleware on its own.
func TestTheAPIHostReachesOnlyTheEndpoints(t *testing.T) {
	endpoints := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	instance := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	hosts := endpointaddr.NewHosts(hostStore{hosts: map[string]string{"api.acme.localhost": "acme"}}, "default", nil)
	handler := apiHost(endpointaddr.New("http://api.localhost:8080", "default").WithHosts(hosts, ""), endpoints)(instance)

	for _, host := range []string{"api.localhost:8080", "api.acme.localhost:8080"} {
		for _, target := range []string{"/v1/products", "/api/v1/workflows", "/app/workflows", "/docs", "/"} {
			request := httptest.NewRequest(http.MethodGet, target, nil)
			request.Host = host
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusTeapot {
				t.Errorf("API host %s%s = %d, want the endpoint router", host, target, response.Code)
			}
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workflows", nil)
	request.Host = "localhost:8080"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("instance host = %d, want the instance", response.Code)
	}

	// Hosts that cannot be read are not let through to /api.
	failing := endpointaddr.New("", "default").WithHosts(endpointaddr.NewHosts(hostStore{err: errors.New("down")}, "default", nil), "")
	request = httptest.NewRequest(http.MethodGet, "/api/v1/workflows", nil)
	request.Host = "api.acme.localhost"
	response = httptest.NewRecorder()
	apiHost(failing, endpoints)(instance).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("unreadable hosts = %d, want 503", response.Code)
	}
	// A probe asks by a pod's address or by a name, and a database that is
	// away is no reason to restart a server.
	probe := func(address endpointaddr.Address, host, target string, want int) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.Host = host
		response := httptest.NewRecorder()
		apiHost(address, endpoints)(instance).ServeHTTP(response, request)
		if response.Code != want {
			t.Errorf("%s%s = %d, want %d", host, target, response.Code, want)
		}
	}
	for _, target := range []string{"/api/v1/health", "/api/v1/ready"} {
		probe(failing, "10.0.0.7:8080", target, http.StatusOK)
		probe(failing, "flows.example.test", target, http.StatusOK)
		// A workspace's own host still answers its API only.
		probe(endpointaddr.New("http://api.localhost:8080", "default").WithHosts(hosts, ""), "api.acme.localhost:8080", target, http.StatusTeapot)
	}
}
