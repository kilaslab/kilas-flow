package scheduler_test

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func twoTriggers(ids ...string) workflow.Document {
	document := scheduleDocument("Two", "UTC", map[string]any{"field": "hours"})
	first := document.Nodes[0]
	document.Nodes = nil
	for _, id := range ids {
		first.ID, first.Name = id, "Schedule "+id
		document.Nodes = append(document.Nodes, first)
	}
	document.Nodes = append(document.Nodes, workflow.Node{ID: "hand", Name: "By hand", Type: "kilasflow.manual", TypeVersion: workflow.V(1)})
	return document
}

func TestPublishingTakesAwayOnlyTheSchedulesOfTheWorkflowsOwnTriggers(t *testing.T) {
	setup := newWeeklyFixture(t, "UTC", map[string]any{"field": "hours"})
	next := time.Now().UTC().Add(time.Hour)
	for _, node := range []string{"", "hand"} {
		if _, err := setup.schedules.Create(t.Context(), setup.tenant, repository.Schedule{
			WorkflowID: setup.id, NodeID: node, Cron: "0 3 * * *", Active: true, NextRunAt: &next,
		}); err != nil {
			t.Fatal(err)
		}
	}
	scheduled := func() map[string]int {
		rows, err := setup.schedules.List(t.Context(), setup.tenant)
		if err != nil {
			t.Fatal(err)
		}
		count := map[string]int{}
		for _, row := range rows {
			count[row.NodeID]++
		}
		return count
	}
	for _, step := range []struct {
		name     string
		triggers []string
		want     map[string]int
	}{
		{"a second trigger", []string{"n1", "n2"}, map[string]int{"": 1, "hand": 1, "n1": 1, "n2": 1}},
		{"the first one deleted", []string{"n2"}, map[string]int{"": 1, "hand": 1, "n2": 1}},
		{"both deleted", nil, map[string]int{"": 1, "hand": 1}},
		{"still none", nil, map[string]int{"": 1, "hand": 1}},
	} {
		setup.edit(t, twoTriggers(step.triggers...))
		setup.publish(t)
		got := scheduled()
		for _, node := range []string{"", "hand", "n1", "n2"} {
			if got[node] != step.want[node] {
				t.Errorf("%s: %d schedules of node %q, want %d", step.name, got[node], node, step.want[node])
			}
		}
	}
}
