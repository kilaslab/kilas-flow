package jsrun_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
)

// engineVariable, set to "node", runs this package's tests on the Node.js
// engine instead of goja. TestTheNodeEngineGivesTheSameAnswers sets it; so can
// a developer.
const engineVariable = "KILASFLOW_TEST_JS_ENGINE"

// onNode says whether the tests are running on the Node.js engine.
var onNode = os.Getenv(engineVariable) == "node"

func TestMain(m *testing.M) {
	if jsworker.IsWorker() {
		// The Node.js engine's workers start as this binary.
		os.Exit(jsworker.Serve(os.Stdin, os.Stdout))
	}
	stop := func() {}
	if onNode {
		node, err := jsworker.FindNode(context.Background(), os.Getenv("KILASFLOW_TEST_NODE"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "the node engine:", err)
			os.Exit(1)
		}
		stop = runOnNode(node)
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

// runOnNode gives every Runner the tests build a pool of Node.js workers with
// its limits.
func runOnNode(node *jsworker.NodeRuntime) (stop func()) {
	var mu sync.Mutex
	pools := map[string]*jsworker.Pool{}
	jsrun.RunElsewhereForTest(func(_ *jsrun.Runner, limits jsrun.Limits, heapCeiling uint64) jsrun.Engine {
		mu.Lock()
		defer mu.Unlock()
		key := fmt.Sprint(limits, heapCeiling)
		pool := pools[key]
		if pool == nil {
			pool = jsworker.New(jsworker.Options{Limits: limits, HeapCeiling: heapCeiling, MaxConcurrent: 4, Node: node})
			pools[key] = pool
		}
		return pool
	})
	return func() {
		mu.Lock()
		defer mu.Unlock()
		for _, pool := range pools {
			pool.Close()
		}
	}
}

// gojaOnly skips a test on the Node.js engine and says why: it is about how
// goja works, or about something the two engines are known to do differently.
// Every known difference in what code gets is named by one of these.
func gojaOnly(t testing.TB, why string) {
	t.Helper()
	if onNode {
		t.Skip("goja only: " + why)
	}
}

// Whatever this package's tests say of a script holds on both engines. They
// run again, in a process of their own, on Node.js, where the machine has it.
func TestTheNodeEngineGivesTheSameAnswers(t *testing.T) {
	if onNode {
		t.Skip("already on it")
	}
	node, err := jsworker.FindNode(t.Context(), os.Getenv("KILASFLOW_TEST_NODE"))
	if err != nil {
		t.Skipf("no node engine here: %v", err)
	}
	// Where the kernel or a container refuses a worker a layer of its
	// confinement, the engine does not run.
	pool := jsworker.New(jsworker.Options{Node: node, MaxConcurrent: 1})
	err = pool.Start()
	pool.Close()
	if err != nil && (strings.Contains(err.Error(), "the kernel refused") || strings.Contains(err.Error(), "landlock")) {
		t.Skipf("the node engine cannot be confined here: %v", err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.v=true", "-test.count=1")
	cmd.Env = append(os.Environ(), engineVariable+"=node")
	output, err := cmd.CombinedOutput()
	for _, line := range strings.Split(string(output), "\n") {
		if strings.Contains(line, "goja only:") {
			t.Log(strings.TrimSpace(line))
		}
	}
	if err != nil {
		t.Fatalf("the tests on the node engine: %v\n%s", err, output)
	}
}

// A failed helper throws from no line of the code, on either engine, though
// V8 knows which one awaited it.
func TestAFailedHelperNamesNoLine(t *testing.T) {
	fake := &fakeHelpers{http: func(context.Context, jsrun.HTTPRequest) (jsrun.HTTPResponse, []byte, error) {
		return jsrun.HTTPResponse{}, nil, errors.New("connection refused")
	}}
	source := "const wait = async () => { await null; await this.helpers.httpRequest({ url: 'https://example.com' }) }\n" +
		"try { await wait() } catch (error) { console.log(error) }\nawait wait()"
	result, err := helperRun(t, fake, source)
	if err == nil || strings.Contains(err.Error(), "[line") {
		t.Errorf("Run() error = %v, want one that names no line", err)
	}
	if len(result.Console) != 1 || strings.Contains(result.Console[0].Text, "Code:") {
		t.Errorf("console = %+v, want the error with no place in the code", result.Console)
	}
}
