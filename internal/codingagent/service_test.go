//go:build linux

package codingagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/nobody"
)

const testToken = "a-token-of-thirty-two-characters"

// served puts a runner behind its HTTP service and returns the caller's side.
func served(t *testing.T, runner Runner) (*Client, *httptest.Server) {
	t.Helper()
	service, err := NewService(runner, testToken)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, testToken)
	if err != nil {
		t.Fatal(err)
	}
	return client, server
}

// stubRunner answers with a function.
type stubRunner struct {
	run func(ctx context.Context, request Request, progress Progress) (Result, error)
}

func (stub stubRunner) Run(ctx context.Context, request Request, progress Progress) (Result, error) {
	return stub.run(ctx, request, progress)
}
func (stubRunner) Info(context.Context) (Info, error)        { return Info{}, errors.New("secret detail") }
func (stubRunner) PurgeTenant(context.Context, string) error { return nil }

func validRequest() Request {
	return Request{Tenant: "default", Agent: ClaudeCode, Prompt: "x", Folder: "work", Permission: PermissionEdit,
		Provider: Provider{Kind: ProviderAnthropic, BaseURL: "https://api.anthropic.com", APIKey: "sk-the-real-key"}}
}

func TestARunnerRunsWhatItIsAsked(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "write a.txt x", "env")
	client, _ := served(t, local)
	info, err := client.Info(t.Context())
	if err != nil || info.Agents[ClaudeCode] != "" || info.MaxPermission != PermissionFull || info.Confinement == "" {
		t.Errorf("info = %+v, %v", info, err)
	}
	var progress []string
	result, err := client.Run(t.Context(), request, func(line string) { progress = append(progress, line) })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.ChangedFiles, []FileChange{{"a.txt", "added"}}) || result.SessionID == "" || *result.CostUSD != 0.5 {
		t.Errorf("result = %+v", result)
	}
	if !slices.Contains(progress, "Claude Code started with fake-model") {
		t.Errorf("progress = %q", progress)
	}
	request.Tenant = "other"
	_, err = client.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "codingagent.tenants")
	if err := client.PurgeTenant(t.Context(), "default"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(local.store.workspaces, "default")); err == nil {
		t.Error("the tenant's folder is still there")
	}
}

func TestARunnerServesItsTokenAlone(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "say x")
	_, server := served(t, local)
	stranger, err := NewClient(server.URL, strings.ToUpper(testToken))
	if err != nil {
		t.Fatal(err)
	}
	_, err = stranger.Run(t.Context(), request, nil)
	wantError(t, err, CodeUnavailable, "refused this server's token")
	for _, path := range []string{"/v1/info", "/v1/runs", "/v1/tenants/default", "/"} {
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s answered %d", path, response.StatusCode)
		}
	}
	if _, err := NewService(local, "short"); err == nil {
		t.Error("a short token was accepted")
	}
}

func TestAnErrorOfTheRunnersOwnIsNotRepeated(t *testing.T) {
	t.Parallel()
	client, _ := served(t, stubRunner{run: func(context.Context, Request, Progress) (Result, error) {
		return Result{}, errors.New("open /srv/private: permission denied")
	}})
	_, err := client.Run(t.Context(), validRequest(), nil)
	wantError(t, err, CodeUnavailable, "its log says why")
	if _, err := client.Info(t.Context()); err == nil || strings.Contains(err.Error(), "secret detail") {
		t.Errorf("info error = %v", err)
	}
}

func TestHowARunOnARunnerEnds(t *testing.T) {
	t.Parallel()
	waiting := func(t *testing.T) (client *Client, server *httptest.Server, started chan struct{}, cause chan error) {
		started, cause = make(chan struct{}), make(chan error, 1)
		client, server = served(t, stubRunner{run: func(ctx context.Context, _ Request, _ Progress) (Result, error) {
			close(started)
			<-ctx.Done()
			cause <- context.Cause(ctx)
			return Result{Text: "partial"}, failf(CodeCancelled, "the run was cancelled")
		}})
		return client, server, started, cause
	}
	t.Run("a person cancels", func(t *testing.T) {
		t.Parallel()
		client, _, started, cause := waiting(t)
		ctx, cancel := context.WithCancel(t.Context())
		go func() { <-started; cancel() }()
		result, err := client.Run(ctx, validRequest(), nil)
		wantError(t, err, CodeCancelled, "cancelled")
		if got := <-cause; !errors.Is(got, context.Canceled) || result.Text != "partial" {
			t.Errorf("the runner's cause = %v, result = %+v", got, result)
		}
	})
	t.Run("the workflow's time ends", func(t *testing.T) {
		t.Parallel()
		client, _, _, _ := waiting(t)
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		_, err := client.Run(ctx, validRequest(), nil)
		wantError(t, err, CodeTimeout, "raise the workflow's timeout")
	})
	t.Run("the server dies", func(t *testing.T) {
		t.Parallel()
		client, _, started, cause := waiting(t)
		go func() {
			<-started
			// What a dead process's kernel does.
			client.http.CloseIdleConnections()
		}()
		client.silent = 300 * time.Millisecond
		_, err := client.Run(t.Context(), validRequest(), nil)
		wantError(t, err, CodeInterrupted, "stopped answering")
		if got := <-cause; !errors.Is(got, errDisconnected) {
			t.Errorf("the runner's cause = %v", got)
		}
	})
	t.Run("the runner is away", func(t *testing.T) {
		t.Parallel()
		client, err := NewClient("http://"+nobody.Address(t), testToken)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.Run(t.Context(), validRequest(), nil)
		wantError(t, err, CodeUnavailable, "cannot be reached")
	})
}

func TestARunWhoseServerVanishedKeepsItsNote(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "write started x", "sleep 1m")
	request.RunKey = "execution/node/0"
	client, server := served(t, local)
	marked := make(chan struct{})
	go func() {
		defer close(marked)
		waitForFile(t, filepath.Join(local.store.workspaces, "default", "work", "started"))
		client.http.CloseIdleConnections()
		server.CloseClientConnections()
	}()
	_, err := client.Run(t.Context(), request, nil)
	<-marked
	wantError(t, err, CodeInterrupted, "stopped answering")
	request.Prompt = "say x"
	_, err = client.Run(t.Context(), request, nil)
	wantError(t, err, CodeInterrupted, "was already running")
}

func TestCheckRunnerURL(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]bool{
		"http://agent-runner:8090": true, "http://127.0.0.1:8090": true, "http://10.0.0.5:8090": true, "http://[::1]:8090": true,
		"https://runner.example.com": true, "https://runner.example.com/base/": true,
		"http://runner.example.com": false, "http://8.8.8.8:8090": false, "http://169.254.169.254": false,
		"ftp://runner": false, "https://user:pass@runner": false, "https://runner?x=1": false, "": false, "runner:8090": false,
	} {
		if _, err := CheckRunnerURL(address); (err == nil) != want {
			t.Errorf("CheckRunnerURL(%q) = %v", address, err)
		}
	}
}

func TestARunOutlastsTheTimeItsRequestHadToArrive(t *testing.T) {
	t.Parallel()
	service, err := NewService(stubRunner{run: func(ctx context.Context, _ Request, _ Progress) (Result, error) {
		select {
		case <-ctx.Done():
			return Result{}, failf(CodeCancelled, "cancelled: %v", context.Cause(ctx))
		case <-time.After(700 * time.Millisecond):
			return Result{Text: "done"}, nil
		}
	}}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(service)
	server.Config.ReadTimeout = 200 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, testToken)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := client.Run(t.Context(), validRequest(), nil); err != nil || result.Text != "done" {
		t.Errorf("result = %+v, %v", result, err)
	}
}

func TestAServersOwnCeilingsStandInFrontOfItsRunner(t *testing.T) {
	t.Parallel()
	var got Request
	runner := NewLimited(stubRunner{run: func(_ context.Context, request Request, _ Progress) (Result, error) {
		got = request
		return Result{}, nil
	}}, []string{"default"}, PermissionEdit, Limits{MaxTurns: 5, MaxBudgetUSD: 1, Timeout: time.Minute}, SignIn{})
	request := validRequest()
	request.Limits = Limits{MaxTurns: 50, MaxBudgetUSD: 0.5}
	if _, err := runner.Run(t.Context(), request, nil); err != nil {
		t.Fatal(err)
	}
	if want := (Limits{MaxTurns: 5, MaxBudgetUSD: 0.5, Timeout: time.Minute}); got.Limits != want {
		t.Errorf("limits = %+v, want %+v", got.Limits, want)
	}
	request.Permission = PermissionCommands
	_, err := runner.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "codingagent.max_permission")
	for _, tenant := range []string{"other", "", "..", "a/b", "*"} {
		request := validRequest()
		request.Tenant = tenant
		_, err = runner.Run(t.Context(), request, nil)
		wantError(t, err, CodeRefused, "codingagent.tenants")
	}
}

func TestAFolderIsOneProcessesAtATime(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "locks", "a")
	unlock, err := lockFile(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if _, err := lockFile(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a held lock answered %v", err)
	}
	unlock()
	again, err := lockFile(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestACancelThatOvertakesItsRunStillEndsIt(t *testing.T) {
	t.Parallel()
	started := false
	service, err := NewService(stubRunner{run: func(ctx context.Context, _ Request, _ Progress) (Result, error) {
		started = ctx.Err() == nil
		return Result{}, failf(CodeCancelled, "the run was cancelled")
	}}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, testToken)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	for _, call := range []struct{ method, path string }{{http.MethodDelete, runsPath + "/" + id}, {http.MethodPost, runsPath}} {
		encoded, _ := json.Marshal(validRequest())
		request, err := client.request(t.Context(), call.method, call.path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set(runIDHeader, id)
		response, err := client.do(request)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}
	if started {
		t.Error("the run went on")
	}
}
