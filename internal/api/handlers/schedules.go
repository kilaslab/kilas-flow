package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
)

// ScheduleResource is one cron schedule.
type ScheduleResource struct {
	ID         string `json:"id"`
	WorkflowID string `json:"workflowId"`
	NodeID     string `json:"nodeId,omitempty"`
	Cron       string `json:"cron"`
	// Description is what the list shows a person, who rarely reads cron.
	Description  string     `json:"description,omitempty" doc:"When it runs, in plain words, with what it counts (every 2 days). It names no zone."`
	EveryWeeks   int        `json:"everyWeeks,omitempty" doc:"How many weeks lie between the weeks this schedule runs in, for a Schedule trigger set to every 2 weeks or more. Absent when it runs every week the expression matches."`
	EveryDays    int        `json:"everyDays,omitempty" doc:"The same in days, for a trigger set to every 2 days or more. The expression by itself begins again on the first of each month."`
	EveryMonths  int        `json:"everyMonths,omitempty" doc:"The same in months, for a number of months that doesn't go evenly into a year, such as 5."`
	EveryHours   int        `json:"everyHours,omitempty" doc:"The same in hours, for a number of hours that doesn't go evenly into a day, such as 5."`
	EveryMinutes int        `json:"everyMinutes,omitempty" doc:"The same in minutes, for a number of minutes that doesn't go evenly into an hour, such as 45."`
	Active       bool       `json:"active"`
	LastRunAt    *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt    *time.Time `json:"nextRunAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// Schedules is the REST surface over cron schedules.
type Schedules struct {
	store     repository.ScheduleRepository
	tenants   TenantResolver
	workflows repository.WorkflowRepository
}

// NewSchedules constructs the schedule handler.
func NewSchedules(store repository.ScheduleRepository, tenants TenantResolver) *Schedules {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Schedules{store: store, tenants: tenants}
}

// WithWorkflows lets Create check that the schedule's workflow is one of the
// caller's tenant.
func (handler *Schedules) WithWorkflows(workflows repository.WorkflowRepository) *Schedules {
	handler.workflows = workflows
	return handler
}

// ownWorkflow answers 404 for a workflow the caller's tenant does not have. An
// empty id is left to the store, which says that one is needed.
func (handler *Schedules) ownWorkflow(ctx context.Context, workflowID string) error {
	if handler.workflows == nil || workflowID == "" {
		return nil
	}
	if _, err := handler.workflows.Get(ctx, handler.tenants.Resolve(ctx), workflowID); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return huma.Error404NotFound("workflow not found")
		}
		return handler.problem(ctx, err)
	}
	return nil
}

type scheduleBody struct {
	WorkflowID string `json:"workflowId,omitempty" doc:"Workflow to run; immutable after creation"`
	NodeID     string `json:"nodeId,omitempty" doc:"Schedule trigger node in that workflow"`
	Cron       string `json:"cron" doc:"Cron expression: five fields, or six with a leading seconds field. Read in UTC unless it starts with a TZ=Area/City prefix and a space, for example TZ=Asia/Jakarta 0 9 * * *"`
	Active     bool   `json:"active" doc:"Whether this schedule fires"`
}

type createScheduleInput struct{ Body scheduleBody }

type schedulePathInput struct {
	ID string `path:"id" minLength:"1" doc:"Schedule identifier"`
}

type updateScheduleInput struct {
	ID   string `path:"id" minLength:"1" doc:"Schedule identifier"`
	Body scheduleBody
}

type scheduleOutput struct{ Body ScheduleResource }

type createdScheduleOutput struct {
	Status   int    `status:"201"`
	Location string `header:"Location"`
	Body     ScheduleResource
}

// listSchedulesInput is one page request. The bounds match the repository's own
// clamp so an out-of-range value is a schema error at the edge.
type listSchedulesInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"500" doc:"Maximum schedules to return (default 100)"`
	Cursor string `query:"cursor" doc:"Opaque cursor from the previous page's X-Next-Cursor header"`
	Locale string `query:"locale" enum:"en,id" default:"en" doc:"Language of each description"`
}

type scheduleListOutput struct {
	// NextCursor is empty on the last page. It is a header so the body stays
	// the bare array existing clients read.
	NextCursor string `header:"X-Next-Cursor" doc:"Cursor for the next page; empty when there is none"`
	Body       []ScheduleResource
}

type deletedScheduleOutput struct {
	Status int `status:"204"`
}

// SchedulePreviewResource is how the scheduler reads one cron expression.
type SchedulePreviewResource struct {
	Cron        string      `json:"cron" doc:"The expression that was read, trimmed"`
	Timezone    string      `json:"timezone" doc:"The IANA zone the expression is read in: the one its TZ= prefix names, or UTC"`
	Description string      `json:"description" doc:"The expression in plain words, in the requested locale. It names no zone: timezone does."`
	NextRuns    []time.Time `json:"nextRuns" doc:"The next times the schedule would fire, soonest first, as instants in UTC"`
}

type previewScheduleInput struct {
	Cron   string `query:"cron" required:"true" doc:"Cron expression to read, as create-schedule takes it: five fields, or six with a leading seconds field, optionally after a TZ=Area/City prefix"`
	Locale string `query:"locale" enum:"en,id" default:"en" doc:"Language of the description"`
	Count  int    `query:"count" minimum:"1" maximum:"10" default:"3" doc:"How many upcoming fire times to return"`
}

type schedulePreviewOutput struct{ Body SchedulePreviewResource }

// ScheduleTimezonesResource is the zones a schedule may be read in.
type ScheduleTimezonesResource struct {
	Timezones []string `json:"timezones" doc:"IANA zone names this server can load, UTC first and the rest in alphabetical order. Any of them may follow TZ= in a cron expression."`
}

type scheduleTimezonesOutput struct{ Body ScheduleTimezonesResource }

// Register wires schedule CRUD.
func (handler *Schedules) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-schedules", Method: http.MethodGet, Path: "/schedules",
		Summary: "List schedules", Description: "Returns one page of cron schedules, oldest first. The next page's cursor is in the X-Next-Cursor response header, empty on the last page.", Tags: []string{"Schedules"},
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "create-schedule", Method: http.MethodPost, Path: "/schedules", DefaultStatus: http.StatusCreated,
		Summary: "Create a schedule", Description: "Binds a cron expression to a workflow.", Tags: []string{"Schedules"},
	}, handler.Create)
	huma.Register(api, huma.Operation{
		OperationID: "update-schedule", Method: http.MethodPut, Path: "/schedules/{id}",
		Summary: "Update a schedule", Description: "Replaces the cron expression and activation state.", Tags: []string{"Schedules"},
	}, handler.Update)
	huma.Register(api, huma.Operation{
		OperationID: "delete-schedule", Method: http.MethodDelete, Path: "/schedules/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a schedule", Description: "Removes a cron schedule.", Tags: []string{"Schedules"},
	}, handler.Delete)
	huma.Register(api, huma.Operation{
		OperationID: "preview-schedule", Method: http.MethodGet, Path: "/schedules/preview",
		Summary: "Preview a cron expression", Tags: []string{"Schedules"},
		Description: "Reads a cron expression the way the scheduler will, without storing anything: the zone it is read in, the expression in plain words, and the next times it would fire. " +
			"The times come from the same calculation that advances a stored schedule. An expression create-schedule would refuse is refused here with the same 422, located on `cron`.",
	}, handler.Preview)
	huma.Register(api, huma.Operation{
		OperationID: "list-schedule-timezones", Method: http.MethodGet, Path: "/schedules/timezones",
		Summary: "List schedule timezones", Tags: []string{"Schedules"},
		Description: "Returns the IANA zones this server can read a schedule in, from the zone database of the host it runs on. A host without one answers UTC alone.",
	}, handler.Timezones)
}

// Preview reads a cron expression back: its zone, its words and its next fire
// times. It touches no store, so it answers on an instance without one.
func (handler *Schedules) Preview(_ context.Context, input *previewScheduleInput) (*schedulePreviewOutput, error) {
	expression := strings.TrimSpace(input.Cron)
	times, err := scheduler.Upcoming(expression, time.Now().UTC(), input.Count)
	if err != nil {
		return nil, cronProblemAt("query.cron", expression, err)
	}
	description, err := scheduler.Describe(expression, input.Locale)
	if err != nil {
		return nil, cronProblemAt("query.cron", expression, err)
	}
	return &schedulePreviewOutput{Body: SchedulePreviewResource{
		Cron: expression, Timezone: scheduler.Zone(expression), Description: description, NextRuns: times,
	}}, nil
}

// Timezones lists the zones a TZ= prefix may name on this instance.
func (handler *Schedules) Timezones(context.Context, *struct{}) (*scheduleTimezonesOutput, error) {
	return &scheduleTimezonesOutput{Body: ScheduleTimezonesResource{Timezones: scheduler.Zones()}}, nil
}

// List returns one page of the tenant's schedules, oldest first.
func (handler *Schedules) List(ctx context.Context, input *listSchedulesInput) (*scheduleListOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("schedules unavailable")
	}
	page, err := handler.store.ListPage(ctx, handler.tenants.Resolve(ctx), repository.ScheduleFilter{
		Limit: input.Limit, Cursor: input.Cursor,
	})
	// A cursor the client did not receive from this API is a bad request, not a
	// server fault, so it must not be reported as a 500.
	if errors.Is(err, repository.ErrInvalidCursor) {
		return nil, huma.Error400BadRequest("schedule cursor is invalid")
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resources := make([]ScheduleResource, 0, len(page.Schedules))
	for _, schedule := range page.Schedules {
		resources = append(resources, scheduleResource(schedule, input.Locale))
	}
	return &scheduleListOutput{Body: resources, NextCursor: page.NextCursor}, nil
}

// Create stores a schedule and computes its first due time.
func (handler *Schedules) Create(ctx context.Context, input *createScheduleInput) (*createdScheduleOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("schedules unavailable")
	}
	if err := handler.ownWorkflow(ctx, input.Body.WorkflowID); err != nil {
		return nil, err
	}
	next, err := handler.nextRun(input.Body.Cron, input.Body.Active)
	if err != nil {
		return nil, err
	}
	schedule, err := handler.store.Create(ctx, handler.tenants.Resolve(ctx), repository.Schedule{
		WorkflowID: input.Body.WorkflowID, NodeID: input.Body.NodeID,
		Cron: input.Body.Cron, Active: input.Body.Active, NextRunAt: next,
	})
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &createdScheduleOutput{
		Status: http.StatusCreated, Location: "/api/v1/schedules/" + schedule.ID,
		Body: scheduleResource(schedule, ""),
	}, nil
}

// Update replaces the cron expression and activation state.
func (handler *Schedules) Update(ctx context.Context, input *updateScheduleInput) (*scheduleOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("schedules unavailable")
	}
	next, err := handler.nextRun(input.Body.Cron, input.Body.Active)
	if err != nil {
		return nil, err
	}
	schedule, err := handler.store.Update(ctx, handler.tenants.Resolve(ctx), input.ID, repository.Schedule{
		Cron: input.Body.Cron, Active: input.Body.Active, NextRunAt: next,
	})
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &scheduleOutput{Body: scheduleResource(schedule, "")}, nil
}

// Delete removes a schedule.
func (handler *Schedules) Delete(ctx context.Context, input *schedulePathInput) (*deletedScheduleOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("schedules unavailable")
	}
	if err := handler.store.Delete(ctx, handler.tenants.Resolve(ctx), input.ID); err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &deletedScheduleOutput{Status: http.StatusNoContent}, nil
}

// nextRun validates the cron expression and computes the first due time.
//
// An inactive schedule has no due time at all, so deactivating one cannot
// leave a stale row that fires the moment it is reactivated.
func (handler *Schedules) nextRun(expression string, active bool) (*time.Time, error) {
	if err := scheduler.Validate(expression); err != nil {
		return nil, cronProblem(expression, err)
	}
	if !active {
		return nil, nil
	}
	next, err := scheduler.Next(expression, time.Now().UTC())
	if err != nil {
		return nil, cronProblem(expression, err)
	}
	return &next, nil
}

// cronProblem refuses a cron expression on the cron field, in words.
//
// The parser's own text is written for whoever reads a log: "expected 5 to 6
// fields, found 4: [every day at 9]" prints a Go slice at a person who typed a
// sentence. The two refusals a person actually meets get their own wording —
// the wrong number of fields, and an expression that never comes due — and
// every other one keeps the parser's reason behind the field's label, because
// that reason names the value that is out of range.
func cronProblem(expression string, err error) error {
	return cronProblemAt("body.cron", expression, err)
}

// cronProblemAt is cronProblem for an expression that arrived somewhere other
// than the body's cron field: the preview takes it as a query parameter.
func cronProblemAt(location, expression string, err error) error {
	located := func(message string) error {
		return &huma.ErrorModel{
			Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity),
			Detail: message, Errors: []*huma.ErrorDetail{{Message: message, Location: location}},
		}
	}
	const fields = "Cron expression needs 5 fields (minute, hour, day of month, month, day of week), or 6 with seconds first"
	if errors.Is(err, scheduler.ErrNeverFires) {
		return located("Cron expression never comes due: no date matches it, such as the 31st of February. Change the day or the month.")
	}
	if count := scheduler.FieldCount(expression); count == 0 {
		return located(fields + ".")
	} else if count < 5 || count > 6 {
		return located(fmt.Sprintf("%s. This one has %d.", fields, count))
	}
	reason := strings.TrimPrefix(err.Error(), "invalid cron expression: ")
	return located(fmt.Sprintf("Cron expression is not valid: %s.", reason))
}

func (handler *Schedules) problem(ctx context.Context, err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("schedule not found")
	}
	// The store's own refusals are about the submitted schedule — a missing
	// workflow, an expression it cannot read — and belong to the caller. A
	// failure underneath it is a server fault, logged with its cause and
	// answered generically.
	if internalFailure(err) || connectionLost(err) {
		return serverProblem(ctx, "schedule operation failed", err)
	}
	return invalidProblem(err, err.Error())
}

// scheduleResource is a schedule as the API shows it. A Schedule node's row
// keeps its zone beside the expression, so the expression goes out with the zone
// in front of it, which is how a caller writes one. Without it, 09:00 in Jakarta
// read as 09:00 UTC, and became that when the caller sent the schedule back.
func scheduleResource(schedule repository.Schedule, locale string) ScheduleResource {
	// An expression the parser no longer takes is listed without words.
	description, _ := scheduler.DescribeEvery(schedule.Cron, schedule.Every, string(repository.CountedIn(schedule.Cron)), locale)
	resource := ScheduleResource{
		ID: schedule.ID, WorkflowID: schedule.WorkflowID, NodeID: schedule.NodeID,
		Cron: scheduler.InZone(schedule.Cron, schedule.Timezone), Description: description, Active: schedule.Active,
		LastRunAt: schedule.LastRunAt, NextRunAt: schedule.NextRunAt,
		CreatedAt: schedule.CreatedAt, UpdatedAt: schedule.UpdatedAt,
	}
	if schedule.Every > 1 {
		switch repository.CountedIn(schedule.Cron) {
		case repository.CountsWeeks:
			resource.EveryWeeks = schedule.Every
		case repository.CountsDays:
			resource.EveryDays = schedule.Every
		case repository.CountsMonths:
			resource.EveryMonths = schedule.Every
		case repository.CountsHours:
			resource.EveryHours = schedule.Every
		case repository.CountsMinutes:
			resource.EveryMinutes = schedule.Every
		}
	}
	return resource
}
