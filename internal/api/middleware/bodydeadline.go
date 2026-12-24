package middleware

import (
	"net/http"
	"time"
)

// bodyDeadline is what the API gives a request body too.
const bodyDeadline = 5 * time.Second

// BodyDeadline gives a request body its time to arrive before next runs.
//
// The server reads what is left of a body after an answer that didn't, to use
// the connection again. Without a deadline a stranger who is refused, and never
// sends what they said they would, keeps it open for as long as they like. A
// handler that reads the body takes the deadline off when it has all of it.
func BodyDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Without a body nothing takes it off, and running out would end the
		// request.
		if r.Body != nil && r.Body != http.NoBody {
			// A writer that can't keep time is one in a test.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyDeadline))
		}
		next.ServeHTTP(w, r)
	})
}
