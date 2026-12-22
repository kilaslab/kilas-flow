package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Check is one thing a scenario verified.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Report collects a scenario's checks. A failed check does not end the
// scenario: one run says everything that is wrong, not only the first thing.
type Report struct {
	Scenario string         `json:"scenario"`
	Started  time.Time      `json:"started"`
	Seconds  float64        `json:"seconds"`
	Checks   []Check        `json:"checks"`
	Facts    map[string]any `json:"facts,omitempty"`
}

func newReport(scenario string) *Report {
	fmt.Printf("\n== %s\n", scenario)
	return &Report{Scenario: scenario, Started: time.Now(), Facts: map[string]any{}}
}

// check records one result and prints it.
func (report *Report) check(name string, err error) bool {
	entry := Check{Name: name, OK: err == nil}
	mark := "ok  "
	if err != nil {
		entry.Detail, mark = err.Error(), "FAIL"
	}
	report.Checks = append(report.Checks, entry)
	fmt.Printf("  %s  %6.1fs  %s\n", mark, time.Since(report.Started).Seconds(), name)
	if err != nil {
		fmt.Printf("        %s\n", strings.ReplaceAll(entry.Detail, "\n", "\n        "))
	}
	return err == nil
}

// failed counts the checks that did not hold.
func (report *Report) failed() int {
	count := 0
	for _, check := range report.Checks {
		if !check.OK {
			count++
		}
	}
	return count
}

func (report *Report) save(dir string) error {
	report.Seconds = time.Since(report.Started).Seconds()
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, report.Scenario+".json"), append(encoded, '\n'), 0o644)
}

// differences turns a comparison into one error, nil when nothing differs.
func differences(found []Difference) error {
	if len(found) == 0 {
		return nil
	}
	lines := []string{fmt.Sprintf("%d differences", len(found))}
	for index, difference := range found {
		if index == 12 {
			lines = append(lines, "…")
			break
		}
		lines = append(lines, difference.String())
	}
	return fmt.Errorf("%s", strings.Join(lines, "\n"))
}
