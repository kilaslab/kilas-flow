package safehttp

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A POST on a connection that the service is just closing is lost, so this
// side has to give a connection up before the usual service does.
func TestAKeptConnectionIsGivenUpBeforeTheServiceClosesIt(t *testing.T) {
	t.Parallel()

	const usualService = 5 * time.Second // the default of Apache and of Node.js
	if keptFor >= usualService {
		t.Errorf("a connection is kept for %s, and many services close it after %s", keptFor, usualService)
	}

	closed := make(chan struct{}, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	server.Start()
	defer server.Close()

	policy := DefaultPolicy()
	policy.AllowPrivateNetworks = true
	client := NewClient(policy)
	for range 2 {
		response, err := client.Post(server.URL, "text/plain", nil)
		if err != nil {
			t.Fatalf("Post() error = %v", err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		select {
		case <-closed:
			t.Fatal("the connection was not kept for the next request")
		default:
		}
	}
	select {
	case <-closed:
	case <-time.After(30 * time.Second): // a busy machine may be late
		t.Error("the connection was still open after 30 seconds without a request")
	}
}
