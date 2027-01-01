package api

import (
	"context"
	"errors"
	"net/http"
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

// Every path on an API host, the instance's or a workspace's own, /api and the
// dashboard's included, reaches the endpoint router; every other host reaches
// the instance. No existing server test builds Deps with an API host, so this
// checks the middleware on its own.
func TestTheAPIHostReachesOnlyTheEndpoints(t *testing.T) {
	endpoints := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	instance := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	hosts := endpointaddr.NewHosts(hostStore{hosts: map[string]string{"api.acme.localhost": "acme"}}, nil)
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
	failing := endpointaddr.New("", "default").WithHosts(endpointaddr.NewHosts(hostStore{err: errors.New("down")}, nil), "")
	request = httptest.NewRequest(http.MethodGet, "/api/v1/workflows", nil)
	request.Host = "api.acme.localhost"
	response = httptest.NewRecorder()
	apiHost(failing, endpoints)(instance).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("unreadable hosts = %d, want 503", response.Code)
	}
}
