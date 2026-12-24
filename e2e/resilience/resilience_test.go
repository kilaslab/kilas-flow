package main

import "testing"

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
	stop := func(setting string) object {
		return object{"workflow": object{"nodes": []any{object{"parameters": object{"errorMessage": "no stock", "errorObject": setting}}}}}
	}
	after := object{"workflow": object{"nodes": []any{object{"parameters": object{"errorMessage": "no stock"}}}}}
	for name, test := range map[string]struct {
		where       string
		before      object
		differences int
	}{
		"our own setting": {"workflow Stop/export", stop("message"), 0},
		"n8n's JSON":      {"workflow Stop/export", stop(`{"message":"no stock"}`), 1},
		"not an export":   {"workflow Stop", stop("message"), 1},
	} {
		if found := compare(test.where, test.before, after); len(found) != test.differences {
			t.Errorf("%s: differences = %v, want %d", name, found, test.differences)
		}
	}
}

// A soak is compared with a part of itself in which old runs have begun to go,
// and that ends before the last quarter.
func TestEarlyPartBeginsAfterTheFirstRunsWent(t *testing.T) {
	for minutes, want := range map[int][2]float64{30: {7.5, 15}, 60: {35, 40}, 90: {35, 45}, 120: {35, 60}, 300: {75, 150}} {
		rows := make([]map[string]float64, minutes*4)
		for index := range rows {
			rows[index] = map[string]float64{"minutes": float64(index) / 4}
		}
		from, to := earlyPart(rows)
		if got := [2]float64{rows[from]["minutes"], rows[to]["minutes"]}; got != want {
			t.Errorf("a soak of %d minutes is compared from %v, want %v", minutes, got, want)
		}
	}
}
