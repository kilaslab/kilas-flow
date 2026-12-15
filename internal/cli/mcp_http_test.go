package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const mcpHTTPTestToken = "0123456789abcdef0123456789abcdef"

// syncBuffer is a stderr the test can read while the server writes it.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestMCPServeHTTPRefusesAnUnsafeStart(t *testing.T) {
	short := filepath.Join(t.TempDir(), "short")
	if err := os.WriteFile(short, []byte("too-short\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"no token", []string{"--http", "0"}, nil, mcpTokenEnvVar},
		{"a short token", []string{"--http", "0", "--http-token-file", short}, nil, "at least 32"},
		{"a token with a space", []string{"--http", "0"}, map[string]string{mcpTokenEnvVar: "0123456789abcdef 0123456789abcdef"}, "whitespace"},
		{"a remote address", []string{"--http", "0.0.0.0:0"}, map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}, "--http-allow-remote"},
		{"a token file without --http", []string{"--http-token-file", short}, nil, "only with --http"},
		{"remote without --http", []string{"--http-allow-remote"}, nil, "only with --http"},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string{"mcp", "serve", "--url", "http://127.0.0.1:1", "--json"}, test.args...)
			code, _, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), test.env)})
			if code != ExitUsage {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
			}
			if !strings.Contains(stdout+stderr, test.want) {
				t.Errorf("output = %q %q, want it to mention %q", stdout, stderr, test.want)
			}
			if strings.Contains(stdout+stderr, "too-short") {
				t.Errorf("the refusal printed the token: %q %q", stdout, stderr)
			}
		})
	}
}

func TestMCPListenAddressDefaultsToLoopback(t *testing.T) {
	for raw, want := range map[string]string{
		"8765":           "127.0.0.1:8765",
		":8765":          "127.0.0.1:8765",
		"localhost:8765": "localhost:8765",
		"[::1]:8765":     "[::1]:8765",
		"127.0.0.2:8765": "127.0.0.2:8765",
	} {
		got, err := mcpListenAddress(raw, false)
		if err != nil || got != want {
			t.Errorf("mcpListenAddress(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"0.0.0.0:8765", "192.168.1.5:8765", "example.com:8765", "[::]:8765"} {
		if _, err := mcpListenAddress(raw, false); err == nil {
			t.Errorf("mcpListenAddress(%q) accepted a remote address without --http-allow-remote", raw)
		}
		if _, err := mcpListenAddress(raw, true); err != nil {
			t.Errorf("mcpListenAddress(%q, allowRemote) = %v", raw, err)
		}
	}
	// A host with its port forgotten, a port out of range or not a number:
	// each is the usage error it is, not a listener failure later.
	for _, raw := range []string{"not:an:address", "127.0.0.1", "localhost", "65536", "127.0.0.1:http", "-1", "", "127.0.0.1:"} {
		if got, err := mcpListenAddress(raw, false); err == nil {
			t.Errorf("mcpListenAddress(%q) = %q, want it refused as malformed", raw, got)
		} else if !strings.Contains(err.Error(), "not a port") {
			t.Errorf("mcpListenAddress(%q) error = %v, want it named as not a port", raw, err)
		}
	}
	if got, err := mcpListenAddress("0", false); err != nil || got != "127.0.0.1:0" {
		t.Errorf("mcpListenAddress(\"0\") = %q, %v; want any free loopback port", got, err)
	}
}

// The HTTP transport serves the same tools as stdio, to a client holding the
// token and to nobody else, and stops cleanly when told to.
func TestMCPServeHTTPServesTheToolsBehindTheToken(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows": jsonBody(http.StatusOK, `{"items":[{"id":"wf_1","name":"Orders"}],"count":1}`),
	})

	running, stop := context.WithCancel(context.Background())
	previous := mcpServeContext
	mcpServeContext = func(parent context.Context) (context.Context, context.CancelFunc) {
		return running, stop
	}
	t.Cleanup(func() { mcpServeContext = previous; stop() })

	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(mcpHTTPTestToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stderr := &syncBuffer{}
	exit := make(chan int, 1)
	go func() {
		code, _ := run(registry(), Env{
			Args:   []string{"mcp", "serve", "--url", srv.URL, "--token", "test-key", "--http", "127.0.0.1:0", "--http-token-file", tokenFile},
			Stdin:  strings.NewReader(""),
			Stdout: io.Discard,
			Stderr: stderr,
			Getenv: homeEnv(t.TempDir(), nil),
		})
		exit <- code
	}()

	listening := regexp.MustCompile(`listening on (http://\S+/mcp)`)
	var endpoint string
	for deadline := time.Now().Add(10 * time.Second); endpoint == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if match := listening.FindStringSubmatch(stderr.String()); match != nil {
			endpoint = match[1]
		}
		select {
		case code := <-exit:
			t.Fatalf("the server exited %d before listening: %s", code, stderr.String())
		default:
		}
	}
	if endpoint == "" {
		t.Fatalf("the server never said where it listens: %q", stderr.String())
	}

	call := func(token, body string) (int, string) {
		request, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		defer response.Body.Close()
		read, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(read)
	}

	if status, _ := call("", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); status != http.StatusUnauthorized {
		t.Fatalf("tools/list without the token = %d, want 401", status)
	}
	if len(api.calls) != 0 {
		t.Fatalf("an unauthenticated request reached the API: %+v", api.calls)
	}

	status, body := call(mcpHTTPTestToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if status != http.StatusOK || !strings.Contains(body, `"workflow_list"`) {
		t.Fatalf("tools/list = %d %.200s", status, body)
	}
	status, body = call(mcpHTTPTestToken, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workflow_list","arguments":{}}}`)
	if status != http.StatusOK || !strings.Contains(body, `wf_1`) {
		t.Fatalf("tools/call = %d %s", status, body)
	}
	if strings.Contains(stderr.String(), mcpHTTPTestToken) {
		t.Errorf("stderr printed the bearer token: %q", stderr.String())
	}

	stop()
	select {
	case code := <-exit:
		if code != ExitOK {
			t.Errorf("a stopped server exited %d, want 0: %s", code, stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the server did not stop")
	}
}
