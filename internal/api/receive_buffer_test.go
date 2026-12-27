package api_test

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
)

// buffered is a listener that notes the last buffer its connections were given.
type buffered struct {
	net.Listener
	given *atomic.Int64
}

type bufferedConn struct {
	net.Conn
	given *atomic.Int64
}

func (listener buffered) Accept() (net.Conn, error) {
	connection, err := listener.Listener.Accept()
	return bufferedConn{connection, listener.given}, err
}

func (connection bufferedConn) SetReadBuffer(bytes int) error {
	connection.given.Store(int64(bytes))
	return nil
}

// The server's connections get the buffer that it was given, and the system's without one
// and once an operation reads a large body.
func TestTheServerBoundsWhatItsConnectionsReceive(t *testing.T) {
	for _, bytes := range []int{0, 64 << 10} {
		inner, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		given := &atomic.Int64{}
		cfg := config.Default()
		cfg.Auth.Enabled = config.AuthOff
		server := api.NewServer(api.Deps{Config: cfg, Logger: slog.New(slog.DiscardHandler), Version: "test", DB: stubPinger{}, ReceiveBuffer: bytes})
		ctx, stop := context.WithCancel(t.Context())
		served := make(chan error, 1)
		go func() { served <- server.Serve(ctx, buffered{inner, given}) }()
		response, err := http.Get("http://" + inner.Addr().String() + "/api/v1/health")
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		first := given.Load()
		large, err := http.Post("http://"+inner.Addr().String()+"/api/v1/workflows", "application/json", strings.NewReader(`"`+strings.Repeat("x", 200_000)+`"`))
		if err != nil {
			t.Fatal(err)
		}
		_ = large.Body.Close()
		if large.Close != (bytes > 0) {
			t.Errorf("a large request with a buffer of %d bytes: its connection ends = %t", bytes, large.Close)
		}
		if response.StatusCode != http.StatusOK || first != int64(bytes) {
			t.Errorf("%s, and a buffer of %d bytes, want %d", response.Status, first, bytes)
		}
		stop()
		if err := <-served; err != nil {
			t.Errorf("the server ended with %v", err)
		}
	}
}
