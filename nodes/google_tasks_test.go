package nodes_test

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Google Tasks node and its tool form, run against a stub of the Tasks
// API. Not parallel: the API root is a package variable.

func newFakeTasks(t *testing.T) *fakeGoogle {
	t.Helper()
	fake := newFakeGoogle(t)
	t.Cleanup(nodes.SetGoogleTasksAPIRootForTest(fake.server.URL + "/tasks/v1"))
	return fake
}

func runTasks(t *testing.T, fake *fakeGoogle, zone string, parameters map[string]any) ([]workflow.Item, error) {
	t.Helper()
	executor := nodes.NewGoogleTasksExecutor(fake.policy())
	ir := workflow.IRNode{
		ID: "tasks", Name: "Tasks", Type: nodes.GoogleTasksNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.GoogleTasksCredentialType: "cred"},
	}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, fake.request(nodes.GoogleTasksCredentialType, zone))
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func echoTask(id string) func(call fakeGoogleCall) (int, any) {
	return func(call fakeGoogleCall) (int, any) {
		task := map[string]any{"kind": "tasks#task", "id": id}
		for key, value := range call.Body {
			task[key] = value
		}
		return http.StatusOK, task
	}
}

func TestGoogleTasksCreateSendsTheFieldsAndPlacement(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("POST /tasks/v1/lists/list-1/tasks", echoTask("t1"))

	items, err := runTasks(t, fake, "Asia/Jakarta", map[string]any{
		"resource": "task", "operation": "create",
		// An export may hold the list as a locator object.
		"task":  map[string]any{"__rl": true, "mode": "list", "value": "list-1", "cachedResultName": "Groceries"},
		"title": "Buy milk",
		"additionalFields": map[string]any{
			"notes": "Two litres", "dueDate": "2027-01-05", "status": "completed",
			"completed": "2027-01-04T18:30:00", "deleted": false,
			"parent": "t0", "previous": "t9",
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["id"] != "t1" {
		t.Fatalf("items = %#v", items)
	}
	calls := fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v", calls)
	}
	call := calls[0]
	if call.Token != "Bearer token" {
		t.Errorf("Authorization = %q", call.Token)
	}
	want := map[string]any{
		"title": "Buy milk", "notes": "Two litres", "status": "completed",
		// Google keeps the date alone, read from the UTC date of the
		// timestamp: the day as written goes at midnight UTC.
		"due":       "2027-01-05T00:00:00.000Z",
		"completed": "2027-01-04T18:30:00+07:00",
		"deleted":   false,
	}
	for key, value := range want {
		if call.Body[key] != value {
			t.Errorf("body[%s] = %#v, want %#v", key, call.Body[key], value)
		}
	}
	if len(call.Body) != len(want) {
		t.Errorf("body = %#v, want only %v", call.Body, want)
	}
	// Where the task goes is a query parameter of the insert, not a field.
	if call.Query.Get("parent") != "t0" || call.Query.Get("previous") != "t9" {
		t.Errorf("query = %v, want parent t0 and previous t9", call.Query)
	}
}

// A due date with its own offset keeps its own day, whatever the workflow's
// zone: 23:30 in Los Angeles on the 5th is the 5th, not the 6th in UTC.
func TestGoogleTasksDueDateKeepsTheDayItWasWrittenOn(t *testing.T) {
	for written, want := range map[string]string{
		"2027-01-05T23:30:00-08:00": "2027-01-05T00:00:00.000Z",
		"2027-01-05T00:30:00+09:00": "2027-01-05T00:00:00.000Z",
		"2027-01-05T00:30:00":       "2027-01-05T00:00:00.000Z",
	} {
		fake := newFakeTasks(t)
		fake.on("POST /tasks/v1/lists/@default/tasks", echoTask("t1"))
		if _, err := runTasks(t, fake, "Europe/Berlin", map[string]any{
			"operation": "create", "task": "@default", "title": "x", "additionalFields": map[string]any{"dueDate": written},
		}); err != nil {
			t.Fatalf("%s: Execute() error = %v", written, err)
		}
		if got := fake.recorded()[0].Body["due"]; got != want {
			t.Errorf("due for %s = %#v, want %s", written, got, want)
		}
	}
}

// Google keeps a due date as midnight UTC of its day, so "due on the 5th" has to
// find the tasks of the 5th on either side of Greenwich.
func TestGoogleTasksFiltersDueDatesByTheDayAsWritten(t *testing.T) {
	for _, zone := range []string{"America/New_York", "UTC", "Asia/Jakarta", "Pacific/Auckland"} {
		fake := newFakeTasks(t)
		fake.on("GET /tasks/v1/lists/@default/tasks", pagedTasks(1))
		if _, err := runTasks(t, fake, zone, map[string]any{
			"operation": "getAll", "task": "@default", "additionalFields": map[string]any{"dueMin": "2027-01-05", "dueMax": "2027-01-06T00:00:00"},
		}); err != nil {
			t.Fatalf("%s: %v", zone, err)
		}
		from, fromErr := time.Parse(time.RFC3339, fake.recorded()[0].Query.Get("dueMin"))
		to, toErr := time.Parse(time.RFC3339, fake.recorded()[0].Query.Get("dueMax"))
		if fromErr != nil || toErr != nil {
			t.Fatalf("%s: query = %v", zone, fake.recorded()[0].Query)
		}
		for day, want := range map[int]bool{4: false, 5: true, 6: false} {
			due := time.Date(2027, 1, day, 0, 0, 0, 0, time.UTC)
			if got := due.After(from) && due.Before(to); got != want {
				t.Errorf("%s: a task due on the %dth is listed: %v, want %v (%s to %s)", zone, day, got, want, from, to)
			}
		}
	}
}

// A schedule that runs at six in the morning in Jakarta asks for what is due from
// {{ $now }} on, and that is still yesterday in UTC.
func TestGoogleTasksTakesADueBoundWithATimeAsTheMoment(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("GET /tasks/v1/lists/@default/tasks", pagedTasks(1))
	if _, err := runTasks(t, fake, "Asia/Jakarta", map[string]any{
		"operation": "getAll", "task": "@default", "additionalFields": map[string]any{"dueMin": "2027-01-05T06:00:00"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := fake.recorded()[0].Query.Get("dueMin"); got != "2027-01-05T06:00:00+07:00" {
		t.Errorf("dueMin = %s, want the moment", got)
	}
}

func TestGoogleTasksGetReadsTheTaskByID(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("GET /tasks/v1/lists/list-1/tasks/t 1", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"id": "t 1", "title": "Call Ada"}
	})
	items, err := runTasks(t, fake, "UTC", map[string]any{"operation": "get", "task": "list-1", "taskId": "t 1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["title"] != "Call Ada" {
		t.Fatalf("items = %#v", items)
	}
	if call := fake.recorded()[0]; call.Method != http.MethodGet || len(call.Body) != 0 {
		t.Errorf("call = %#v, want a GET with no body", call)
	}
}

// pagedTasks answers tasks.list in pages of the size asked for, numbering the
// tasks, until total have been listed.
func pagedTasks(total int) func(call fakeGoogleCall) (int, any) {
	return func(call fakeGoogleCall) (int, any) {
		start, _ := strconv.Atoi(call.Query.Get("pageToken"))
		size, _ := strconv.Atoi(call.Query.Get("maxResults"))
		items := make([]any, 0, size)
		for index := start; index < start+size && index < total; index++ {
			items = append(items, map[string]any{"id": "t" + strconv.Itoa(index)})
		}
		answer := map[string]any{"kind": "tasks#tasks", "items": items}
		if start+size < total {
			answer["nextPageToken"] = strconv.Itoa(start + size)
		}
		return http.StatusOK, answer
	}
}

func TestGoogleTasksGetManyPagesUpToTheLimit(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("GET /tasks/v1/lists/list-1/tasks", pagedTasks(500))

	items, err := runTasks(t, fake, "Asia/Jakarta", map[string]any{
		"operation": "getAll", "task": "list-1", "limit": 150.0,
		"additionalFields": map[string]any{
			"showCompleted": false, "showHidden": true, "dueMin": "2027-01-01", "updatedMin": "2026-12-01T08:00:00Z",
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 150 || items[149].JSON["id"] != "t149" {
		t.Fatalf("listed %d tasks, want the first 150", len(items))
	}
	calls := fake.recorded()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want two pages", len(calls))
	}
	first, second := calls[0].Query, calls[1].Query
	if first.Get("maxResults") != "100" || first.Get("pageToken") != "" {
		t.Errorf("first page query = %v, want a full page and no token", first)
	}
	if second.Get("maxResults") != "50" || second.Get("pageToken") != "100" {
		t.Errorf("second page query = %v, want the 50 left, from the token", second)
	}
	for _, query := range []map[string][]string{first, second} {
		got := func(key string) string {
			if values := query[key]; len(values) == 1 {
				return values[0]
			}
			return ""
		}
		if got("showCompleted") != "false" || got("showHidden") != "true" || got("showDeleted") != "false" {
			t.Errorf("flags = %v, want showCompleted=false showHidden=true showDeleted=false on every page", query)
		}
		if got("dueMin") != "2026-12-31T23:59:59Z" || got("updatedMin") != "2026-12-01T08:00:00Z" {
			t.Errorf("bounds = %s / %s", got("dueMin"), got("updatedMin"))
		}
	}
}

// A limit that an expression works out to nothing gave fifty results, or twenty
// tasks. Typed into a saved node it still is the default.
func TestAGoogleGetManyRefusesALimitThatIsNone(t *testing.T) {
	gmail := newFakeGmail(t, map[string]string{"GET /users/me/messages": `{"resultSizeEstimate":0}`})
	lists := map[string]func(parameters map[string]any) error{
		"Gmail": func(parameters map[string]any) error {
			_, err := gmail.try(parameters, workflow.Item{}, nil)
			return err
		},
		"Calendar": func(parameters map[string]any) error {
			fake := newFakeCalendar(t)
			fake.on("GET /calendar/v3/calendars/primary/events", func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
			parameters["calendar"] = "primary"
			_, err := runCalendar(t, fake, "", parameters)
			return err
		},
		"Tasks": func(parameters map[string]any) error {
			fake := newFakeTasks(t)
			fake.on("GET /tasks/v1/lists/@default/tasks", pagedTasks(1))
			parameters["task"] = "@default"
			_, err := runTasks(t, fake, "", parameters)
			return err
		},
		"Drive": func(parameters map[string]any) error {
			fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files": `{"files":[]}`})
			parameters["operation"] = "search"
			_, err := fake.try(parameters, workflow.Item{}, nil)
			return err
		},
		"Slack": func(parameters map[string]any) error {
			stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"ok":true,"members":[]}` })
			parameters["resource"], parameters["operation"] = "user", "getAll"
			request := engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})}}
			_, err := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL).Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), request)
			return err
		},
	}
	worked := func(text string) any { return map[string]any{"mode": "expression", "value": "{{ " + text + " }}"} }
	for name, list := range lists {
		for _, test := range []struct {
			limit, returnAll any
			refused          bool
		}{
			{worked("0"), nil, true}, {worked("-1"), nil, true}, {worked("'many'"), nil, true}, {worked("0"), true, false},
			{worked("null"), nil, false}, {worked("5"), nil, false}, {worked("'5'"), nil, false}, {worked("$json.none"), nil, false},
			{0.0, nil, false}, {-1.0, nil, false}, {nil, nil, false}, {"", nil, false}, {5.0, nil, false},
		} {
			err := list(map[string]any{"operation": "getAll", "limit": test.limit, "returnAll": test.returnAll})
			if refused := err != nil && strings.Contains(err.Error(), "Limit must be"); refused != test.refused || (err != nil) != refused {
				t.Errorf("%s, limit %#v, return all %v: error %v, want it refused %v", name, test.limit, test.returnAll, err, test.refused)
			}
		}
	}
}

func TestGoogleTasksGetManyReturnAllReadsEveryPageAndDefaultsTheFlags(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("GET /tasks/v1/lists/@default/tasks", pagedTasks(230))

	items, err := runTasks(t, fake, "UTC", map[string]any{"operation": "getAll", "task": "@default", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 230 {
		t.Fatalf("listed %d tasks, want all 230", len(items))
	}
	calls := fake.recorded()
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want three pages", len(calls))
	}
	query := calls[0].Query
	// Done tasks are listed and hidden or deleted ones are not, sent outright
	// rather than left to Google's defaults.
	if query.Get("showCompleted") != "true" || query.Get("showHidden") != "false" || query.Get("showDeleted") != "false" {
		t.Errorf("flags = %v", query)
	}
	if query.Has("dueMin") || query.Has("completedMax") {
		t.Errorf("query = %v, want no bound that was not set", query)
	}

	// Without Return All or a limit, n8n's default of 20 applies.
	fake = newFakeTasks(t)
	fake.on("GET /tasks/v1/lists/@default/tasks", pagedTasks(230))
	items, err = runTasks(t, fake, "UTC", map[string]any{"operation": "getAll", "task": "@default"})
	if err != nil || len(items) != 20 || fake.recorded()[0].Query.Get("maxResults") != "20" {
		t.Fatalf("default limit: %d items, %v, query %v", len(items), err, fake.recorded()[0].Query)
	}
}

func TestGoogleTasksUpdatePatchesTheFieldsAndMovesAfterASibling(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("PATCH /tasks/v1/lists/list-1/tasks/t1", func(call fakeGoogleCall) (int, any) {
		task := map[string]any{"id": "t1", "parent": "p1"}
		for key, value := range call.Body {
			task[key] = value
		}
		return http.StatusOK, task
	})
	fake.on("POST /tasks/v1/lists/list-1/tasks/t1/move", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"id": "t1", "parent": "p1", "position": "00000000000000000002", "title": "Renamed"}
	})

	items, err := runTasks(t, fake, "UTC", map[string]any{
		"operation": "update", "task": "list-1", "taskId": "t1",
		"updateFields": map[string]any{"title": "Renamed", "status": "needsAction", "notes": "", "previous": "t0"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 {
		t.Fatalf("calls = %#v, want a patch and a move", calls)
	}
	patch := calls[0]
	// An emptied note is left out, as n8n leaves it, so the task keeps the
	// notes it had.
	if patch.Body["title"] != "Renamed" || patch.Body["status"] != "needsAction" || len(patch.Body) != 2 {
		t.Errorf("patch body = %#v, want the title and status alone", patch.Body)
	}
	if _, sent := patch.Body["previous"]; sent || len(patch.Query) != 0 {
		t.Errorf("patch = %#v, want the placement left to the move", patch)
	}
	move := calls[1]
	if move.Query.Get("previous") != "t0" || move.Query.Get("parent") != "p1" {
		t.Errorf("move query = %v, want after t0 under the same parent", move.Query)
	}
	if len(items) != 1 || items[0].JSON["position"] != "00000000000000000002" {
		t.Errorf("items = %#v, want the task as moved", items)
	}
}

func TestGoogleTasksUpdateWithoutAPlacementMakesOneCall(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("PATCH /tasks/v1/lists/list-1/tasks/t1", echoTask("t1"))
	if _, err := runTasks(t, fake, "UTC", map[string]any{
		"operation": "update", "task": "list-1", "taskId": "t1", "updateFields": map[string]any{"deleted": true},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 1 || calls[0].Body["deleted"] != true || len(calls[0].Body) != 1 {
		t.Fatalf("calls = %#v, want one patch marking the task deleted", calls)
	}
}

// Fields left empty, as an expression that comes out blank leaves them, keep
// what the task has: nothing is sent for them, and a patch that has nothing
// left to send is still one call that answers the task as it stands.
func TestGoogleTasksUpdateLeavesEmptyFieldsAsTheyAre(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("PATCH /tasks/v1/lists/list-1/tasks/t1", echoTask("t1"))
	if _, err := runTasks(t, fake, "UTC", map[string]any{
		"operation": "update", "task": "list-1", "taskId": "t1",
		"updateFields": map[string]any{"title": "", "notes": "", "status": "completed"},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 1 || calls[0].Body["status"] != "completed" || len(calls[0].Body) != 1 {
		t.Fatalf("calls = %#v, want one patch with only the status", calls)
	}
}

// A move that fails after the patch says the fields were saved, so the
// author does not run the update again thinking nothing changed.
func TestGoogleTasksUpdateSaysTheFieldsWereSavedWhenTheMoveFails(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("PATCH /tasks/v1/lists/list-1/tasks/t1", echoTask("t1"))
	fake.on("POST /tasks/v1/lists/list-1/tasks/t1/move", func(fakeGoogleCall) (int, any) {
		return http.StatusBadRequest, map[string]any{"error": map[string]any{"code": 400, "message": "Invalid previous task."}}
	})
	_, err := runTasks(t, fake, "UTC", map[string]any{
		"operation": "update", "task": "list-1", "taskId": "t1",
		"updateFields": map[string]any{"title": "Renamed", "previous": "nope"},
	})
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Action != "tasks.move" {
		t.Fatalf("error = %v, want the tasks.move refusal kept", err)
	}
	if !strings.Contains(err.Error(), "fields were saved") || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("error = %q, want it to say the patch was saved and name the task it was to follow", err)
	}
	if calls := fake.recorded(); len(calls) != 2 || calls[0].Body["title"] != "Renamed" {
		t.Errorf("calls = %#v, want the patch then the move", calls)
	}
}

// A service that hands back the page it was asked for as the next one would
// keep a Return All going forever; the node stops and says so.
func TestGoogleTasksGetManyStopsWhenTheNextPageRepeats(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("GET /tasks/v1/lists/list-1/tasks", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "t"}}, "nextPageToken": "same"}
	})
	_, err := runTasks(t, fake, "UTC", map[string]any{"operation": "getAll", "task": "list-1", "returnAll": true})
	if err == nil || !strings.Contains(err.Error(), "same next page twice") {
		t.Fatalf("error = %v, want the repeated page named", err)
	}
	if calls := fake.recorded(); len(calls) != 2 {
		t.Errorf("calls = %d, want the first page and the repeat only", len(calls))
	}
}

func TestGoogleTasksDeleteAnswersSuccess(t *testing.T) {
	fake := newFakeTasks(t)
	fake.on("DELETE /tasks/v1/lists/list-1/tasks/t1", func(fakeGoogleCall) (int, any) { return http.StatusNoContent, nil })
	items, err := runTasks(t, fake, "UTC", map[string]any{"operation": "delete", "task": "list-1", "taskId": "t1"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["success"] != true || len(items[0].JSON) != 1 {
		t.Fatalf("items = %#v, want {success: true}", items)
	}
}

// A refusal names the service, the call and the status, with what to look at.
func TestGoogleTasksNamesARefusal(t *testing.T) {
	for status, hint := range map[int]string{
		http.StatusNotFound:     "Nothing with that ID exists",
		http.StatusUnauthorized: "Connect again",
	} {
		fake := newFakeTasks(t)
		fake.on("GET /tasks/v1/lists/list-1/tasks/gone", func(fakeGoogleCall) (int, any) {
			return status, map[string]any{"error": map[string]any{"code": status, "message": "Requested entity was not found."}}
		})
		_, err := runTasks(t, fake, "UTC", map[string]any{"operation": "get", "task": "list-1", "taskId": "gone"})
		var refusal *nodes.GoogleAPIError
		if !errors.As(err, &refusal) || refusal.Status != status || refusal.Service != "Google Tasks" || refusal.Action != "tasks.get" {
			t.Fatalf("%d: error = %v, want a Google Tasks refusal of tasks.get", status, err)
		}
		if !strings.Contains(err.Error(), "Requested entity was not found.") || !strings.Contains(err.Error(), hint) {
			t.Errorf("%d: error = %q, want Google's message and %q", status, err, hint)
		}
	}
}

// What the node refuses, it refuses before anything is sent.
func TestGoogleTasksRefusesAnIncompleteCallBeforeSendingIt(t *testing.T) {
	fake := newFakeTasks(t)
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"no task list":       {map[string]any{"operation": "get", "taskId": "t1"}, "task list is required"},
		"blank task list":    {map[string]any{"operation": "get", "task": "  ", "taskId": "t1"}, "task list is required"},
		"no task ID":         {map[string]any{"operation": "get", "task": "list-1"}, "task ID is required"},
		"no task ID: update": {map[string]any{"operation": "update", "task": "list-1"}, "task ID is required"},
		"no task ID: delete": {map[string]any{"operation": "delete", "task": "list-1", "taskId": ""}, "task ID is required"},
		"no title":           {map[string]any{"operation": "create", "task": "list-1", "title": " "}, "title is required"},
		"dot task":           {map[string]any{"operation": "delete", "task": "list-1", "taskId": ".."}, "is not a task ID"},
		"dot list":           {map[string]any{"operation": "getAll", "task": "."}, "is not a task list ID"},
		"unknown status": {map[string]any{"operation": "create", "task": "list-1", "title": "x",
			"additionalFields": map[string]any{"status": "done"}}, `status "done"`},
		"bad due date": {map[string]any{"operation": "create", "task": "list-1", "title": "x",
			"additionalFields": map[string]any{"dueDate": "next tuesday"}}, "dueDate"},
		"unknown operation": {map[string]any{"operation": "clear", "task": "list-1"}, "does not implement task: clear"},
		"unknown resource":  {map[string]any{"resource": "taskList", "operation": "getAll", "task": "list-1"}, "does not implement taskList: getAll"},
	} {
		_, err := runTasks(t, fake, "UTC", test.parameters)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want it to say %q", name, err, test.want)
		}
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Google was called: %#v", calls)
	}

	definition := workspaceToolNode(t, nodes.GoogleTasksNodeType)
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": "clear"}}); err == nil || !strings.Contains(err.Error(), "clear") {
		t.Errorf("Validate(clear) = %v, want the operation named", err)
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": formExpression("{{ $json.op }}")}}); err != nil {
		t.Errorf("Validate(an operation from data) = %v, want it left to the run", err)
	}
	for _, operation := range []string{"create", "get", "getAll", "update", "delete"} {
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": operation}}); err != nil {
			t.Errorf("Validate(%s) = %v", operation, err)
		}
	}
}

// --- The tool form --------------------------------------------------------------

func TestTheGoogleTasksToolKeepsItsKindOfCallAndFieldsTheAuthors(t *testing.T) {
	tool := workspaceToolNode(t, nodes.GoogleTasksToolNodeType)
	accepted := map[string]map[string]any{
		"a create the model fills": {
			"toolDescription": "Adds a to-do.", "operation": "create", "task": modelValue("list", "the task list"),
			"title": modelValue("title", "what to do"),
			"additionalFields": map[string]any{
				"dueDate": modelValue("due", "the day it is due"), "notes": modelValue("notes", ""),
			},
		},
		"an update the model fills": {
			"toolDescription": "Ticks a to-do off.", "operation": "update", "task": "@default",
			"taskId":       modelValue("task", "the task ID"),
			"updateFields": map[string]any{"status": modelValue("status", "needsAction or completed")},
		},
		"a listing with the model's window": {
			"toolDescription": "Lists to-dos.", "operation": "getAll", "task": "@default",
			"returnAll":        modelValue("all", "whether to list every task"),
			"additionalFields": map[string]any{"dueMax": modelValue("before", ""), "showCompleted": false},
		},
	}
	for name, parameters := range accepted {
		if err := tool.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%s) = %v", name, err)
		}
	}
	model := formExpression("{{ $fromAI('fields', '', 'json') }}")
	for key, parameters := range map[string]map[string]any{
		"operation":        {"operation": formExpression("{{ $fromAI('operation') }}"), "task": "@default"},
		"resource":         {"resource": formExpression("{{ $json.resource }}"), "task": "@default"},
		"updateFields":     {"operation": "update", "task": "@default", "taskId": "t1", "updateFields": model},
		"additionalFields": {"operation": "create", "task": "@default", "title": "x", "additionalFields": "={{ $json.fields }}"},
	} {
		parameters["toolDescription"] = "A tool."
		err := tool.Validate(workflow.Node{Parameters: parameters})
		var refusal *nodes.ToolFormParameterError
		if !errors.As(err, &refusal) || refusal.Key != key {
			t.Errorf("Validate(model in %s) = %v, want a refusal naming it", key, err)
		}
	}
}

// The executor refuses a tool call whose kind of call is not the author's,
// before anything reaches Google; the same node run as a step may choose its
// operation from data.
func TestTheGoogleTasksExecutorRefusesAToolCallWhoseKindIsNotTheAuthors(t *testing.T) {
	fake := newFakeTasks(t)
	request := fake.request(nodes.GoogleTasksCredentialType, "UTC")
	request.FromAIArguments = map[string]any{"kind": "delete"}
	for key, parameters := range map[string]map[string]any{
		"operation":    {"operation": formExpression("{{ $fromAI('kind') }}"), "task": "@default", "taskId": "t1"},
		"updateFields": {"operation": "update", "task": "@default", "taskId": "t1", "updateFields": formExpression("{{ $fromAI('kind', '', 'json') }}")},
	} {
		_, err := nodes.NewGoogleTasksExecutor(fake.policy()).Execute(context.Background(), workflow.IRNode{
			ID: "n", Name: "Tool", Parameters: parameters, Credentials: map[string]string{nodes.GoogleTasksCredentialType: "cred"},
		}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: Execute() error = %v, want a refusal naming it", key, err)
		}
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Google was called before the refusal: %#v", calls)
	}
	fake.on("DELETE /tasks/v1/lists/@default/tasks/t1", func(fakeGoogleCall) (int, any) { return http.StatusNoContent, nil })
	if _, err := nodes.NewGoogleTasksExecutor(fake.policy()).Execute(context.Background(), workflow.IRNode{
		ID: "n", Name: "Step", Parameters: map[string]any{"operation": formExpression("{{ $json.kind }}"), "task": "@default", "taskId": "t1"},
		Credentials: map[string]string{nodes.GoogleTasksCredentialType: "cred"},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"kind": "delete"}}}}, fake.request(nodes.GoogleTasksCredentialType, "UTC")); err != nil {
		t.Fatalf("step Execute() error = %v", err)
	}
}

type tasksAgentRig struct {
	fake    *fakeGoogle
	model   *recordingModel
	harness formHarness
	creds   credentialMap
}

func newTasksAgentRig(t *testing.T, bodies ...string) *tasksAgentRig {
	t.Helper()
	fake := newFakeTasks(t)
	model := newRecordingModel(t, bodies...)
	return &tasksAgentRig{
		fake: fake, model: model, harness: newFormHarness(t, allowing(model.server, fake.server)),
		creds: credentialMap{
			"cred-key": modelCredential(),
			"cred-tasks": {
				ID: "cred-tasks", Name: "Google", Type: nodes.GoogleTasksCredentialType,
				Fields: map[string]string{"access_token": "token"}, AllowedDomains: []string{httptestHost(fake.server.URL)},
			},
		},
	}
}

func (rig *tasksAgentRig) run(t *testing.T, name string, parameters map[string]any) {
	t.Helper()
	tool := rig.harness.descriptor(t, nodes.GoogleTasksToolNodeType, workflow.V(1), name, parameters,
		map[string]string{nodes.GoogleTasksCredentialType: "cred-tasks"})
	if _, err := runFormAgent(t, rig.harness.agent, rig.model, []workflow.Item{tool}, rig.creds); err != nil {
		t.Fatalf("agent Execute() error = %v\ncalls: %#v", err, rig.fake.recorded())
	}
}

// The model's list, title and due day reach Google as the values they are:
// the list in the path, the title as text that is never evaluated.
func TestTheGoogleTasksToolCreatesTheTaskTheModelDescribes(t *testing.T) {
	rig := newTasksAgentRig(t,
		toolCall("Add_Todo", map[string]any{"list": "list-1", "title": modelTemplate, "due": "2027-01-05"}),
		assistantAnswer("added"),
	)
	rig.fake.on("POST /tasks/v1/lists/list-1/tasks", echoTask("new1"))
	rig.run(t, "Add Todo", map[string]any{
		"toolDescription": "Adds a to-do.", "operation": "create",
		"task": modelValue("list", "the task list ID"), "title": modelValue("title", "what to do"),
		"additionalFields": map[string]any{"dueDate": modelValue("due", "the day it is due"), "status": "needsAction"},
	})

	calls := rig.fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v, want one insert", calls)
	}
	body := calls[0].Body
	if body["title"] != modelTemplate || strings.Contains(calls[0].Path+calls[0].Query.Encode(), secretValue) {
		t.Errorf("title = %#v, want the model's text as it was sent", body["title"])
	}
	if body["due"] != "2027-01-05T00:00:00.000Z" || body["status"] != "needsAction" {
		t.Errorf("body = %#v", body)
	}
	if turns := rig.model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "new1") {
		t.Errorf("tool turns = %v, want the created task", turns)
	}
}

// A task ID the model sends that would climb out of the task's path is
// refused before anything is sent, and the model reads why.
func TestTheGoogleTasksToolRefusesADotSegmentTaskFromTheModel(t *testing.T) {
	rig := newTasksAgentRig(t,
		toolCall("Remove_Todo", map[string]any{"task": ".."}),
		assistantAnswer("could not"),
	)
	rig.run(t, "Remove Todo", map[string]any{
		"toolDescription": "Removes a to-do.", "operation": "delete", "task": "@default",
		"taskId": modelValue("task", "the task ID"),
	})
	if calls := rig.fake.recorded(); len(calls) != 0 {
		t.Fatalf("Google was called: %#v", calls)
	}
	if turns := rig.model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "task ID") {
		t.Errorf("tool turns = %v, want the refusal the model reads", turns)
	}
}

var _ engine.Executor = (*nodes.GoogleTasksExecutor)(nil)
