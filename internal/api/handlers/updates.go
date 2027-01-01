package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/updates"
)

// UpdateChecker knows whether there is a newer version. updates.Checker satisfies it.
type UpdateChecker interface {
	State() updates.State
	Check(ctx context.Context) (updates.State, error)
}

// Updates answers whether the server is out of date.
type Updates struct {
	checker UpdateChecker
	tenants TenantResolver
	// home is the server's own workspace. Which faults the server has is not for its
	// customers.
	home string
}

// NewUpdates builds the handler. Without a checker it knows nothing.
func NewUpdates(checker UpdateChecker, tenants TenantResolver, home string) *Updates {
	return &Updates{checker: checker, tenants: tenants, home: home}
}

// SecurityFaultResource is a published security fault of the version that runs.
type SecurityFaultResource struct {
	ID       string `json:"id" example:"GHSA-xxxx-xxxx-xxxx"`
	Severity string `json:"severity" example:"high"`
	Summary  string `json:"summary"`
	FixedIn  string `json:"fixedIn,omitempty" example:"0.2.1" doc:"The first version without it"`
	URL      string `json:"url"`
}

// UpdatesOutput is what is known about newer versions.
type UpdatesOutput struct {
	Body struct {
		Version   string                  `json:"version" example:"v0.2.0" doc:"The version that runs"`
		Release   bool                    `json:"release" doc:"Whether that is a release. Nothing is known about the faults of any other build, and newer is false"`
		Automatic bool                    `json:"automatic" doc:"Whether the server looks once a day (updates.check). Off, it asks only when somebody calls check-updates"`
		CheckedAt *time.Time              `json:"checkedAt,omitempty" doc:"When GitHub answered last. Absent if it was not asked since the server started"`
		Newest    string                  `json:"newest,omitempty" example:"v0.2.1" doc:"The newest release"`
		Newer     bool                    `json:"newer" doc:"Whether newest is newer than version"`
		Faults    []SecurityFaultResource `json:"faults" doc:"Published security faults of the version that runs"`
		Changelog string                  `json:"changelog" example:"https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md"`
	}
}

// Register wires the operations.
func (handler *Updates) Register(api huma.API) {
	const who = " Only for the server's own workspace and the operator."
	huma.Register(api, huma.Operation{
		OperationID: "get-updates", Method: http.MethodGet, Path: "/updates",
		Summary:     "Whether there is a newer version, as far as known",
		Description: "What the last look at GitHub found: the newest release, and the published security faults of the version that runs. Contacts nobody." + who,
		Tags:        []string{"System"},
	}, handler.Get)
	huma.Register(api, huma.Operation{
		OperationID: "check-updates", Method: http.MethodPost, Path: "/updates/check",
		Summary:     "Look for a newer version now",
		Description: "Asks " + updates.Source + " for the newest release and for published security faults, and answers with what it finds. The question names neither this server nor its version. It installs nothing." + who,
		Tags:        []string{"System"}, DefaultStatus: http.StatusOK,
	}, handler.Check)
}

func (handler *Updates) permitted(ctx context.Context) error {
	if operatorOnly(ctx) == nil {
		return nil
	}
	if handler.tenants.Resolve(ctx).ID != handler.home {
		return huma.Error403Forbidden("the version of the server is for whoever runs it")
	}
	return nil
}

func (handler *Updates) Get(ctx context.Context, _ *struct{}) (*UpdatesOutput, error) {
	if err := handler.permitted(ctx); err != nil {
		return nil, err
	}
	if handler.checker == nil {
		return nil, huma.Error503ServiceUnavailable(noChecker)
	}
	return updatesOutput(handler.checker.State()), nil
}

func (handler *Updates) Check(ctx context.Context, _ *struct{}) (*UpdatesOutput, error) {
	if err := handler.permitted(ctx); err != nil {
		return nil, err
	}
	if handler.checker == nil {
		return nil, huma.Error503ServiceUnavailable(noChecker)
	}
	state, err := handler.checker.Check(ctx)
	if err != nil {
		return nil, huma.Error502BadGateway("could not look for a newer version: " + err.Error())
	}
	return updatesOutput(state), nil
}

const noChecker = "this process does not look for newer versions"

func updatesOutput(state updates.State) *UpdatesOutput {
	out := &UpdatesOutput{}
	body := &out.Body
	body.Version, body.Release, body.Automatic = state.Current, state.Release, state.Automatic
	body.Newest, body.Newer = state.Newest, state.Newer
	body.Changelog = updates.Site + "/blob/main/CHANGELOG.md"
	if !state.Checked.IsZero() {
		body.CheckedAt = &state.Checked
	}
	body.Faults = []SecurityFaultResource{}
	for _, fault := range state.Faults {
		body.Faults = append(body.Faults, SecurityFaultResource(fault))
	}
	return out
}
