package cli

import (
	"context"
	"encoding/json"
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
	allowed := t.TempDir()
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
		{"allowed paths without --http", []string{"--http-allow-paths", allowed}, nil, "only with --http"},
		{"empty allowed paths without --http", []string{"--http-allow-paths", ""}, nil, "only with --http"},
		{"allowed paths that do not exist", []string{"--http", "0", "--http-allow-paths", filepath.Join(allowed, "missing")},
			map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}, "--http-allow-paths"},
		{"allowed paths that are a file", []string{"--http", "0", "--http-allow-paths", short},
			map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}, "not a directory"},
		{"allowed paths with no directory", []string{"--http", "0", "--http-allow-paths", " "},
			map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}, "needs a directory"},
		{"a negative deadline", []string{"--http", "0", "--timeout", "-1s"},
			map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}, "--timeout above zero"},
		{"no deadline for a call", []string{"--http", "0", "--timeout", "0"},
			map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}, "--timeout above zero"},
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

// mcpHTTPSession is a client of `mcp serve --http`: one POST per message,
// against a server running in this process.
type mcpHTTPSession struct {
	t        *testing.T
	endpoint string
	stderr   *syncBuffer
	exit     chan int
	stop     context.CancelFunc
	nextID   int
}

// startMCPHTTP runs `mcp serve --http` on a free loopback port, configured
// against baseURL, with any further `mcp serve` flags the test names, and
// waits until it says where it listens.
func startMCPHTTP(t *testing.T, baseURL string, flags ...string) *mcpHTTPSession {
	t.Helper()

	running, stop := context.WithCancel(context.Background())
	previous := mcpServeContext
	mcpServeContext = func(parent context.Context) (context.Context, context.CancelFunc) {
		return running, stop
	}

	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(mcpHTTPTestToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	session := &mcpHTTPSession{t: t, stderr: &syncBuffer{}, exit: make(chan int, 1), stop: stop}
	args := append([]string{"mcp", "serve", "--url", baseURL, "--token", "test-key",
		"--http", "127.0.0.1:0", "--http-token-file", tokenFile}, flags...)
	go func() {
		code, _ := run(registry(), Env{
			Args:   args,
			Stdin:  strings.NewReader(""),
			Stdout: io.Discard,
			Stderr: session.stderr,
			Getenv: homeEnv(t.TempDir(), nil),
		})
		session.exit <- code
	}()

	listening := regexp.MustCompile(`listening on (http://\S+/mcp)`)
	for deadline := time.Now().Add(10 * time.Second); session.endpoint == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if match := listening.FindStringSubmatch(session.stderr.String()); match != nil {
			session.endpoint = match[1]
		}
		select {
		case code := <-session.exit:
			mcpServeContext = previous
			t.Fatalf("the server exited %d before listening: %s", code, session.stderr.String())
		default:
		}
	}

	t.Cleanup(func() {
		session.close()
		mcpServeContext = previous
	})
	if session.endpoint == "" {
		t.Fatalf("the server never said where it listens: %q", session.stderr.String())
	}

	return session
}

// post sends one raw message with the token given, and answers the status and
// the body.
func (s *mcpHTTPSession) post(token, body string) (int, string) {
	s.t.Helper()

	request, _ := http.NewRequest(http.MethodPost, s.endpoint, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		s.t.Fatalf("POST: %v", err)
	}
	defer response.Body.Close()
	read, _ := io.ReadAll(response.Body)

	return response.StatusCode, string(read)
}

// request sends one request with the token and decodes the answer.
func (s *mcpHTTPSession) request(method string, params any) map[string]any {
	s.t.Helper()

	s.nextID++
	frame := map[string]any{"jsonrpc": "2.0", "id": s.nextID, "method": method}
	if params != nil {
		frame["params"] = params
	}
	encoded, err := json.Marshal(frame)
	if err != nil {
		s.t.Fatal(err)
	}

	status, body := s.post(mcpHTTPTestToken, string(encoded))
	if status != http.StatusOK {
		s.t.Fatalf("%s answered %d: %s", method, status, body)
	}
	var answer map[string]any
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		s.t.Fatalf("%s answered a body that is not JSON: %v (%s)", method, err, body)
	}

	return answer
}

// call runs one tool and reads its result, failing on a protocol error.
func (s *mcpHTTPSession) call(name string, arguments map[string]any) mcpAnswer {
	s.t.Helper()

	answer := s.request("tools/call", map[string]any{"name": name, "arguments": arguments})
	if failure, refused := answer["error"]; refused {
		s.t.Fatalf("tools/call %s was refused by the protocol: %v", name, failure)
	}
	result := mcpResult(s.t, answer)
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		s.t.Fatalf("tools/call %s answered no content: %v", name, result)
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	isError, _ := result["isError"].(bool)

	return mcpAnswer{text: text, isError: isError}
}

// tools is the tool list, by name.
func (s *mcpHTTPSession) tools() map[string]map[string]any {
	s.t.Helper()

	listed, _ := mcpResult(s.t, s.request("tools/list", nil))["tools"].([]any)
	byName := make(map[string]map[string]any, len(listed))
	for _, entry := range listed {
		tool, _ := entry.(map[string]any)
		name, _ := tool["name"].(string)
		byName[name] = tool
	}

	return byName
}

// close stops the server and waits for it, once.
func (s *mcpHTTPSession) close() int {
	s.stop()
	select {
	case code := <-s.exit:
		s.exit <- code

		return code
	case <-time.After(15 * time.Second):
		s.t.Fatal("the server did not stop")

		return -1
	}
}

// The HTTP transport serves the same tools as stdio, to a client holding the
// token and to nobody else, and stops cleanly when told to.
func TestMCPServeHTTPServesTheToolsBehindTheToken(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows": jsonBody(http.StatusOK, `{"items":[{"id":"wf_1","name":"Orders"}],"count":1}`),
	})
	session := startMCPHTTP(t, srv.URL)

	if status, _ := session.post("", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); status != http.StatusUnauthorized {
		t.Fatalf("tools/list without the token = %d, want 401", status)
	}
	if len(api.calls) != 0 {
		t.Fatalf("an unauthenticated request reached the API: %+v", api.calls)
	}

	status, body := session.post(mcpHTTPTestToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if status != http.StatusOK || !strings.Contains(body, `"workflow_list"`) {
		t.Fatalf("tools/list = %d %.200s", status, body)
	}
	status, body = session.post(mcpHTTPTestToken, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workflow_list","arguments":{}}}`)
	if status != http.StatusOK || !strings.Contains(body, `wf_1`) {
		t.Fatalf("tools/call = %d %s", status, body)
	}
	if strings.Contains(session.stderr.String(), mcpHTTPTestToken) {
		t.Errorf("stderr printed the bearer token: %q", session.stderr.String())
	}

	if code := session.close(); code != ExitOK {
		t.Errorf("a stopped server exited %d, want 0: %s", code, session.stderr.String())
	}
}

// A lent directory must not hold the files the server and every tool call read
// the endpoint and credential from: inside it, a caller could read the
// configuration's token into a request or overwrite it with a response body,
// and the operator's next command would talk to an endpoint the caller chose.
// The configuration file need not exist yet (`auth login` writes it later), and
// a symbolic link to the directory is the same directory.
func TestMCPServeHTTPRefusesToLendTheOperatorsOwnFiles(t *testing.T) {
	// A server that wrongly starts stops at once and exits 0, so a
	// regression fails here instead of hanging the run.
	previous := mcpServeContext
	mcpServeContext = func(parent context.Context) (context.Context, context.CancelFunc) {
		stopped, cancel := context.WithCancel(parent)
		cancel()

		return stopped, cancel
	}
	t.Cleanup(func() { mcpServeContext = previous })

	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}

	lent := t.TempDir()
	secret := filepath.Join(lent, "secret")
	if err := os.WriteFile(secret, []byte(mcpHTTPTestToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(lent, "kilasflow.toml")
	writeTestConfig(t, configFile, "http://127.0.0.1:1", "config-token")

	withToken := map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}
	for _, test := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"the home directory", []string{"--http-allow-paths", home}, withToken, "the CLI configuration file"},
		{"the configuration directory, not yet written", []string{"--http-allow-paths", filepath.Join(home, ".config")}, withToken, "the CLI configuration file"},
		{"the home directory through a link", []string{"--http-allow-paths", alias}, withToken, "the CLI configuration file"},
		{"the --config file", []string{"--config", configFile, "--http-allow-paths", lent}, withToken, "the --config file"},
		{"the --token-file", []string{"--token-file", secret, "--http-allow-paths", lent}, withToken, "the --token-file"},
		{"the --http-token-file", []string{"--http-token-file", secret, "--http-allow-paths", lent}, nil, "the --http-token-file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string{"mcp", "serve", "--url", "http://127.0.0.1:1", "--json", "--http", "0"}, test.args...)
			code, _, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(home, test.env)})
			if code != ExitUsage {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
			}
			if !strings.Contains(stdout+stderr, test.want) || !strings.Contains(stdout+stderr, "does not contain it") {
				t.Errorf("output = %q %q, want it to name %s", stdout, stderr, test.want)
			}
			if strings.Contains(stdout+stderr, "listening on") {
				t.Errorf("the server started: %q", stderr)
			}
			if strings.Contains(stdout+stderr, mcpHTTPTestToken) || strings.Contains(stdout+stderr, "config-token") {
				t.Errorf("the refusal printed a credential: %q %q", stdout, stderr)
			}
		})
	}
}
