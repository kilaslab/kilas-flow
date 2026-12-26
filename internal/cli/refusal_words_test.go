package cli

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A refusal of what the caller wrote says what to write, not only that it was
// wrong.
func TestARefusedValueSaysWhatToWrite(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(broken, []byte("{\n  \"name\": \"é\", }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"an address without a scheme":    {[]string{"health", "--url", "127.0.0.1:8080"}, "start it with http:// or https://"},
		"a name without a scheme":        {[]string{"health", "--url", "localhost:8080"}, "start it with http:// or https://"},
		"a duration without a unit":      {[]string{"health", "--url", "http://127.0.0.1:1", "--timeout", "5"}, "with its unit, such as 30s"},
		"a poll interval without a unit": {[]string{"run", "wf_1", "--url", "http://127.0.0.1:1", "--poll", "5"}, "with its unit, such as 30s"},
		"a document with a syntax error": {[]string{"workflow", "validate", "--file", broken, "--url", "http://127.0.0.1:1"}, "line 2, column 16: invalid character '}'"},
		"a document that holds nothing":  {[]string{"workflow", "validate", "--file", empty, "--url", "http://127.0.0.1:1"}, "it is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, stdout, stderr := runCLI(t, Env{Args: append(test.args, "--json")})
			if code != ExitUsage || !strings.Contains(stdout, test.want) {
				t.Errorf("exit = %d, stdout = %s, stderr = %q; want exit %d and %q", code, stdout, stderr, ExitUsage, test.want)
			}
		})
	}
}

func TestMCPServeOnAPortInUseSaysToPassAnother(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	home := t.TempDir()
	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"mcp", "serve", "--url", "http://127.0.0.1:1", "--json", "--http", taken.Addr().String()},
		Getenv: homeEnv(home, map[string]string{mcpTokenEnvVar: mcpHTTPTestToken}),
	})
	if code != ExitFailure || !strings.Contains(stdout, "pass --http another port") {
		t.Errorf("exit = %d, stdout = %s, stderr = %q; want the hint to pass another port", code, stdout, stderr)
	}
}

// The limit on a request to the API is fixed, so the hint sends nobody to the
// operator for it.
func TestATooLargeRequestIsNotSentToTheOperator(t *testing.T) {
	next := nextAction(&ExitError{ErrCode: "http_error", Status: http.StatusRequestEntityTooLarge}, Verb{Path: "workflow create"})
	if !strings.Contains(next, "smaller") || strings.Contains(next, "operator") {
		t.Errorf("next = %q, want only to send something smaller", next)
	}
}
