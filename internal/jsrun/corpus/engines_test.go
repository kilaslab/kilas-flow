package corpus

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
)

// TestMain lets the test binary be the worker the pool below starts.
func TestMain(m *testing.M) {
	if jsworker.IsWorker() {
		os.Exit(jsworker.Serve(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

// whole is everything a run answers with that is not a measurement, as JSON.
func whole(t *testing.T, result jsrun.Result, err error) string {
	t.Helper()
	result.UserTime = 0
	answer := struct {
		Result jsrun.Result
		Error  string
	}{Result: result}
	if err != nil {
		answer.Error = err.Error()
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// varying is what a clock or a random number makes of two runs. A time on the
// whole second has no fraction.
var varying = regexp.MustCompile(`[0-9]+(\.[0-9]+)?`)

// apart is the part of an answer where it leaves the other one.
func apart(answer, other string) string {
	at := 0
	for at < len(answer) && at < len(other) && answer[at] == other[at] {
		at++
	}
	return "…" + answer[max(at-60, 0):min(at+120, len(answer))] + "…"
}

// The two engines give the same answers to the code people really write:
// every body goes through both, and items, lineage, console, static data and
// error are compared as they come. A body whose answer changes from one goja
// run to the next, because it reads the clock or a random number, is compared
// with its digits set aside. As with js-diff, a template's body that differs
// is reported, since the engines word some errors differently, and only our own
// control bodies must come out the same.
func TestTheEnginesAgreeOnTheCorpus(t *testing.T) {
	node, err := jsworker.FindNode(context.Background(), os.Getenv("KILASFLOW_TEST_NODE"))
	if err != nil {
		t.Skipf("no node engine here: %v", err)
	}
	pool := jsworker.New(jsworker.Options{Limits: jsrun.DefaultLimits(), MaxConcurrent: 1, Node: node})
	defer pool.Close()
	if err := pool.Start(); err != nil {
		t.Skipf("the node engine cannot be confined here: %v", err)
	}
	runner := jsrun.NewRunner(jsrun.Options{Limits: jsrun.DefaultLimits()})
	run := func(engine jsrun.Engine, current body) string {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		result, err := engine.Run(ctx, current.Task)
		return whole(t, result, err)
	}

	all := bodies(loadFixtures(t, controlDir), "control/")
	corpusBodies := bodies(loadFixtures(t, fixtureDir()), "")
	if len(corpusBodies) == 0 {
		t.Logf("no code corpus materialised, so only the control bodies are compared; fetch it with: %s", syncCommand)
	}
	compared, changing, differing := 0, 0, 0
	for _, current := range append(all, corpusBodies...) {
		if !current.HasSource {
			continue
		}
		var refused *jsrun.UnsupportedError
		var syntax *jsrun.SyntaxError
		if _, err := jsrun.Analyze(current.Task.Source, current.Task.Mode); errors.As(err, &refused) || errors.As(err, &syntax) {
			// The server says so before either engine is asked, but a run
			// must say it too.
			if ours, theirs := run(runner, current), run(pool, current); ours != theirs {
				t.Errorf("%s is refused differently:\n goja %s\n node %s", current.Key, apart(ours, theirs), apart(theirs, ours))
			}
			continue
		}
		compared++
		ours, theirs := run(runner, current), run(pool, current)
		if ours == theirs {
			continue
		}
		if again := run(runner, current); again != ours {
			changing++
			if varying.ReplaceAllString(ours, "0") == varying.ReplaceAllString(theirs, "0") {
				continue
			}
			t.Logf("%s answers differently each time:", current.Key)
		}
		differing++
		report := t.Logf
		if strings.HasPrefix(current.Key, "control/") {
			report = t.Errorf
		}
		report("%s:\n goja %s\n node %s", current.Key, apart(ours, theirs), apart(theirs, ours))
	}
	t.Logf("%d bodies run on both engines, Node.js %s: %d differ, %d change from run to run", compared, node.Version, differing, changing)
}
