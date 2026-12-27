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

// serve answers on the listener, and reads what comes to /upload as an upload.
func serve(t *testing.T, listener net.Listener) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upload" {
			inbound.Uploads(r.Context())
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

// Every connection receives little, on each kind of listener. One that uploads may receive
// more, and is not used again.
func TestConnectionsReceiveLittleUnlessTheyUpload(t *testing.T) {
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
			post := func(path string) {
				t.Helper()
				response, err := client.Post("http://server"+path, "text/plain", strings.NewReader(strings.Repeat("x", 1<<20)))
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
				if ends := path == "/upload"; response.Close != ends {
					t.Errorf("%s: the connection ends = %t, want %t", path, response.Close, ends)
				}
			}
			for _, path := range []string{"/", "/", "/upload", "/", "/"} {
				post(path)
			}
			listener.mu.Lock()
			defer listener.mu.Unlock()
			if want := []int{small, 4 * small, small}; listener.accepted != 2 || !slices.Equal(listener.given, want) {
				t.Errorf("%d connections were given %v, want 2 and %v", listener.accepted, listener.given, want)
			}
		})
	}
}

// A request that no bounded connection brought is no trouble, as in a test.
func TestUploadsWithoutABoundedConnection(t *testing.T) {
	inbound.Uploads(t.Context())
}
