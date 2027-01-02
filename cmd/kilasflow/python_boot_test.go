//go:build linux

package main

import (
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/pyrun"
	"github.com/kilaslab/kilas-flow/nodes"
)

func pythonOf(code string, parameters map[string]any) map[string]any {
	given := map[string]any{"mode": nodes.CodeModeAllItems, "pythonCode": code}
	for key, value := range parameters {
		given[key] = value
	}
	return map[string]any{"id": "py", "name": "Python", "type": nodes.PyCodeNodeType, "parameters": given}
}

// cannotConfine is why this machine runs no Python, or "". CI's own job for Python says
// that it must (JSWORKER_EXPECT_CONFINED=1).
func cannotConfine(t *testing.T) string {
	t.Helper()
	cfg := config.Default().Code
	cfg.PythonEnabled = true
	_, off, closePool := pythonRuntime(cfg, slog.New(slog.DiscardHandler))
	closePool()
	if off != "" && os.Getenv("JSWORKER_EXPECT_CONFINED") == "1" {
		t.Fatalf("Python does not run here: %s", off)
	}
	return off
}

// Python in the real binary: off, on, and who has it.
func TestPythonInTheRealServer(t *testing.T) {
	if testing.Short() {
		t.Skip("boots the server")
	}
	_, where := commandsDatabase(t, "sqlite")
	d := &agentDeployment{t: t, binary: os.Args[0], dir: t.TempDir(), port: freeAgentPort(t)}
	boot := func(env ...string) *agentProcess {
		process := d.start("server", append(append([]string{
			"KILASFLOW_TEST_BOOT_HELPER=1", "KILASFLOW_AUTH_ENABLED=true", "KILASFLOW_AUTH_SIGNING_KEY=" + strings.Repeat("cd", 32),
			"KILASFLOW_AUTH_OPERATOR_KEY=" + commandsOperatorKey,
		}, where...), env...), "-test.run=^TestBootHelperProcess$")
		d.eventually("the server is ready", process, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })
		return process
	}
	server := boot()
	operator := workspace{d: d, key: commandsOperatorKey}
	if code, body := operator.call(http.MethodPost, "/tenants", map[string]any{"id": "acme", "name": "Acme"}, nil); code != http.StatusCreated {
		t.Fatalf("create a customer: %d %s", code, body)
	}
	keyOf := func(tenant string) workspace {
		var made struct {
			Token string `json:"token"`
		}
		if code, body := operator.call(http.MethodPost, "/tenants/"+tenant+"/api-keys", map[string]any{"label": "boot test"}, &made); code != http.StatusCreated {
			t.Fatalf("a key of %s: %d %s", tenant, code, body)
		}
		return workspace{d: d, key: made.Token}
	}
	owner, customer := keyOf("default"), keyOf("acme")

	type listed struct {
		Type        string `json:"type"`
		Trial       bool   `json:"trial"`
		Unavailable string `json:"unavailable"`
	}
	inCatalogue := func(who workspace) *listed {
		var types []listed
		who.call(http.MethodGet, "/node-types", nil, &types)
		if at := slices.IndexFunc(types, func(one listed) bool { return one.Type == nodes.PyCodeNodeType }); at >= 0 {
			return &types[at]
		}
		return nil
	}
	imported := func(who workspace) (nodeType, body string) {
		_, body = who.call(http.MethodPost, "/workflows/import", map[string]any{"workflow": map[string]any{
			"name": "From n8n", "connections": map[string]any{},
			"nodes": []any{map[string]any{"id": "1", "name": "Code", "type": "n8n-nodes-base.code", "typeVersion": 2, "position": []int{0, 0},
				"parameters": map[string]any{"language": "pythonNative", "pythonCode": "return _items"}}},
		}}, nil)
		for _, candidate := range []string{nodes.PyCodeNodeType, nodes.ForeignCodeNodeType} {
			if strings.Contains(body, candidate) {
				return candidate, body
			}
		}
		return "", body
	}

	sum := owner.save("Sum", manualNode(), pythonOf(`import statistics, zoneinfo, datetime
print("seen", len(_items))
at = datetime.datetime(2026, 1, 1, tzinfo=datetime.timezone.utc).astimezone(zoneinfo.ZoneInfo("Asia/Jakarta"))
return [{"json": {"mean": statistics.mean([1, 2, 6]), "at": at.isoformat()}}]`, nil))

	// Off, which is the default: the owner sees what it is and why it does not run.
	if got := inCatalogue(owner); got == nil || !got.Trial || !strings.Contains(got.Unavailable, "code.python_enabled") {
		t.Errorf("off, the owner's catalogue says %+v", got)
	}
	if got := inCatalogue(customer); got != nil {
		t.Errorf("off, a customer's catalogue says %+v", got)
	}
	if status, everything := owner.run(server, sum); status != "failed" || !strings.Contains(everything, "code.python_enabled") {
		t.Errorf("off: %s: %s", status, everything)
	}
	if nodeType, body := imported(owner); nodeType != nodes.ForeignCodeNodeType || !strings.Contains(body, "code.python_enabled") {
		t.Errorf("off, an import gives %q: %s", nodeType, body)
	}
	if strings.Contains(server.log.String(), "python-workers") {
		t.Error("off, a worker was started")
	}
	server.stop(t)

	cannot := cannotConfine(t)
	server = boot("KILASFLOW_CODE_PYTHON_ENABLED=true", "KILASFLOW_CODE_PYTHON_MEMORY_MB=128")
	if cannot != "" {
		// The server is up all the same, and says so where somebody looks.
		if got := inCatalogue(owner); got == nil || !strings.Contains(got.Unavailable, "cannot run it") {
			t.Errorf("on a machine that cannot confine it the catalogue says %+v", got)
		}
		if nodeType, body := imported(owner); nodeType != nodes.ForeignCodeNodeType {
			t.Errorf("on a machine that cannot confine it an import gives %q: %s", nodeType, body)
		}
		t.Skipf("the rest needs a machine that can confine Python: %s", cannot)
	}
	if got := inCatalogue(owner); got == nil || got.Unavailable != "" {
		t.Errorf("on, the owner's catalogue says %+v", got)
	}
	status, everything := owner.run(server, sum)
	for _, want := range []string{`"mean":3`, "2026-01-01T07:00:00+07:00", "seen 1"} {
		if status != "succeeded" || !strings.Contains(everything, want) {
			t.Errorf("on: %s, want %s in it: %s\n%s", status, want, everything, server.log)
		}
	}
	each := owner.save("Each", manualNode(), pythonOf("return [{'json': {'n': n}} for n in range(3)]", nil),
		map[string]any{"id": "each", "name": "Each", "type": nodes.PyCodeNodeType, "parameters": map[string]any{
			"mode": nodes.CodeModeEachItem, "pythonCode": "return {'json': {'double': _item['json']['n'] * 2}}"}})
	if status, everything := owner.run(server, each); status != "succeeded" || !strings.Contains(everything, `"double":4`) {
		t.Errorf("for each item: %s: %s", status, everything)
	}
	for name, failing := range map[string]struct {
		code string
		want []string
	}{
		"its own error": {"x = 1\nraise ValueError('not today')", []string{"ValueError", "not today", "line 2"}},
		"no end":        {"while True:\n    pass", []string{"1s time limit"}},
		"no bounds":     {"held = []\nwhile True:\n    held.append(bytes(1 << 20))", []string{"code.python_memory_mb"}},
		"a file":        {"open('/etc/passwd')", []string{"FileNotFoundError"}},
		"the network":   {"import urllib.request\nurllib.request.urlopen('http://127.0.0.1')", []string{"Error"}},
	} {
		id := owner.save(name, manualNode(), pythonOf(failing.code, map[string]any{"scriptTimeoutSeconds": 1}))
		status, everything := owner.run(server, id)
		for _, want := range failing.want {
			if status != "failed" || !strings.Contains(everything, want) {
				t.Errorf("%s: %s, want %q in it: %s", name, status, want, everything)
			}
		}
	}
	if status, _ := owner.run(server, sum); status != "succeeded" {
		t.Errorf("after all that: %s", status)
	}
	if nodeType, body := imported(owner); nodeType != nodes.PyCodeNodeType {
		t.Errorf("on, an import gives %q: %s", nodeType, body)
	}

	// On or not, a customer has none of it, and no grant changes that.
	if got := inCatalogue(customer); got != nil {
		t.Errorf("on, a customer's catalogue says %+v", got)
	}
	theirs := customer.save("Theirs", manualNode(), pythonOf("return _items", nil))
	if status, everything := customer.run(server, theirs); status != "refused" || !strings.Contains(everything, "node.not_available") {
		t.Errorf("a customer's Python: %s: %s", status, everything)
	}
	if nodeType, body := imported(customer); nodeType != nodes.ForeignCodeNodeType || strings.Contains(body, "code.python_enabled") {
		t.Errorf("on, a customer's import gives %q: %s", nodeType, body)
	}
	if code, body := operator.call(http.MethodPatch, "/tenants/acme", map[string]any{"settings": map[string]any{"nodes": map[string]any{"grant": []string{nodes.PyCodeNodeType}}}}, nil); code != http.StatusUnprocessableEntity || !strings.Contains(body, "cannot be granted") {
		t.Errorf("granting it to a customer: %d %s", code, body)
	}
	server.stop(t)
}

// A server that cannot confine Python starts without it, and says why.
func TestAServerThatCannotConfinePythonGoesOnWithout(t *testing.T) {
	cfg := config.Default().Code
	cfg.PythonEnabled = true
	pythonWorker = func() *exec.Cmd { return exec.Command("/nowhere/kilasflow") }
	t.Cleanup(func() { pythonWorker = nil })
	var log lockedBuffer
	option, off, closePool := pythonRuntime(cfg, slog.New(slog.NewTextHandler(&log, nil)))
	defer closePool()
	if option == nil || !strings.Contains(off, "cannot run it") || !strings.Contains(log.String(), "code.python_enabled") {
		t.Errorf("off = %q, log %s", off, log.String())
	}
	if got := pythonAvailability(off)()[nodes.PyCodeNodeType]; got != off {
		t.Errorf("the catalogue says %q", got)
	}
}

func TestPythonDefaults(t *testing.T) {
	const mib = 1 << 20
	for _, test := range []struct {
		configuredMB     int
		container        int64
		memory           uint64
		configured, cpus int
		concurrent       int
	}{
		{0, 0, 512 * mib, 0, 8, 8},
		{0, 4096 * mib, 512 * mib, 0, 8, 8},
		{0, 512 * mib, 256 * mib, 0, 8, 4},
		{0, 128 * mib, pyrun.MinCeiling, 0, 8, 1},
		{0, 64 * mib, pyrun.MinCeiling, 0, 8, 1},
		{300, 128 * mib, 300 * mib, 3, 1, 3},
	} {
		if got := pythonMemory(test.configuredMB, test.container); got != test.memory {
			t.Errorf("pythonMemory(%d, %d) = %d, want %d", test.configuredMB, test.container, got, test.memory)
		}
		if got := pythonConcurrent(test.configured, test.cpus, test.container); got != test.concurrent {
			t.Errorf("pythonConcurrent(%d, %d, %d) = %d, want %d", test.configured, test.cpus, test.container, got, test.concurrent)
		}
	}
}
