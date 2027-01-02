package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"runtime"
	"testing"
)

// The verdicts rest on these comparisons, and a comparison that finds nothing
// looks the same as an installation with nothing wrong.
func TestCompareTablesFindsWhatChangedAndWhatIsGone(t *testing.T) {
	before := Tables{
		"users":      {"1": {"email": "ada@example.test", "last_login_at": "monday"}},
		"executions": {"a": {"status": "succeeded"}, "b": {"status": "queued"}},
		"dropped":    {"1": {"x": "y"}},
	}
	after := Tables{
		"users":      {"1": {"email": "eve@example.test", "last_login_at": "tuesday", "added": "column"}},
		"executions": {"b": {"status": "succeeded"}},
	}
	found := compareTables(before, after, func(table string, row map[string]string) bool {
		return table == "executions" && row["status"] == "queued"
	})
	want := []string{"table dropped", "table executions row a", "table users row 1.email"}
	if len(found) != len(want) {
		t.Fatalf("differences = %v, want %d", found, len(want))
	}
	for index, difference := range found {
		if difference.Where != want[index] {
			t.Errorf("difference %d is about %q, want %q", index, difference.Where, want[index])
		}
	}
	if differences(found) == nil || differences(nil) != nil {
		t.Error("differences() does not tell some from none")
	}
}

// A schedule can fire between the two reads. A last run that went back or away
// is still a difference, and so is one that lies ahead or one of anything else.
func TestCompareLetsAScheduleFire(t *testing.T) {
	const early, late = "2026-12-01T10:00:00Z", "2026-12-01T10:01:00.5Z"
	for name, test := range map[string]struct {
		label         string
		before, after object
		differences   int
	}{
		"fired":          {"schedules", object{"lastRunAt": early}, object{"lastRunAt": late}, 0},
		"first run":      {"schedules", object{"lastRunAt": nil}, object{"lastRunAt": late}, 0},
		"did not fire":   {"schedules", object{"lastRunAt": early}, object{"lastRunAt": early}, 0},
		"went back":      {"schedules", object{"lastRunAt": late}, object{"lastRunAt": early}, 1},
		"gone":           {"schedules", object{"lastRunAt": early}, object{}, 1},
		"emptied":        {"schedules", object{"lastRunAt": early}, object{"lastRunAt": nil}, 1},
		"lies ahead":     {"schedules", object{"lastRunAt": early}, object{"lastRunAt": "2999-01-01T00:00:00Z"}, 1},
		"something else": {"workflow", object{"lastRunAt": early}, object{"lastRunAt": late}, 1},
	} {
		found := compareSnapshots(Snapshot{test.label: []any{test.before}}, Snapshot{test.label: []any{test.after}})
		if len(found) != test.differences {
			t.Errorf("%s: differences = %v, want %d", name, found, test.differences)
		}
	}
}

func TestPercentile(t *testing.T) {
	values := []float64{5, 1, 4, 2, 3}
	for rank, want := range map[float64]float64{50: 3, 99: 5, 1: 1} {
		if got := percentile(values, rank); got != want {
			t.Errorf("percentile(%v) = %v, want %v", rank, got, want)
		}
	}
	if values[0] != 5 {
		t.Error("percentile() sorted its argument")
	}
}

// Outgoing connections get theirs from 32768 up, and take one that a stopped
// installation is about to listen on again.
func TestAnInstallationsPortsAreItsOwn(t *testing.T) {
	seen := map[int]bool{}
	for range 100 {
		port, err := freePort()
		if err != nil {
			t.Fatal(err)
		}
		if port < firstPort || port >= firstPort+portCount || seen[port] {
			t.Fatalf("port %d, after %d others", port, len(seen))
		}
		seen[port] = true
	}
}

// An export may leave out what 0.1.0 wrote wrongly, and nothing beside it.
func TestCompareKnowsWhatAnExportCorrects(t *testing.T) {
	export := func(parameters object) object {
		return object{"workflow": object{"nodes": []any{object{"parameters": parameters}}}}
	}
	stop := func(setting string) object { return export(object{"errorMessage": "no stock", "errorObject": setting}) }
	stopped := export(object{"errorMessage": "no stock"})
	limited := export(object{"resume": "form", "options": object{"limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": 25.0, "limitUnit": "seconds"}})
	moved := export(object{"resume": "form", "limitWaitTime": true, "limitType": "afterTimeInterval", "resumeAmount": 25.0, "resumeUnit": "seconds"})
	for name, test := range map[string]struct {
		where         string
		before, after object
		differences   int
	}{
		"our own setting":       {"workflow Stop/export", stop("message"), stopped, 0},
		"n8n's JSON":            {"workflow Stop/export", stop(`{"message":"no stock"}`), stopped, 1},
		"not an export":         {"workflow Stop", stop("message"), stopped, 1},
		"a limit moved":         {"workflow Wait/export", limited, moved, 0},
		"a limit lost":          {"workflow Wait/export", limited, export(object{"resume": "form"}), 1},
		"a limit, not exported": {"workflow Wait", limited, moved, 1},
	} {
		if found := compare(test.where, test.before, test.after); len(found) != test.differences {
			t.Errorf("%s: differences = %v, want %d", name, found, test.differences)
		}
	}
}

// What is pruned is compared from the minute the first old runs went, and one
// that is never pruned still shows in an hour.
func TestPrunedSizesAreComparedOnceTheySettle(t *testing.T) {
	soak := func(minutes int, stored func(minute float64) float64) []map[string]float64 {
		rows := make([]map[string]float64, minutes*4)
		for index := range rows {
			minute := float64(index) / 4
			rows[index] = map[string]float64{"minutes": minute, "runs.stored": stored(minute)}
		}
		return rows
	}
	// A run a second, and the ones older than twenty minutes go every fifteen.
	kept := func(minute float64) float64 {
		return 60 * (minute - max(0, math.Floor(minute/15)*15-20))
	}
	leaked := func(minute float64) float64 { return 60 * minute }
	for minutes, want := range map[int][2]float64{30: {}, 45: {}, 60: {35, 40}, 90: {35, 45}, 120: {35, 60}, 300: {75, 150}} {
		rows := soak(minutes, kept)
		from, to := settledPart(rows)
		if got := [2]float64{rows[from]["minutes"], rows[to]["minutes"]}; got != want {
			t.Errorf("a soak of %d minutes is compared from %v, want %v", minutes, got, want)
		}
		if to == 0 {
			continue
		}
		limit, _ := growthLimit("sqlite", "runs.stored")
		for name, stored := range map[string]func(float64) float64{"kept": kept, "leaked": leaked} {
			rows := soak(minutes, stored)
			middle := func(from, to int) float64 {
				values := []float64{}
				for _, row := range rows[from:to] {
					values = append(values, row["runs.stored"])
				}
				return median(values)
			}
			if level := middle(3*len(rows)/4, len(rows)) <= middle(from, to)*limit.factor+limit.slack; level != (name == "kept") {
				t.Errorf("a soak of %d minutes whose runs are %s is level: %v", minutes, name, level)
			}
		}
	}
}

// What took so long is from GitHub's machines, and 59 seconds for 30 runs from a slower
// one. The fair ones are from runs without a fault, the others are from a server on which
// small runs waited for all large ones, or show that patience ends.
func TestASmallRunMayTakeLongerOnASlowMachine(t *testing.T) {
	for _, small := range []struct {
		largeRunsPerSecond, took float64
		fair                     bool
	}{
		{8.3, 0.6, true}, {2.3, 6.33, true}, {2.2, 3.7, true}, {30 / 32.0, 10, true}, {30 / 59.0, 13.5, true},
		{3.5, 16.9, false}, {1.5, 28.5, false}, {30 / 59.0, 28.5, false}, {0.1, 28.5, false}, {0, 24, true}, {0, 26, false},
	} {
		if fair := small.took <= patienceBeside(small.largeRunsPerSecond).Seconds(); fair != small.fair {
			t.Errorf("%.1f s beside %.1f large runs a second pass: %v, want %v", small.took, small.largeRunsPerSecond, fair, small.fair)
		}
	}
}

// A 0.1.0 worker that is told to stop can write some of its runs down as
// cancelled and leave the others as running, in the same stop.
func TestSlowJobsAreHeldAgainstWhatTheOldReleaseWroteDown(t *testing.T) {
	calls := func(changed map[string]int) map[string]int {
		counts := map[string]int{}
		for index := range queuedRuns {
			counts[fmt.Sprintf("birch-%d", index)] = 1
		}
		maps.Copy(counts, changed)
		return counts
	}
	started := calls(map[string]int{"birch-2": 2, "birch-3": 2})
	done := calls(map[string]int{"birch-0": 0, "birch-1": 0, "birch-3": 2})
	if count, err := slowJobs("birch", started, done, 2, true); count != 4 || err != nil {
		t.Errorf("two cancelled and two abandoned jobs: %d interrupted, %v", count, err)
	}
	if _, err := slowJobs("birch", started, done, 1, true); err == nil {
		t.Error("a job that never finished passes, though the old release did not cancel it")
	}
	if _, err := slowJobs("birch", started, done, 2, false); err == nil {
		t.Error("a job that ran twice passes, though no run was abandoned")
	}
	if _, err := slowJobs("birch", calls(map[string]int{"birch-4": 0}), calls(map[string]int{"birch-4": 0}), 1, true); err == nil {
		t.Error("a job that never started passes")
	}
}

// A process that starts another shares its memory with it until the other's program
// begins. Counted for both, a server of 354 MiB took 709 whenever a script started.
func TestMemoryOfCountsAStartingChildOnce(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	held := bytes.Repeat([]byte{1}, 200<<20)
	started := make(chan error, 1)
	go func() {
		var err error
		for range 300 {
			err = errors.Join(err, exec.Command("true").Run())
		}
		started <- err
	}()
	most, counted := int64(0), 0
	for {
		select {
		case err := <-started:
			if err != nil {
				t.Fatal(err)
			}
			if most > 50<<20 {
				t.Errorf("the children took %d MiB, and they hold nothing", most>>20)
			}
			if own, _ := memoryOf(os.Getpid()); own < int64(len(held)) {
				t.Errorf("the process itself took %d MiB, want the %d it holds", own>>20, len(held)>>20)
			}
			runtime.KeepAlive(held)
			t.Logf("looked %d times", counted)
			return
		default:
			_, children := memoryOf(os.Getpid())
			most = max(most, children)
			counted++
		}
	}
}

// A child of its own counts.
func TestMemoryOfCountsAChild(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	if _, children := memoryOf(os.Getpid()); children == 0 {
		t.Error("a child that runs was not counted")
	}
}
