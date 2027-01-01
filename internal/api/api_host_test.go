package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
)

// Every path on the API host, /api and the dashboard's included, reaches the
// endpoint router; every other host reaches the instance. No existing server
// test builds Deps with an API host, so this checks the middleware on its own.
func TestTheAPIHostReachesOnlyTheEndpoints(t *testing.T) {
	endpoints := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	instance := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := apiHost(endpointaddr.New("http://api.localhost:8080", "default"), endpoints)(instance)

	for _, target := range []string{"/v1/products", "/api/v1/workflows", "/app/workflows", "/docs", "/"} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.Host = "api.localhost:8080"
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusTeapot {
			t.Errorf("API host %s = %d, want the endpoint router", target, response.Code)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workflows", nil)
	request.Host = "localhost:8080"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("instance host = %d, want the instance", response.Code)
	}
}
