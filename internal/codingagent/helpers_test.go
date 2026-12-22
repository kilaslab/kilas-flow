//go:build unix

package codingagent

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

func testOptions(t *testing.T) Options {
	t.Helper()
	root := t.TempDir()
	policy := safehttp.DefaultPolicy()
	// The scripted model listens on the loopback interface.
	policy.AllowPrivateNetworks = true
	return Options{
		Tenants: []string{"default"}, Workspaces: filepath.Join(root, "workspaces"), State: filepath.Join(root, "state"),
		Confine: true, MaxPermission: PermissionFull,
		Limits:         Limits{MaxTurns: 20, MaxBudgetUSD: 5, Timeout: 40 * time.Second},
		MaxOutputBytes: 8 << 20, MaxConcurrent: 4, SessionRetention: time.Hour, Policy: policy,
		Log: slog.New(slog.DiscardHandler),
	}
}

// fakePrograms installs this test binary under both agents' names, in a
// directory no run may write.
func fakePrograms(t *testing.T) map[Agent]string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	programs := map[Agent]string{ClaudeCode: filepath.Join(directory, "claude"), OpenCode: filepath.Join(directory, "opencode")}
	for _, path := range programs {
		if os.Link(self, path) == nil {
			continue
		}
		raw, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return programs
}

// fakeRun is a runner whose agents are fakeAgent, and a request that gives one
// its orders.
func fakeRun(t *testing.T, change func(*Options), orders ...string) (*Local, Request) {
	t.Helper()
	options := testOptions(t)
	options.Programs = fakePrograms(t)
	if change != nil {
		change(&options)
	}
	return newTestLocal(t, options), Request{
		Tenant: "default", Agent: ClaudeCode, Prompt: strings.Join(orders, "\n"), Folder: "work", Permission: PermissionFull,
		Provider: Provider{Kind: ProviderAnthropic, BaseURL: "https://api.anthropic.com", APIKey: "sk-the-real-key"},
	}
}

func newTestLocal(t *testing.T, options Options) *Local {
	t.Helper()
	if _, err := confinementStatus(); err != nil && options.Confine {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI cannot confine an agent, so nothing here would be tested: %v", err)
		}
		t.Skipf("this kernel cannot confine an agent: %v", err)
	}
	local, err := NewLocal(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(local.Close)
	return local
}

func post(t *testing.T, address, authorization, body string) (status int, answer string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", authorization)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(raw)
}
