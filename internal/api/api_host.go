package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// apiHost hands every request sent to an API host — the instance's, or one a
// workspace named for itself — to the endpoint router, whatever its path, and
// lets every other request through. A request whose host cannot be looked up
// is answered 503 rather than let through: on a workspace's host that would
// reach the dashboard and /api.
func apiHost(address endpointaddr.Address, endpoints http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, onHost, err := address.Tenant(r)
			if err != nil {
				w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
				http.Error(w, "The request could not be routed. Try again.", http.StatusServiceUnavailable)
				return
			}
			if onHost {
				endpoints.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
