package jsworker

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// engineVariable, set to "node", runs this package's tests on workers of the
// Node.js engine. TestThePoolKeepsItsPromisesOnTheNodeEngine sets it; so can a
// developer. nodeVariable names the node to use when not the one on PATH.
const (
	engineVariable = "KILASFLOW_TEST_JS_ENGINE"
	nodeVariable   = "KILASFLOW_TEST_NODE"
)

// onNode says whether the tests are running on the Node.js engine.
var onNode = os.Getenv(engineVariable) == "node"

var testNode = sync.OnceValues(func() (*NodeRuntime, error) {
	node, err := FindNode(context.Background(), os.Getenv(nodeVariable))
	if err != nil {
		return nil, err
	}
	// A kernel or a container that refuses a layer refuses the engine. Any
	// other reason not to start is a failure, which the tests will meet.
	pool := New(Options{Node: node, MaxConcurrent: 1})
	defer pool.Close()
	if err := pool.Start(); err != nil && (strings.Contains(err.Error(), "the kernel refused") || strings.Contains(err.Error(), layerLandlock)) {
		return nil, err
	}
	return node, nil
})

// needsNode is the Node.js the engine runs on, or skips the test where the
// machine has none.
func needsNode(t testing.TB) *NodeRuntime {
	t.Helper()
	node, err := testNode()
	if err != nil {
		t.Skipf("no node engine here: %v", err)
	}
	return node
}

// gojaOnly skips a test on the Node.js engine and says why: it is about how a
// goja worker works, or about something the engines are known to do
// differently.
func gojaOnly(t testing.TB, why string) {
	t.Helper()
	if onNode {
		t.Skip("goja only: " + why)
	}
}

// withoutRaceOnly skips a test of how much workers hold: with the race detector one
// takes four times as much.
func withoutRaceOnly(t testing.TB) {
	t.Helper()
	if raceBuild {
		t.Skip("a worker takes more with the race detector")
	}
}

// What the pool promises of a job holds whichever engine runs it. This
// package's tests run again, in a process of their own, on Node.js workers.
func TestThePoolKeepsItsPromisesOnTheNodeEngine(t *testing.T) {
	if onNode {
		t.Skip("already on it")
	}
	needsNode(t)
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
