package api

import (
	"net/http"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
)

// apiHost hands every request sent to the API host to the endpoint router,
// whatever its path, and lets every other request through.
func apiHost(address endpointaddr.Address, endpoints http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if address.Serves(r) {
				endpoints.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
