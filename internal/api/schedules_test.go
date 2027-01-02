package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TestCreatingAScheduleWithAnImpossibleCronIsRefused is BUG-g7ffj1's API-level
// regression test. "0 0 31 2 *" parses as an ordinary five-field expression —
// February 31st reads like a date — but never occurs on any calendar, and
// robfig/cron's answer for that is the zero time, not an error. Before the
// fix that zero time was accepted and stored as nextRunAt, and the schedule
// then fired on every tick. Both an active and an inactive schedule must be
// refused: an inactive one storing the zero time would fire the instant it
// was switched on.
func TestCreatingAScheduleWithAnImpossibleCronIsRefused(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	workflowID := server.createWorkflowAs(t, keys["acme"], "Impossible schedule")

	for _, active := range []bool{true, false} {
		recorder := server.call(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
			"workflowId": workflowID, "nodeId": "manual", "cron": "0 0 31 2 *", "active": active,
		})
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("active=%v: status = %d, want 422 (body: %s)", active, recorder.Code, recorder.Body)
		}
	}
}

// A refused cron expression is the cron field's problem and is worded for the
// person who typed it (FEAT-tjcr13): the schedule form puts errors[].location
// on its field, and the parser's own text — "expected 5 to 6 fields, found 4:
// [every day at 9]" — prints a Go slice at someone who wrote a sentence.
func TestARefusedCronIsLocatedOnTheCronFieldInWords(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	workflowID := server.createWorkflowAs(t, keys["acme"], "Worded schedule")

	for _, testCase := range []struct {
		cron string
		says string
	}{
		{"every day at 9", "needs 5 fields (minute, hour, day of month, month, day of week), or 6 with seconds first. This one has 4."},
		// The zone prefix is not a field, so it is not counted as one.
		{"TZ=Asia/Jakarta 0 9 * *", "This one has 4."},
		{"0 0 31 2 *", "never comes due"},
		{"0 99 * * *", "Cron expression is not valid: end of range (99) above maximum (23)"},
	} {
		recorder := server.call(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
			"workflowId": workflowID, "nodeId": "manual", "cron": testCase.cron, "active": true,
		})
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q: status = %d, want 422 (body: %s)", testCase.cron, recorder.Code, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.cron" {
			t.Fatalf("%q: errors = %+v, want one located at body.cron", testCase.cron, problem.Errors)
		}
		// The detail is the same sentence, so a client that reads only the
		// headline (the CLI envelope, an MCP tool result) is told as much.
		if problem.Errors[0].Message != problem.Detail {
			t.Errorf("%q: errors[0].message = %q, detail = %q, want one sentence", testCase.cron, problem.Errors[0].Message, problem.Detail)
		}
		if !strings.HasPrefix(problem.Detail, "Cron expression ") || !strings.Contains(problem.Detail, testCase.says) {
			t.Errorf("%q: detail = %q, want the field's label and %q", testCase.cron, problem.Detail, testCase.says)
		}
		if strings.Contains(problem.Detail, "[") {
			t.Errorf("%q: detail %q prints the parser's field list", testCase.cron, problem.Detail)
		}
	}
}

// The cron field's documentation says an expression is read in UTC unless it
// starts with a TZ= prefix, and that is the only zone the REST surface takes:
// the resource carries no timezone field, and shows the zone a workflow's
// Schedule Trigger took from the workflow's settings in that prefix too. A reference that said "evaluated in UTC" without the prefix sent a
// reader in Jakarta to write 02:00 for nine in the morning.
func TestAScheduleCronReadsInUTCUnlessItCarriesATimezonePrefix(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	workflowID := server.createWorkflowAs(t, keys["acme"], "Zoned schedule")

	nextRun := func(cron string) time.Time {
		t.Helper()
		recorder := server.call(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
			"workflowId": workflowID, "nodeId": "manual-" + cron, "cron": cron, "active": true,
		})
		if recorder.Code != http.StatusCreated {
			t.Fatalf("create %q: status = %d, want 201 (body: %s)", cron, recorder.Code, recorder.Body)
		}
		var created struct {
			NextRunAt time.Time `json:"nextRunAt"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode %q: %v", cron, err)
		}
		return created.NextRunAt.UTC()
	}

	if got := nextRun("0 9 * * *"); got.Hour() != 9 || got.Minute() != 0 {
		t.Errorf("a bare cron fires at %s, want 09:00 UTC", got.Format(time.RFC3339))
	}
	// Jakarta is UTC+7 all year, so nine there is two in the morning in UTC.
	if got := nextRun("TZ=Asia/Jakarta 0 9 * * *"); got.Hour() != 2 || got.Minute() != 0 {
		t.Errorf("a TZ=Asia/Jakarta cron fires at %s, want 02:00 UTC", got.Format(time.RFC3339))
	}
}

// The schedule dialog shows what a cron expression means before it is saved
// (FEAT-3t112f), and it must be the scheduler's reading: the first previewed
// time is the nextRunAt a schedule created from the same expression is given,
// and an expression create-schedule refuses is refused here in the same words.
func TestAPreviewedCronReadsAsTheSchedulerWillRunIt(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	workflowID := server.createWorkflowAs(t, keys["acme"], "Previewed schedule")
	previewPath := func(cron, extra string) string {
		return "/api/v1/schedules/preview?cron=" + url.QueryEscape(cron) + extra
	}

	const cron = "TZ=Asia/Jakarta 0 9 * * 1-5"
	preview := server.callJSON(t, http.MethodGet, previewPath(cron, ""), keys["acme"], nil, http.StatusOK)
	if preview["timezone"] != "Asia/Jakarta" {
		t.Errorf("timezone = %v, want Asia/Jakarta", preview["timezone"])
	}
	if preview["description"] != "At 09:00, Monday to Friday" {
		t.Errorf("description = %v, want the expression in words", preview["description"])
	}
	runs, _ := preview["nextRuns"].([]any)
	if len(runs) != 3 {
		t.Fatalf("nextRuns = %v, want the next three", preview["nextRuns"])
	}
	created := server.callJSON(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
		"workflowId": workflowID, "nodeId": "manual", "cron": cron, "active": true,
	}, http.StatusCreated)
	if created["nextRunAt"] != runs[0] {
		t.Errorf("a schedule created from the previewed cron is due at %v, the preview said %v", created["nextRunAt"], runs[0])
	}

	translated := server.callJSON(t, http.MethodGet, previewPath("*/5 * * * *", "&locale=id&count=1"), keys["acme"], nil, http.StatusOK)
	if translated["description"] != "Setiap 5 menit" || translated["timezone"] != "UTC" {
		t.Errorf("the Indonesian preview = %v in %v, want Setiap 5 menit in UTC", translated["description"], translated["timezone"])
	}
	if runs, _ := translated["nextRuns"].([]any); len(runs) != 1 {
		t.Errorf("count=1 returned %d times", len(runs))
	}

	for _, testCase := range []struct{ cron, says string }{
		{"every day at 9", "This one has 4."},
		{"0 0 31 2 *", "never comes due"},
		{"TZ=Mars/Olympus 0 9 * * *", "Cron expression is not valid"},
	} {
		recorder := server.call(t, http.MethodGet, previewPath(testCase.cron, ""), keys["acme"], nil)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q: status = %d, want 422 (body: %s)", testCase.cron, recorder.Code, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) != 1 || problem.Errors[0].Location != "query.cron" || !strings.Contains(problem.Detail, testCase.says) {
			t.Errorf("%q: problem = %+v, want one error at query.cron saying %q", testCase.cron, problem, testCase.says)
		}
	}
}

// The timezone picker offers what this endpoint lists, so every zone on it has
// to be one a schedule can actually be created in.
func TestEveryListedScheduleTimezoneIsAcceptedInACron(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")

	listed := server.callJSON(t, http.MethodGet, "/api/v1/schedules/timezones", keys["acme"], nil, http.StatusOK)
	zones, _ := listed["timezones"].([]any)
	if len(zones) == 0 || zones[0] != "UTC" {
		t.Fatalf("timezones = %v, want UTC first", zones)
	}
	// One request per zone would be several hundred; the scheduler package
	// checks every zone against the parser, and this checks the wire.
	last, _ := zones[len(zones)-1].(string)
	preview := server.callJSON(t, http.MethodGet, "/api/v1/schedules/preview?cron="+url.QueryEscape("TZ="+last+" 0 9 * * *"), keys["acme"], nil, http.StatusOK)
	if preview["timezone"] != last {
		t.Errorf("a cron in the listed zone %q previews in %v", last, preview["timezone"])
	}
}

// A Schedule node's row keeps the workflow's zone beside its expression, and
// the API shows the two as one, the way a caller writes them. Without the zone
// the dashboard showed 09:00 in Jakarta as 09:00 UTC, and pausing the schedule
// there and starting it again made it so.
func TestAScheduleNodesZoneSurvivesTheAPI(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		deps.Workflows = deps.Workflows.(*repository.GORMWorkflowStore).WithSchedules(scheduler.Extract(nodes.ScheduleType), scheduler.Next)
	}, "acme")
	workflowID := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["acme"], map[string]any{
		"schemaVersion": 1, "name": "Every morning", "settings": map[string]any{"timezone": "Asia/Jakarta"},
		"nodes": []any{
			map[string]any{"id": "schedule", "name": "Schedule", "type": "kilasflow.schedule", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0},
				"parameters": map[string]any{"rule": map[string]any{"interval": []any{
					map[string]any{"field": "days", "triggerAtHour": 9},
					// One that names a zone of its own, which could not be activated.
					map[string]any{"field": "cronExpression", "expression": "TZ=Europe/Paris 0 9 * * *"},
					map[string]any{"field": "weeks", "weeksInterval": 2, "triggerAtDay": []any{1}, "triggerAtHour": 9},
					map[string]any{"field": "days", "daysInterval": 2, "triggerAtHour": 9},
				}}}},
		},
		"connections": []any{},
	}, http.StatusCreated)["id"].(string)
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+workflowID+"/activate", keys["acme"], nil, http.StatusOK)

	list := func() []map[string]any {
		t.Helper()
		var schedules []map[string]any
		if err := json.Unmarshal(server.call(t, http.MethodGet, "/api/v1/schedules", keys["acme"], nil).Body.Bytes(), &schedules); err != nil {
			t.Fatalf("decode schedules: %v", err)
		}
		return schedules
	}
	before := list()
	if len(before) != 4 || before[0]["cron"] != "TZ=Asia/Jakarta 0 9 * * *" || before[1]["cron"] != "TZ=Europe/Paris 0 9 * * *" {
		t.Fatalf("schedules = %v, want each expression with its zone", before)
	}
	if _, said := before[0]["everyWeeks"]; said || before[2]["everyWeeks"] != float64(2) || before[2]["cron"] != "TZ=Asia/Jakarta 0 9 * * 1" {
		t.Errorf("schedules = %v, want only the third to say that it leaves weeks out", before)
	}
	if _, said := before[3]["everyWeeks"]; said || before[3]["everyDays"] != float64(2) || before[3]["cron"] != "TZ=Asia/Jakarta 0 9 */2 * *" {
		t.Errorf("schedules = %v, want the last to say that it runs every 2 days", before)
	}
	if before[2]["description"] != "At 09:00, Monday, every 2 weeks" || before[3]["description"] != "At 09:00, every 2 days" {
		t.Errorf("schedules = %v, want the words to say what is counted", before)
	}
	for _, schedule := range before {
		for _, active := range []bool{false, true} {
			server.callJSON(t, http.MethodPut, "/api/v1/schedules/"+schedule["id"].(string), keys["acme"],
				map[string]any{"cron": schedule["cron"], "active": active}, http.StatusOK)
		}
	}
	for index, schedule := range list() {
		if schedule["cron"] != before[index]["cron"] || schedule["nextRunAt"] != before[index]["nextRunAt"] || schedule["everyWeeks"] != before[index]["everyWeeks"] || schedule["everyDays"] != before[index]["everyDays"] {
			t.Errorf("after a pause the schedule is %v at %v, want %v at %v", schedule["cron"], schedule["nextRunAt"], before[index]["cron"], before[index]["nextRunAt"])
		}
	}
}

// A list of cron expressions says little to the person who has to find the one
// that runs at nine, so each comes with its words, in their language.
func TestTheScheduleListSaysEachOneInWords(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	workflowID := server.createWorkflowAs(t, keys["acme"], "Worded list")
	created := server.call(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
		"workflowId": workflowID, "nodeId": "manual", "cron": "TZ=Asia/Jakarta 0 9 * * 1-5", "active": true,
	})
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"description":"At 09:00, Monday to Friday"`) {
		t.Fatalf("create = %d %s, want the words", created.Code, created.Body)
	}
	for query, want := range map[string]string{"": "At 09:00, Monday to Friday", "?locale=id": "Pukul 09.00, Senin sampai Jumat"} {
		if listed := server.call(t, http.MethodGet, "/api/v1/schedules"+query, keys["acme"], nil); !strings.Contains(listed.Body.String(), `"description":"`+want+`"`) {
			t.Errorf("list%s = %s, want %q", query, listed.Body, want)
		}
	}
}
