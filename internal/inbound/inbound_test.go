package inbound_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/inbound"
)

const small = 48 << 10

// watched is a listener that notes which buffers its connections are given.
type watched struct {
	net.Listener
	mu       sync.Mutex
	accepted int
	given    []int
}

// plainConn is a connection that the system can't size again.
type plainConn struct {
	net.Conn
	listener *watched
}

func (listener *watched) Accept() (net.Conn, error) {
	connection, err := listener.Listener.Accept()
	if err != nil {
		return nil, err
	}
	listener.mu.Lock()
	defer listener.mu.Unlock()
	listener.accepted++
	return plainConn{connection, listener}, nil
}

func (connection plainConn) SetReadBuffer(bytes int) error {
	connection.listener.mu.Lock()
	defer connection.listener.mu.Unlock()
	connection.listener.given = append(connection.listener.given, bytes)
	return connection.Conn.(interface{ SetReadBuffer(int) error }).SetReadBuffer(bytes)
}

// serve answers on the listener, and says that it reads what comes to /read.
func serve(t *testing.T, listener net.Listener) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/read" {
			inbound.Reads(r.Context())
		}
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	_ = server.Listener.Close()
	server.Listener = listener
	inbound.Bound(server.Config, small)
	server.Start()
	t.Cleanup(server.Close)
	return server
}

// Every connection receives little, on each kind of listener. One whose large body is read
// may receive more, and is not used again.
func TestConnectionsReceiveLittleUntilTheyAreRead(t *testing.T) {
	for name, listen := range map[string][2]string{
		"IPv4": {"tcp4", "127.0.0.1:0"}, "IPv6": {"tcp6", "[::1]:0"}, "a unix socket": {"unix", filepath.Join(t.TempDir(), "s")},
	} {
		t.Run(name, func(t *testing.T) {
			inner, err := net.Listen(listen[0], listen[1])
			if err != nil {
				t.Skipf("no such listener here: %v", err)
			}
			listener := &watched{Listener: inner}
			serve(t, listener)
			client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, listen[0], inner.Addr().String())
			}}}
			defer client.CloseIdleConnections()
			post := func(path string, body io.Reader, ends bool) {
				t.Helper()
				response, err := client.Post("http://server"+path, "text/plain", body)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
				if response.Close != ends {
					t.Errorf("%s: the connection ends = %t, want %t", path, response.Close, ends)
				}
			}
			large, fits := strings.Repeat("x", 1<<20), strings.Repeat("x", small)
			post("/", strings.NewReader(large), false)
			post("/read", strings.NewReader(fits), false)
			post("/read", http.NoBody, false)
			post("/read", strings.NewReader(large), true)
			post("/", strings.NewReader(large), false)
			// Nobody says how large this one is.
			post("/read", io.MultiReader(strings.NewReader("x")), true)
			listener.mu.Lock()
			defer listener.mu.Unlock()
			if want := []int{small, 4 * small, small, 4 * small}; listener.accepted != 2 || !slices.Equal(listener.given, want) {
				t.Errorf("%d connections were given %v, want 2 and %v", listener.accepted, listener.given, want)
			}
		})
	}
}

// A request that no bounded connection brought is no trouble, as in a test.
func TestReadsWithoutABoundedConnection(t *testing.T) {
	inbound.Reads(t.Context())
}
