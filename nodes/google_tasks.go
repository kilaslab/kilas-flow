package nodes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Tasks node. Its resource, operation and parameter keys are the
// ones an n8n export uses (resource task; the task list under `task`, the task
// under `taskId`), so an imported workflow runs as written. The calls are
// Google Tasks API v1, made through the guarded Google client.
const (
	GoogleTasksExecutorID = "core.googleTasks"
	GoogleTasksNodeType   = "kilasflow.googleTasks"
	// GoogleTasksCredentialType is n8n's ID for the credential.
	GoogleTasksCredentialType = "googleTasksOAuth2Api"

	googleTasksAPIBase = "https://tasks.googleapis.com/tasks/v1"
	// tasksPageSize is the most tasks.list answers in one page, and
	// tasksMaxPages bounds a Return All read.
	tasksPageSize = 100
	tasksMaxPages = 100
	// tasksDefaultLimit is how many tasks Get Many answers without Return All.
	tasksDefaultLimit = 20
)

// tasksAPIRoot is a variable only so a test can aim it at a stub.
var tasksAPIRoot = googleTasksAPIBase

var googleTasksAPI = googleService{name: "Google Tasks", credentialType: GoogleTasksCredentialType}

// googleTasksOperations are the operations the node runs on its one resource.
var googleTasksOperations = map[string]bool{"create": true, "get": true, "getAll": true, "update": true, "delete": true}

// GoogleTasksSupports reports whether the node runs a resource and operation.
// The importer's list is kept equal to this one by a test.
func GoogleTasksSupports(resource, operation string) bool {
	return resource == "task" && googleTasksOperations[operation]
}

// tasksStatusOptions are the two states Google keeps for a task.
func tasksStatusOptions() []node.PropertyOption {
	return []node.PropertyOption{{Label: "To do", Value: "needsAction"}, {Label: "Done", Value: "completed"}}
}

// tasksFields are the task fields a create's Additional Fields and an
// update's Update Fields offer. A create may also place the task under a
// parent; an update may rename it.
func tasksFields(update bool) []node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{Key: "notes", Label: "Notes", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}},
		{Key: "dueDate", Label: "Due date", Kind: node.PropertyDateTime,
			Description: "The day the task is due. Google keeps the date only, so any time of day is dropped; a value without an offset is read in the workflow's time zone."},
		{Key: "status", Label: "Status", Kind: node.PropertyOptions, Options: tasksStatusOptions()},
		{Key: "completed", Label: "Completed at", Kind: node.PropertyDateTime,
			Description: "When the task was done. Set Status to Done as well."},
		{Key: "deleted", Label: "Deleted", Kind: node.PropertyBoolean, Default: false,
			Description: "Marks the task as deleted without removing it."},
		{Key: "previous", Label: "After task", Kind: node.PropertyString,
			Description: "The ID of the sibling task this one goes after. Empty puts it first among its siblings."},
	}
	if update {
		return append([]node.PropertyDefinition{{Key: "title", Label: "Title", Kind: node.PropertyString}}, fields...)
	}
	return append(fields, node.PropertyDefinition{Key: "parent", Label: "Parent task", Kind: node.PropertyString,
		Description: "The ID of the task this one becomes a subtask of."})
}

// tasksListFilters are Get Many's filters, which n8n keeps under Additional
// Fields beside a create's fields.
func tasksListFilters() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{Key: "showCompleted", Label: "Include done tasks", Kind: node.PropertyBoolean, Default: true,
			Description: "Get many: list the tasks marked done."},
		{Key: "showHidden", Label: "Include hidden tasks", Kind: node.PropertyBoolean, Default: false,
			Description: "Get many: list done tasks that were cleared from view, including those marked done in Google's own apps."},
		{Key: "showDeleted", Label: "Include deleted tasks", Kind: node.PropertyBoolean, Default: false,
			Description: "Get many: list the tasks marked deleted."},
		{Key: "dueMin", Label: "Due on or after", Kind: node.PropertyDateTime, Description: "Get many: the earliest due date listed. Give a day without a time, or {{ $today }}."},
		{Key: "dueMax", Label: "Due before", Kind: node.PropertyDateTime, Description: "Get many: list only tasks due before this."},
		{Key: "completedMin", Label: "Done on or after", Kind: node.PropertyDateTime, Description: "Get many: the earliest completion listed."},
		{Key: "completedMax", Label: "Done before", Kind: node.PropertyDateTime, Description: "Get many: list only tasks done before this."},
		{Key: "updatedMin", Label: "Changed on or after", Kind: node.PropertyDateTime, Description: "Get many: list only tasks changed since this."},
	}
}

func googleTasksNode() node.Definition {
	shownFor := calendarShownFor
	return node.Definition{
		Type:        GoogleTasksNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Tasks",
		Description: "Adds, reads, lists, changes and removes the tasks of a Google Tasks list.",
		Category:    "Productivity",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:list-checks"},
		IconColor:   "#4285f4",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: googleCredentials(GoogleTasksCredentialType),
		Parameters: []node.PropertyDefinition{
			googleAuthentication(googleAuthAsUser),
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "task",
				Options: []node.PropertyOption{{Label: "Task", Value: "task"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "create",
				Options: []node.PropertyOption{
					{Label: "Create", Value: "create"},
					{Label: "Delete", Value: "delete"},
					{Label: "Get", Value: "get"},
					{Label: "Get many", Value: "getAll"},
					{Label: "Update", Value: "update"},
				},
			},
			{
				Key: "task", Label: "Task list", Kind: node.PropertyString, Required: true, Default: "@default",
				Description: "The ID of the task list. @default is the signed-in account's own default list.",
			},
			{
				Key: "title", Label: "Title", Kind: node.PropertyString, Required: true,
				VisibleWhen: shownFor("create"),
			},
			{
				Key: "taskId", Label: "Task ID", Kind: node.PropertyString, Required: true,
				VisibleWhen: shownFor("get", "update", "delete"),
			},
			{
				// n8n keeps a create's fields and Get Many's filters under the
				// one key; which apply is the operation's.
				Key: "additionalFields", Label: "Additional fields", Kind: node.PropertyCollection,
				VisibleWhen: shownFor("create", "getAll"),
				Fields:      append(tasksFields(false), tasksListFilters()...),
			},
			{
				Key: "updateFields", Label: "Update fields", Kind: node.PropertyCollection,
				VisibleWhen: shownFor("update"),
				Fields:      tasksFields(true),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: shownFor("getAll"),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: tasksDefaultLimit,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "getAll"}, {Key: "returnAll", Equals: false}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleTasksExecutorID,
		Validate:       validateGoogleTasks,
	}
}

func validateGoogleTasks(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource := strings.TrimSpace(textValue(n.Parameters["resource"], "task"))
	operation := strings.TrimSpace(textValue(n.Parameters["operation"], "create"))
	if !GoogleTasksSupports(resource, operation) {
		return fmt.Errorf("the Google Tasks node does not implement %s: %s; it creates, gets, lists, updates and deletes tasks", resource, operation)
	}
	return nil
}

// GoogleTasksExecutor runs the Google Tasks node.
type GoogleTasksExecutor struct {
	google *GoogleClient
}

// NewGoogleTasksExecutor builds the node over the egress policy.
func NewGoogleTasksExecutor(policy safehttp.Policy) *GoogleTasksExecutor {
	return &GoogleTasksExecutor{google: NewGoogleClient(policy)}
}

func (executor *GoogleTasksExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.FromAIArguments != nil {
		// Run as an agent's tool form: refused before anything is sent to Google.
		if err := refuseWorkspaceToolRun(GoogleTasksToolNodeType, ir); err != nil {
			return nil, err
		}
	}
	return workspaceItems(ctx, withoutALimitOfNothing(ir), input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		run := &tasksRun{executor: executor, ctx: ctx, request: request, ir: resolved}
		produced, err := run.execute()
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

// tasksRun is one item's call.
type tasksRun struct {
	executor *GoogleTasksExecutor
	ctx      context.Context
	request  engine.Request
	ir       workflow.IRNode
}

func (run *tasksRun) errorf(format string, args ...any) error {
	return fmt.Errorf("node %q: %s", run.ir.Name, fmt.Sprintf(format, args...))
}

func (run *tasksRun) call(action, method, rawURL string, query url.Values, body any, dest any) error {
	return googleTasksAPI.call(run.ctx, run.executor.google, run.request, run.ir, action, method, rawURL, query, body, dest)
}

func (run *tasksRun) execute() ([]workflow.Item, error) {
	resource, operation := chatOperation(run.ir, "task", "create")
	if !GoogleTasksSupports(resource, operation) {
		return nil, unsupportedChatOperation(run.ir, "Google Tasks", resource, operation)
	}
	// An export names the list as n8n's picker stored it: a plain ID, or a
	// locator object whose value is the ID.
	listID := locatorValue(run.ir.Parameters["task"])
	if listID == "" {
		return nil, run.errorf("the task list is required: its ID, or @default for the account's own list")
	}
	if err := checkGooglePathID("task list ID", listID); err != nil {
		return nil, run.errorf("%v", err)
	}
	switch operation {
	case "create":
		return run.create(listID)
	case "get":
		return run.get(listID)
	case "getAll":
		return run.list(listID)
	case "update":
		return run.update(listID)
	default:
		return run.delete(listID)
	}
}

func tasksURL(listID string) string {
	return tasksAPIRoot + "/lists/" + url.PathEscape(listID) + "/tasks"
}

func taskURL(listID, taskID string) string {
	return tasksURL(listID) + "/" + url.PathEscape(taskID)
}

func (run *tasksRun) taskID() (string, error) {
	taskID := locatorValue(run.ir.Parameters["taskId"])
	if taskID == "" {
		return "", run.errorf("the task ID is required")
	}
	if err := checkGooglePathID("task ID", taskID); err != nil {
		return "", run.errorf("%v", err)
	}
	return taskID, nil
}

// location is the zone a date without an offset is read in: the workflow's.
func (run *tasksRun) location() (*time.Location, error) {
	location, _, err := workflowLocation("", run.request.Workflow.Timezone)
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	return location, nil
}

// taskBody writes the fields a collection holds into a task resource. Google
// keeps only the date of a due date, and reads it from the timestamp's UTC
// date, so the day as written is sent at midnight UTC: 5 January in Jakarta
// stays 5 January rather than becoming the 4th.
func (run *tasksRun) taskBody(fields map[string]any, body map[string]any, location *time.Location) error {
	// Empty notes are left out, as n8n does, so an update that lists Notes
	// with nothing in it keeps the notes the task had.
	if notes := textValue(fields["notes"], ""); notes != "" {
		body["notes"] = notes
	}
	switch status := strings.TrimSpace(textValue(fields["status"], "")); status {
	case "":
	case "needsAction", "completed":
		body["status"] = status
	default:
		return run.errorf("status %q is not needsAction (to do) or completed (done)", status)
	}
	if due, present, err := parseGoogleTime(fields["dueDate"], location); err != nil {
		return run.errorf("dueDate: %v", err)
	} else if present {
		year, month, day := due.Date()
		body["due"] = time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000Z07:00")
	}
	if completed, present, err := parseGoogleTime(fields["completed"], location); err != nil {
		return run.errorf("completed: %v", err)
	} else if present {
		body["completed"] = completed.Format(time.RFC3339)
	}
	if deleted, present := fields["deleted"]; present && deleted != nil && deleted != "" {
		body["deleted"] = boolParameter(deleted, false)
	}
	return nil
}

// tasksDueBound is a bound on due dates in Google's terms: a task is due at
// midnight UTC of its day, whatever the zone, so a bound that is a day counts as
// written here, as it does in taskBody. In New York a bound of 5 January at its
// own midnight left out the tasks of the 5th. It lies a second before, which
// holds whether or not Google counts a bound itself. A bound with a time, such
// as {{ $now }}, is that moment: at six in the morning in Jakarta it still finds
// what is due today.
func tasksDueBound(moment time.Time) time.Time {
	year, month, day := moment.Date()
	if hour, minute, second := moment.Clock(); hour != 0 || minute != 0 || second != 0 {
		return moment
	}
	return time.Date(year, month, day, 0, 0, -1, 0, time.UTC)
}

// siblingID reads the parent or previous task a placement names: an ID that
// goes into a query parameter.
func siblingID(fields map[string]any, key string) string {
	return strings.TrimSpace(textValue(fields[key], ""))
}

func (run *tasksRun) create(listID string) ([]workflow.Item, error) {
	title := textValue(run.ir.Parameters["title"], "")
	if strings.TrimSpace(title) == "" {
		return nil, run.errorf("the task's title is required")
	}
	fields := mapValue(run.ir.Parameters["additionalFields"])
	location, err := run.location()
	if err != nil {
		return nil, err
	}
	body := map[string]any{"title": title}
	if err := run.taskBody(fields, body, location); err != nil {
		return nil, err
	}
	// Where a new task goes is a query parameter of the insert, not a field.
	query := url.Values{}
	for _, key := range []string{"parent", "previous"} {
		if id := siblingID(fields, key); id != "" {
			query.Set(key, id)
		}
	}
	var created map[string]any
	if err := run.call("tasks.insert", http.MethodPost, tasksURL(listID), query, body, &created); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: created}}, nil
}

func (run *tasksRun) get(listID string) ([]workflow.Item, error) {
	taskID, err := run.taskID()
	if err != nil {
		return nil, err
	}
	var task map[string]any
	if err := run.call("tasks.get", http.MethodGet, taskURL(listID, taskID), nil, nil, &task); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: task}}, nil
}

// list is Get Many: one tasks.list call per page until the limit, or every
// page under Return All. Done tasks are listed unless told otherwise, hidden
// and deleted ones only when asked, and the three are always sent so the
// answer does not depend on Google's defaults.
func (run *tasksRun) list(listID string) ([]workflow.Item, error) {
	filters := mapValue(run.ir.Parameters["additionalFields"])
	location, err := run.location()
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	for _, bound := range []string{"completedMin", "completedMax", "dueMin", "dueMax", "updatedMin"} {
		moment, present, err := parseGoogleTime(filters[bound], location)
		if err != nil {
			return nil, run.errorf("%s: %v", bound, err)
		}
		if present && strings.HasPrefix(bound, "due") {
			moment = tasksDueBound(moment)
		}
		if present {
			query.Set(bound, moment.Format(time.RFC3339))
		}
	}
	query.Set("showCompleted", strconv.FormatBool(boolParameter(filters["showCompleted"], true)))
	query.Set("showDeleted", strconv.FormatBool(boolParameter(filters["showDeleted"], false)))
	query.Set("showHidden", strconv.FormatBool(boolParameter(filters["showHidden"], false)))

	returnAll := boolParameter(run.ir.Parameters["returnAll"], false)
	limit, err := googleLimit(run.ir, tasksDefaultLimit)
	if err != nil && !returnAll {
		return nil, err
	}
	tasks := make([]map[string]any, 0)
	pageToken := ""
	for page := 0; ; page++ {
		if page >= tasksMaxPages {
			return nil, run.errorf("the task list answered more than %d pages of tasks; narrow the filters or turn Return all off", tasksMaxPages)
		}
		pageQuery := url.Values{}
		for key, values := range query {
			pageQuery[key] = values
		}
		size := tasksPageSize
		if !returnAll && limit-len(tasks) < size {
			size = limit - len(tasks)
		}
		pageQuery.Set("maxResults", strconv.Itoa(size))
		if pageToken != "" {
			pageQuery.Set("pageToken", pageToken)
		}
		var answer struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := run.call("tasks.list", http.MethodGet, tasksURL(listID), pageQuery, nil, &answer); err != nil {
			return nil, err
		}
		tasks = append(tasks, answer.Items...)
		if answer.NextPageToken == "" || (!returnAll && len(tasks) >= limit) {
			break
		}
		if answer.NextPageToken == pageToken {
			return nil, run.errorf("Google Tasks gave the same next page twice, so the list would never end")
		}
		pageToken = answer.NextPageToken
	}
	if !returnAll && len(tasks) > limit {
		tasks = tasks[:limit]
	}
	items := make([]workflow.Item, 0, len(tasks))
	for _, task := range tasks {
		items = append(items, workflow.Item{JSON: task})
	}
	return items, nil
}

// update changes the fields the author set. After Task moves the task among
// its siblings, which tasks.patch does not do, so it is a tasks.move call
// once the fields are saved, and the answer is the task as moved.
func (run *tasksRun) update(listID string) ([]workflow.Item, error) {
	taskID, err := run.taskID()
	if err != nil {
		return nil, err
	}
	fields := mapValue(run.ir.Parameters["updateFields"])
	location, err := run.location()
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	// An empty title is left out, as n8n does: Google refuses a task with
	// no title, and an emptied field should keep the one the task has.
	if title := textValue(fields["title"], ""); title != "" {
		body["title"] = title
	}
	if err := run.taskBody(fields, body, location); err != nil {
		return nil, err
	}
	var updated map[string]any
	if err := run.call("tasks.patch", http.MethodPatch, taskURL(listID, taskID), nil, body, &updated); err != nil {
		return nil, err
	}
	if previous := siblingID(fields, "previous"); previous != "" {
		query := url.Values{}
		query.Set("previous", previous)
		if parent := strings.TrimSpace(textValue(updated["parent"], "")); parent != "" {
			// A move without a parent lifts a subtask to the top level.
			query.Set("parent", parent)
		}
		var moved map[string]any
		if err := run.call("tasks.move", http.MethodPost, taskURL(listID, taskID)+"/move", query, nil, &moved); err != nil {
			return nil, fmt.Errorf("the task's fields were saved, but moving it after task %q failed: %w", previous, err)
		}
		updated = moved
	}
	return []workflow.Item{{JSON: updated}}, nil
}

func (run *tasksRun) delete(listID string) ([]workflow.Item, error) {
	taskID, err := run.taskID()
	if err != nil {
		return nil, err
	}
	if err := run.call("tasks.delete", http.MethodDelete, taskURL(listID, taskID), nil, nil, nil); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: map[string]any{"success": true}}}, nil
}
