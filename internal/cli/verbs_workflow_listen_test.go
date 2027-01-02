package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// With --wait the command says where to send the request, asks until it is
// there, and prints it. A window that closes first is a failure.
func TestWorkflowListenWaitsForTheRequest(t *testing.T) {
	for name, test := range map[string]struct {
		last, wantOut string
		wantCode      int
	}{
		"it came":     {`{"nodeId":"n1","state":"received","url":"/webhook/r1","methods":["POST"],"request":{"body":{"id":7}}}`, `"request":{"body":{"id":7}}`, 0},
		"nobody came": {`{"nodeId":"n1","state":"none","url":"","methods":[]}`, `no request came to /webhook/r1`, ExitFailure},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("POST "+apiPrefix+"/workflows/wf_1/webhooks/n1/listen",
				jsonBody(http.StatusOK, `{"nodeId":"n1","state":"waiting","url":"/webhook/r1","methods":["POST"]}`))
			mux.HandleFunc("GET "+apiPrefix+"/workflows/wf_1/webhooks/n1/listen", func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				jsonBody(http.StatusOK, test.last)(w, r)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			code, _, stdout, stderr := runCLI(t, Env{
				Args:   []string{"workflow", "listen", "wf_1", "n1", "--wait", "--json", "--url", srv.URL, "--token", "k"},
				Getenv: homeEnv(t.TempDir(), nil),
			})
			if code != test.wantCode || !strings.Contains(stdout, test.wantOut) {
				t.Errorf("exit %d, stdout %s, want exit %d with %s", code, stdout, test.wantCode, test.wantOut)
			}
			if !strings.Contains(stderr, "waiting for a request to /webhook/r1") {
				t.Errorf("stderr = %q, want the address while it waits", stderr)
			}
			if asked.Load() != 1 {
				t.Errorf("asked %d times, want once", asked.Load())
			}
		})
	}
}
