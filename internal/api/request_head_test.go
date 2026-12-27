package api_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
)

// The address and the headers of a request are in memory before anybody knows who sends
// it, so there is an end to them, well above what browsers and proxies send.
func TestTheHeadOfARequestHasAnEnd(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Auth.Enabled = config.AuthOff
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	server := api.NewServer(api.Deps{Config: cfg, DB: stubPinger{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "0.0.0-test"})
	go func() { served <- server.Serve(ctx, listener) }()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Errorf("Serve() error = %v", err)
		}
	}()

	for _, test := range []struct {
		name          string
		query, header int
		want          int
	}{
		{"60 kB of headers", 0, 60_000, http.StatusOK},
		{"60 kB of address", 60_000, 0, http.StatusOK},
		{"100 kB of headers", 0, 100_000, http.StatusRequestHeaderFieldsTooLarge},
		{"100 kB of address", 100_000, 0, http.StatusRequestHeaderFieldsTooLarge},
	} {
		request, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v1/health?q="+strings.Repeat("x", test.query), nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Long", strings.Repeat("x", test.header))
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != test.want {
			t.Errorf("%s: %d, want %d", test.name, response.StatusCode, test.want)
		}
	}
}
