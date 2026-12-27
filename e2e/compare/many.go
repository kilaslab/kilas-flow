package main

import (
	"errors"
	"fmt"
	"slices"
)

// The suite many calls a lot of small workflows in turns, as an installation has
// them. In the others one workflow gets every request, so whatever an engine
// keeps between two runs of it is always at hand.
const manySuite = "many"

// manyWorkload is one of them. Each answers with its own number, so that one
// that ran in another's place is noticed.
func manyWorkload(index int) Workload {
	key := fmt.Sprintf("many-%d", index)
	return Workload{
		Key: key, Title: "One of many workflows",
		Document: func(string) map[string]any {
			connections := chain("Webhook", "First", "Large", "Second", "Respond")
			return document(key, []any{
				webhook(key),
				set("first", "First", 200, false, assignment{"total", "number", fmt.Sprintf("={{ $json.body.amount * 2 + %d }}", index)},
					assignment{"name", "string", "={{ $json.body.name.toUpperCase() }}"}),
				exportNode("large", "Large", "n8n-nodes-base.filter", 2.2, 400, parameters{"conditions": condition("number", "gt", "={{ $json.total }}", 10), "options": parameters{}}),
				set("second", "Second", 600, true, assignment{"text", "string", fmt.Sprintf("={{ $json.name }} has {{ $json.total }} in %d", index)}),
				respond("firstIncomingItem"),
			}, connections)
		},
		Payload: map[string]any{"amount": 21, "name": "ada"},
		Expect:  map[string]any{"total": 42 + index, "name": "ADA", "text": fmt.Sprintf("ADA has %d in %d", 42+index, index)},
	}
}

func (s *session) many(plan runPlan, engine *Engine, round int) error {
	targets := make([]target, plan.workflows)
	for index := range targets {
		workload := manyWorkload(index)
		if err := engine.Install(s.ctx, workload, s.progress); err != nil {
			return err
		}
		body, check, err := request(workload)
		if err != nil {
			return err
		}
		targets[index] = target{engine.urls[workload.Key], shot{body, check}}
	}
	if err := s.analyze(engine); err != nil {
		return err
	}
	if warm := Drive(s.ctx, targets, min(8, slices.Max(plan.callers)), s.warm); warm.Completed == 0 {
		return fmt.Errorf("no correct answer while warming up: %v", warm.Errors)
	}
	backends, err := s.backends(engine.Kind)
	if err != nil {
		return err
	}
	for _, callers := range plan.callers {
		before, errBefore := engine.usage.CPUSeconds()
		backendBefore, errBackendBefore := backends.CPUSeconds()
		stopPeak := engine.usage.peakMemory()
		result := Drive(s.ctx, targets, callers, s.duration)
		peak := stopPeak()
		after, errAfter := engine.usage.CPUSeconds()
		backendAfter, errBackendAfter := backends.CPUSeconds()
		if err := errors.Join(errBefore, errBackendBefore, errAfter, errBackendAfter, engine.dead(), s.ctx.Err()); err != nil {
			return err
		}
		if result.Completed == 0 {
			return fmt.Errorf("no correct answer: %v", result.Errors)
		}
		record := Record{
			Suite: plan.suite, Engine: engine.Kind, Database: s.database, Round: round, Progress: s.progress,
			Workload: fmt.Sprintf("%d workflows", plan.workflows), LoadResult: &result, PeakMiB: peak,
			CPUMsPerRun:  (after - before) * 1000 / float64(result.Completed),
			BackendCPUMs: (backendAfter - backendBefore) * 1000 / float64(result.Completed),
		}
		if engine.isKilas() {
			record.Workers = s.options.KilasWorkers
		}
		s.write(record)
	}
	return nil
}
