package middleware

import (
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// RefuseStagingIDs answers that there is no workflow where a path names one by
// the id its staging side is stored under. Every operation takes the workflow's
// own id, and no answer gives the other one.
func RefuseStagingIDs(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, rest, found := strings.Cut(r.URL.Path, "/workflows/"); found {
			id, _, _ := strings.Cut(rest, "/")
			if _, staging := workflow.ProductionID(id); staging {
				deny(w, http.StatusNotFound, "workflow not found")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
