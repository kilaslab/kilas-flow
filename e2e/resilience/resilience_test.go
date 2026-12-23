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
