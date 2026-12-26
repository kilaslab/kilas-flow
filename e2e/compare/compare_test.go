package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPercentileIsNearestRank(t *testing.T) {
	t.Parallel()
	sorted := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for q, want := range map[float64]float64{0.5: 5, 0.95: 10, 0.99: 10, 1: 10, 0: 1} {
		if got := percentile(sorted, q); got != want {
			t.Errorf("percentile(%v) = %v, want %v", q, got, want)
		}
	}
	if got := percentile(nil, 0.5); got != 0 {
		t.Errorf("percentile of nothing = %v, want 0", got)
	}
}

func TestDriveCountsOnlyCorrectAnswers(t *testing.T) {
	t.Parallel()
	answers := make(chan string, 3)
	answers <- `{"b":2,"a":1}`
	answers <- `{"a":1,"b":3}`
	answers <- `not json`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case answer := <-answers:
			_, _ = w.Write([]byte(answer))
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer server.Close()
	result := Drive(context.Background(), []target{{server.URL, shot{[]byte(`{}`), &checker{want: `{"a":1,"b":2}`}}}}, 1, 100*time.Millisecond)
	if result.Completed != 1 {
		t.Errorf("Completed = %d, want only the one correct answer", result.Completed)
	}
	seen := map[string]bool{}
	for message := range result.Errors {
		for _, kind := range []string{"wrong answer", "not JSON", "status 418"} {
			if strings.HasPrefix(message, kind) {
				seen[kind] = true
			}
		}
	}
	if len(seen) != 3 {
		t.Errorf("Errors = %v, want a wrong answer, a body that is not JSON and a status", result.Errors)
	}
}

// TestWorkloadsAreWired holds each document to the format both engines load:
// every connection names a node, and every node but the trigger is reached.
func TestWorkloadsAreWired(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, workload := range slices.Concat(Workloads(), LargeWorkloads(), []Workload{slowWorkload(), agentWorkload()}) {
		if seen[workload.Key] {
			t.Errorf("%s is listed twice", workload.Key)
		}
		seen[workload.Key] = true
		raw, err := json.Marshal(workload.Document("http://127.0.0.1:1"))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Nodes []struct {
				Name       string
				Parameters map[string]any
			}
			Connections map[string]map[string][][]struct{ Node string }
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if got := doc.Nodes[0].Parameters["path"]; got != workload.Key {
			t.Errorf("%s answers on path %v", workload.Key, got)
		}
		names, reached := map[string]bool{}, map[string]bool{doc.Nodes[0].Name: true}
		for _, node := range doc.Nodes {
			names[node.Name] = true
		}
		for source, connection := range doc.Connections {
			if !names[source] {
				t.Errorf("%s connects from %q, which is no node", workload.Key, source)
			}
			for kind, outputs := range connection {
				// A model or a tool belongs to the agent it is wired to.
				reached[source] = reached[source] || kind != "main"
				for _, output := range outputs {
					for _, target := range output {
						reached[target.Node] = true
					}
				}
			}
		}
		for name := range names {
			if !reached[name] {
				t.Errorf("%s never reaches %q", workload.Key, name)
			}
		}
		if len(reached) != len(names) {
			t.Errorf("%s reaches %v, but has %v", workload.Key, reached, names)
		}
		if _, _, err := request(workload); err != nil {
			t.Errorf("%s: %v", workload.Key, err)
		}
	}
}

func TestOrderAlternates(t *testing.T) {
	t.Parallel()
	engines := []string{"kilasflow", "n8n"}
	if first, second := order(engines, 1), order(engines, 2); first[0] != "kilasflow" || second[0] != "n8n" || engines[0] != "kilasflow" {
		t.Errorf("order = %v then %v", first, second)
	}
}

func TestSettledAccountsForEveryRun(t *testing.T) {
	t.Parallel()
	for _, check := range []struct {
		succeeded, other, want, failed int
		settled                        bool
	}{
		{10, 0, 10, 0, true},
		{9, 0, 10, 0, false},  // one is still being stored, or lost
		{11, 0, 10, 0, false}, // a run nobody asked for
		{10, 1, 10, 0, false}, // answered, and stored as failed
		{11, 0, 10, 1, true},  // timed out for its caller, and ended well
		{10, 1, 10, 1, true},
		{10, 0, 10, 1, true}, // refused before it became a run
	} {
		if got := settled(check.succeeded, check.other, check.want, check.failed); got != check.settled {
			t.Errorf("settled(%d, %d, %d, %d) = %v, want %v", check.succeeded, check.other, check.want, check.failed, got, check.settled)
		}
	}
}
