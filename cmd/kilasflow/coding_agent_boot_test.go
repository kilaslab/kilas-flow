//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TestMain lets this binary be the supervisor it starts, as main does.
func TestMain(m *testing.M) {
	if code, handled := codingagent.ServeRole(); handled {
		os.Exit(code)
	}
	// A server run from the test binary starts its JavaScript workers from it.
	if jsworker.IsWorker() {
		os.Exit(jsworker.Serve(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

// scriptedAgent answers as Claude Code does. It writes a file, says whether the
// key or the runner's token is anywhere it can see, and stays when told to.
const scriptedAgent = `#!/bin/sh
case "$*" in
*--help*) echo "--restricted --safe-mode --permission-prompts --strict-mcp-config --max-budget-usd"; exit 0 ;;
esac
prompt=$(cat)
echo changed > made-by-agent.txt
seen=clean
if env | grep -q -e sk-ant-boot -e boot-token; then seen=leaked; fi
echo '{"type":"system","subtype":"init","session_id":"s","model":"fake-model"}'
case "$prompt" in
*stay*) echo $$ > pid.txt; sleep 300 ;;
esac
echo '{"type":"result","subtype":"success","is_error":false,"result":"'$seen'","num_turns":1,"session_id":"s","total_cost_usd":0.5,"usage":{"input_tokens":1,"output_tokens":1}}'
`

// agentDeployment is the built binary, run as a server and as a runner.
type agentDeployment struct {
	t      *testing.T
	binary string
	dir    string
	port   int
}

type agentProcess struct {
	command *exec.Cmd
	exited  chan struct{}
	log     *lockedBuffer
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func freeAgentPort(t *testing.T) int {
	t.Helper()
	for {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		_ = listener.Close()
		// The kernel hands a port out again as soon as it is free, and the
		// servers here start side by side: one would answer for the other.
		if _, taken := agentPorts.LoadOrStore(port, true); !taken {
			return port
		}
	}
}

var agentPorts sync.Map

func (d *agentDeployment) start(name string, env []string, args ...string) *agentProcess {
	d.t.Helper()
	dir := filepath.Join(d.dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		d.t.Fatal(err)
	}
	process := &agentProcess{command: exec.Command(d.binary, args...), exited: make(chan struct{}), log: &lockedBuffer{}}
	process.command.Dir = dir
	process.command.Stdout, process.command.Stderr = process.log, process.log
	process.command.Env = append([]string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + os.TempDir(),
		"KILASFLOW_ENCRYPTION_KEY=" + strings.Repeat("ab", 32),
		"KILASFLOW_SERVER_HOST=127.0.0.1", fmt.Sprintf("KILASFLOW_SERVER_PORT=%d", d.port),
		"KILASFLOW_DATABASE_DSN=" + filepath.Join(dir, "kilasflow.db"),
		"KILASFLOW_AUTH_ENABLED=false",
	}, env...)
	if err := process.command.Start(); err != nil {
		d.t.Fatal(err)
	}
	go func() {
		_ = process.command.Wait()
		close(process.exited)
	}()
	d.t.Cleanup(func() { process.stop(d.t) })
	return process
}

func (process *agentProcess) stop(t *testing.T) {
	t.Helper()
	_ = process.command.Process.Signal(syscall.SIGTERM)
	select {
	case <-process.exited:
	case <-time.After(30 * time.Second):
		_ = process.command.Process.Kill()
		<-process.exited
		t.Errorf("the process did not stop:\n%s", process.log)
	}
}

func (d *agentDeployment) call(method, path string, body, into any) int {
	d.t.Helper()
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			d.t.Fatal(err)
		}
		payload = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(d.t.Context(), method, fmt.Sprintf("http://127.0.0.1:%d/api/v1%s", d.port, path), payload)
	if err != nil {
		d.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(response.Body)
	if response.StatusCode >= 300 {
		d.t.Logf("%s %s: %d %s", method, path, response.StatusCode, raw)
	} else if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			d.t.Fatalf("%s %s: %v: %.300s", method, path, err, raw)
		}
	}
	return response.StatusCode
}

func (d *agentDeployment) eventually(what string, process *agentProcess, done func() bool) {
	d.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !done() {
		select {
		case <-process.exited:
			d.t.Fatalf("%s: the process stopped:\n%s", what, process.log)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("%s: not within a minute:\n%s", what, process.log)
		}
	}
}

// saveAgentWorkflow stores a credential and Manual Trigger → Coding Agent.
func (d *agentDeployment) saveAgentWorkflow(prompt string) string {
	d.t.Helper()
	var credential, saved struct {
		ID string `json:"id"`
	}
	if code := d.call(http.MethodPost, "/credentials", map[string]any{
		"name": "Key", "type": nodes.AnthropicCredentialType, "fields": map[string]any{"apiKey": "sk-ant-boot"},
	}, &credential); code != http.StatusCreated {
		d.t.Fatalf("create the credential: %d", code)
	}
	if code := d.call(http.MethodPost, "/workflows", map[string]any{
		"schemaVersion": 1, "name": "Agent", "settings": map[string]any{},
		"nodes": []any{
			map[string]any{"id": "start", "name": "Start", "type": "kilasflow.manual", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0}, "parameters": map[string]any{}},
			map[string]any{"id": "agent", "name": "Fix it", "type": nodes.CodingAgentNodeType, "typeVersion": 1, "position": map[string]any{"x": 200, "y": 0},
				"parameters":  map[string]any{"prompt": prompt, "folder": "shop", "permission": "edit"},
				"credentials": map[string]any{nodes.AnthropicCredentialType: credential.ID}},
		},
		"connections": []any{map[string]any{"id": "c", "kind": "main",
			"source": map[string]any{"nodeId": "start", "port": "main"}, "target": map[string]any{"nodeId": "agent", "port": "main"}}},
	}, &saved); code != http.StatusCreated {
		d.t.Fatalf("create the workflow: %d", code)
	}
	return saved.ID
}

func (d *agentDeployment) run(workflowID string) string {
	d.t.Helper()
	var execution map[string]any
	if code := d.call(http.MethodPost, "/workflows/"+workflowID+"/run", map[string]any{}, &execution); code != http.StatusAccepted {
		d.t.Fatalf("run the workflow: %d", code)
	}
	id, _ := execution["id"].(string)
	if id == "" {
		id, _ = execution["executionId"].(string)
	}
	return id
}

func (d *agentDeployment) finish(server *agentProcess, id string) (status, everything string) {
	d.t.Helper()
	d.eventually("the run", server, func() bool {
		var execution map[string]any
		if d.call(http.MethodGet, "/executions/"+id, nil, &execution) != http.StatusOK {
			return false
		}
		status, _ = execution["status"].(string)
		encoded, _ := json.Marshal(execution)
		everything = string(encoded)
		return status != "queued" && status != "running"
	})
	return status, everything
}

// Both ways of running an agent, in the real binary: on the server's own
// machine, and on a runner that is another process with other folders.
func TestACodingAgentRunsOnTheHostAndOnARunner(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the binary")
	}
	dir := t.TempDir()
	probe := config.Default()
	probe.CodingAgent.WorkspaceRoot, probe.CodingAgent.StateRoot = filepath.Join(dir, "probe", "work"), filepath.Join(dir, "probe", "state")
	if local, err := localAgents(probe, "config.yaml", quietLogger()); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI cannot confine an agent: %v", err)
		}
		t.Skipf("this kernel cannot confine an agent: %v", err)
	} else {
		local.Close()
	}
	binary, agent := filepath.Join(dir, "bin", "kilasflow"), filepath.Join(dir, "agents", "claude")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build the binary: %v\n%s", err, output)
	}
	if err := os.MkdirAll(filepath.Dir(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte(scriptedAgent), 0o755); err != nil {
		t.Fatal(err)
	}
	token := "KILASFLOW_CODINGAGENT_RUNNER_TOKEN=boot-token-of-thirty-two-characters"
	onHost := []string{"KILASFLOW_CODINGAGENT_CLAUDE_PATH=" + agent, "KILASFLOW_CODINGAGENT_OPENCODE_PATH=" + filepath.Join(dir, "none")}

	for _, mode := range []string{"off", "host", "runner"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			d := &agentDeployment{t: t, binary: binary, dir: filepath.Join(dir, mode), port: freeAgentPort(t)}
			env := append([]string{"KILASFLOW_CODINGAGENT_MODE=" + mode}, onHost...)
			works := filepath.Join(d.dir, "server", "data", "agents", "workspaces")
			var runner *agentProcess
			if mode == "runner" {
				address := fmt.Sprintf("127.0.0.1:%d", freeAgentPort(t))
				runner = d.start("runner", append([]string{token, "KILASFLOW_CODINGAGENT_RUNNER_LISTEN=" + address}, onHost...), agentRunnerVerb)
				d.eventually("the runner", runner, func() bool { return strings.Contains(runner.log.String(), "runner is listening") })
				env = []string{"KILASFLOW_CODINGAGENT_MODE=runner", token, "KILASFLOW_CODINGAGENT_RUNNER_URL=http://" + address}
				works = filepath.Join(d.dir, "runner", "data", "agents", "workspaces")
			}
			server := d.start("server", env, "serve")
			d.eventually("the server", server, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })

			status, execution := d.finish(server, d.run(d.saveAgentWorkflow("change something")))
			if mode == "off" {
				if status != "failed" || !strings.Contains(execution, "codingagent.mode") {
					t.Fatalf("%s: %s", status, execution)
				}
				return
			}
			if status != "succeeded" {
				t.Fatalf("%s: %s\n%s", status, execution, server.log)
			}
			made, _ := filepath.Glob(filepath.Join(works, "*", "shop", "made-by-agent.txt"))
			if len(made) != 1 {
				t.Fatalf("the agent's file is not in %s: %q", works, made)
			}
			for _, name := range []string{server.log.String(), execution} {
				if strings.Contains(name, "sk-ant-boot") || strings.Contains(name, "boot-token") || strings.Contains(name, "leaked") {
					t.Errorf("a secret came out:\n%s", name)
				}
			}

			// The examples in the documentation are ones this server takes.
			for _, name := range []string{"coding-agent-review", "coding-agent-chat"} {
				example, err := os.ReadFile("../../examples/workflows/" + name + ".json")
				if err != nil {
					t.Fatal(err)
				}
				if code := d.call(http.MethodPost, "/workflows", json.RawMessage(example), nil); code != http.StatusCreated {
					t.Errorf("the example %s was answered with %d", name, code)
				}
			}

			// Stopping whoever holds the agent ends the agent.
			d.run(d.saveAgentWorkflow("stay"))
			holder := server
			if runner != nil {
				holder = runner
			}
			var pid int
			d.eventually("the agent that stays", holder, func() bool {
				raw, _ := os.ReadFile(filepath.Join(filepath.Dir(made[0]), "pid.txt"))
				_, _ = fmt.Sscan(string(raw), &pid)
				return pid > 0
			})
			_ = holder.command.Process.Kill()
			<-holder.exited
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			for syscall.Kill(pid, 0) == nil {
				select {
				case <-ctx.Done():
					t.Fatalf("the agent %d outlived the process that ran it", pid)
				case <-time.After(20 * time.Millisecond):
				}
			}
		})
	}
}

func TestAgentRunnerRefusesToStartHalfConfigured(t *testing.T) {
	for name, test := range map[string]struct {
		env  map[string]string
		args []string
		says string
	}{
		"without a token":   {nil, nil, "KILASFLOW_CODINGAGENT_RUNNER_TOKEN"},
		"with a short one":  {map[string]string{"KILASFLOW_CODINGAGENT_RUNNER_TOKEN": "short"}, nil, "at least 32 characters"},
		"with an argument":  {nil, []string{"now"}, "unexpected argument"},
		"with a wrong file": {nil, []string{"-config", "missing.yaml"}, "missing.yaml"},
		"with no ceiling": {map[string]string{
			"KILASFLOW_CODINGAGENT_RUNNER_TOKEN": strings.Repeat("x", 32), "KILASFLOW_CODINGAGENT_MAX_PERMISSION": "root",
		}, nil, "codingagent.max_permission"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			for key, value := range test.env {
				t.Setenv(key, value)
			}
			if err := runAgentRunner(test.args); err == nil || !strings.Contains(err.Error(), test.says) {
				t.Errorf("error = %v, want %q", err, test.says)
			}
		})
	}
}
