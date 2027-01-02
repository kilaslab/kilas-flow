package handlers

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/staging"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Staging serves a workflow's staging side, and the moves between it and
// production.
type Staging struct {
	service *staging.Service
	// workflows renders what a promote and a rollback answer, which is what
	// publishing answers.
	workflows *Workflows
}

// NewStaging builds the handler on the workflow handler's own store, catalogue
// and lifecycle, so that a promote is held to what a publish is. tables and
// variables may be nil.
// A workflow store that cannot stage answers 503.
func NewStaging(workflows *Workflows, tables *datastore.Engine, variables repository.VariableRepository) *Staging {
	handler := &Staging{workflows: workflows}
	store, able := workflows.workflows.(staging.Store)
	if !able || workflows.catalog == nil || workflows.credentials == nil {
		return handler
	}
	var listed staging.DataTables
	if tables != nil {
		listed = tables
	}
	handler.service = staging.New(store, workflows.catalog, workflows.lifecycle(), workflows.credentials, listed, variables, workflows.address)
	return handler
}

// StagingVersionResource names one revision of a workflow.
type StagingVersionResource struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
}

// StagingNodeResource is a node that uses something.
type StagingNodeResource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// StagingNeedResource is something the workflow uses, and its counterpart.
type StagingNeedResource struct {
	Kind           string                `json:"kind" enum:"credential,dataTable,workflow,collection,shared" doc:"What it is. shared is something there is one of: the workspace the KilasFlow node manages, the files on the server, or the machine commands run on"`
	ID             string                `json:"id" doc:"The id the workflow names, a collection's name, or for shared one of workspace, files and commands. Empty when an expression chooses it: then add a counterpart for each it can choose, or its run is refused"`
	Name           string                `json:"name,omitempty" doc:"What it is called. Absent when it no longer exists"`
	CredentialType string                `json:"credentialType,omitempty" doc:"The type a credential's counterpart has to have"`
	Using          string                `json:"using,omitempty" doc:"What staging uses in its place. The same as id when it is shared with production on purpose. Absent while nobody has chosen"`
	UsingName      string                `json:"usingName,omitempty"`
	Nodes          []StagingNodeResource `json:"nodes" doc:"The nodes that use it"`
}

// StagingResource is a workflow's staging side beside its production side.
type StagingResource struct {
	WorkflowID string `json:"workflowId"`
	Active     bool   `json:"active" doc:"Whether staging answers requests"`
	Stageable  bool   `json:"stageable" doc:"Whether the latest revision can go on staging: it needs an API Endpoint node that is switched on"`
	// Staged, Production and Latest are revisions of one workflow, so their
	// numbers compare.
	Staged     *StagingVersionResource `json:"staged,omitempty" doc:"The revision on staging, or the last one that was. Promoting publishes this one"`
	StagedAt   *time.Time              `json:"stagedAt,omitempty"`
	Production *StagingVersionResource `json:"production,omitempty" doc:"The revision production runs. Absent when the workflow is not active"`
	Previous   *StagingVersionResource `json:"previous,omitempty" doc:"The revision a rollback goes back to. Absent when there is none"`
	Latest     StagingVersionResource  `json:"latest" doc:"The newest saved revision"`
	BaseURL    string                  `json:"baseUrl,omitempty" doc:"Where staging answers. It is the workspace's own, unlike production's and hard to guess"`
	Endpoints  []EndpointResource      `json:"endpoints" doc:"The endpoints that answer on staging"`
	Needs      []StagingNeedResource   `json:"needs" doc:"What the latest revision uses and staging needs a counterpart for. Only what its API endpoints lead to counts: other triggers never run on staging"`
	Notices    []ActivationNotice      `json:"notices" doc:"What to look at after staging a revision. Empty otherwise"`
}

type stagingOutput struct{ Body StagingResource }

type stageWorkflowInput struct {
	ID         string `path:"id" minLength:"1" doc:"Workflow identifier"`
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded in the publish history"`
	Body       struct {
		VersionID   string            `json:"versionId,omitempty" doc:"The revision to put on staging. The latest one when omitted"`
		Credentials map[string]string `json:"credentials,omitempty" maxProperties:"200" doc:"What staging uses for each credential: the id the workflow names, and the id of the credential to use in its place. The same id twice shares production's. What is left out stays as it was chosen last; an empty value takes the choice away"`
		DataTables  map[string]string `json:"dataTables,omitempty" maxProperties:"200" doc:"The same for data tables, by id"`
		Workflows   map[string]string `json:"workflows,omitempty" maxProperties:"200" doc:"The same for the workflows it calls. The one that is called runs its published revision with its own credentials and data"`
		Collections map[string]string `json:"collections,omitempty" maxProperties:"200" doc:"The same for the collections of the built-in vector store, by name"`
		Allow       *[]string         `json:"allow,omitempty" maxItems:"3" enum:"workspace,files,commands" doc:"What staging may use although there is only one, shared with production: workspace (the KilasFlow node), files (Read/Write Files), commands (Execute Command and the coding agent). It replaces the list chosen last"`
		Reason      string            `json:"reason,omitempty" maxLength:"255" doc:"Why, recorded in the publish history"`
	}
}

type moveVersionInput struct {
	ID         string `path:"id" minLength:"1" doc:"Workflow identifier"`
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded in the publish history"`
	Body       *struct {
		VersionID string `json:"versionId,omitempty" doc:"The revision you expect to publish, as staged.id or previous.id gave it. When it is another one by now the call is refused with 409 and nothing changes"`
		Reason    string `json:"reason,omitempty" maxLength:"255" doc:"Why, recorded in the publish history"`
	}
}

func (input moveVersionInput) read() (versionID, reason string) {
	if input.Body == nil {
		return "", ""
	}
	return strings.TrimSpace(input.Body.VersionID), input.Body.Reason
}

// Register mounts the staging operations.
func (handler *Staging) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-workflow-staging", Method: http.MethodGet, Path: "/workflows/{id}/staging",
		Summary: "Get a workflow's staging side", Tags: []string{"Staging"},
		Description: "Returns what is on staging and where it answers, the revision in production, the one a rollback goes back to, " +
			"and what staging needs a counterpart for before the latest revision can go on it.",
	}, handler.Get)
	huma.Register(api, huma.Operation{
		OperationID: "stage-workflow", Method: http.MethodPut, Path: "/workflows/{id}/staging",
		Summary: "Put a revision on staging", Tags: []string{"Staging"},
		Description: "Serves one revision of the workflow's API endpoints at the staging address, beside the published one. " +
			"Staging has its own history of runs, static data and idempotency records, and reaches a credential, data table, workflow or vector collection " +
			"only through the counterpart chosen for it: 422 names each that has none. Saving the workflow does not change staging; call this again to update it. " +
			"Production is not touched, and no other trigger runs on staging.",
	}, handler.Stage)
	huma.Register(api, huma.Operation{
		OperationID: "unstage-workflow", Method: http.MethodDelete, Path: "/workflows/{id}/staging",
		Summary: "Take a workflow off staging", Tags: []string{"Staging"},
		Description: "Its staging address answers 404 from the next request on. The choices are kept for the next time, and production is not touched.",
	}, handler.Stop)
	huma.Register(api, huma.Operation{
		OperationID: "promote-workflow-staging", Method: http.MethodPost, Path: "/workflows/{id}/staging/promote",
		Summary: "Publish the revision on staging", Tags: []string{"Staging"},
		Description: "Publishes exactly the revision that is on staging, which runs in production with the credentials and data the workflow names. " +
			"A workflow that is not active is switched on by it, other triggers included. " +
			"409 when nothing is on staging, or when versionId is no longer the one there. Staging goes on as it is. Otherwise it is a publish like any other. " + activeWorkflowLimitDoc,
	}, handler.Promote)
	huma.Register(api, huma.Operation{
		OperationID: "rollback-workflow", Method: http.MethodPost, Path: "/workflows/{id}/rollback",
		Summary: "Go back to the revision published before", Tags: []string{"Staging"},
		Description: "Publishes the revision production ran before the one it runs now. Going back again goes back one further. " +
			"409 when there is none, or when versionId is not it. The draft and staging are not touched.",
	}, handler.Rollback)
}

// available refuses a caller that may never change staging. The routing gate does
// so already: an embed session's holder is the host's customer, and a key held to
// one workflow is not shown the credentials and tables to choose from.
func (handler *Staging) available(ctx context.Context) error {
	if handler.service == nil {
		return huma.Error503ServiceUnavailable("staging is not available on this instance")
	}
	if _, bound := boundWorkflow(ctx); bound {
		_, _, caller, _ := confinedCaller(ctx)
		return huma.Error403Forbidden(caller + " cannot use staging")
	}
	return nil
}

// forCaller is the service as the caller may use it, and the context to use it
// under. Who owns the workspace may do anything. An agent's key with
// workflow:activate has what it has for switching workflows on: the workflows it
// made, and no document that an agent may not run.
func (handler *Staging) forCaller(ctx context.Context, workflowID string) (context.Context, *staging.Service, error) {
	if err := handler.available(ctx); err != nil {
		return ctx, nil, err
	}
	if _, _, _, confined := confinedCaller(ctx); !confined {
		return ctx, handler.service, nil
	}
	ctx, err := handler.workflows.ownActivationProblem(ctx, workflowID)
	if refused := huma.StatusError(nil); errors.As(err, &refused) && refused.GetStatus() == http.StatusForbidden {
		err = huma.Error403Forbidden("This agent token can use staging only for the workflows it made itself: for this one a person does it in the editor, or a key for the whole workspace.")
	}
	return ctx, handler.service.Guarded(agentGuard{workflows: handler.workflows}), err
}

// agentGuard keeps an agent's key from giving staging what is production's, and
// from making live what an agent may not run.
type agentGuard struct{ workflows *Workflows }

const onlyAPerson = "Only a person, or a key for the whole workspace, may let staging use "

// Stage implements staging.Guard. What a person chose earlier stays.
func (guard agentGuard) Stage(ctx context.Context, document workflow.Document, before, scope workflow.StagingScope) error {
	if err := sharesProductions(before, scope); err != nil {
		return err
	}
	// Staging sends its own credentials where the nodes point, so they are held
	// to what an agent may attach there.
	if err := guard.allowed(ctx, document, "put this workflow on staging. It"); err != nil {
		return err
	}
	replaced := document
	replaced.Nodes = slices.Clone(document.Nodes)
	for index, node := range replaced.Nodes {
		attached := maps.Clone(node.Credentials)
		for kind, id := range attached {
			if target, chosen := scope.Credentials[id]; chosen {
				attached[kind] = target
			}
		}
		replaced.Nodes[index].Credentials = attached
	}
	return guard.allowed(ctx, replaced, "put this workflow on staging with these credentials. It")
}

// sharesProductions refuses a choice, made now, that gives staging what
// production uses.
func sharesProductions(before, scope workflow.StagingScope) error {
	for _, shared := range scope.Allow {
		if !slices.Contains(before.Allow, shared) {
			return huma.Error403Forbidden(onlyAPerson + "what production uses too (allow " + shared + ")")
		}
	}
	for _, kind := range []struct {
		name       string
		then, both map[string]string
	}{
		{"credential", before.Credentials, scope.Credentials}, {"data table", before.DataTables, scope.DataTables},
		{"workflow", before.Workflows, scope.Workflows}, {"vector collection", before.Collections, scope.Collections},
	} {
		for id, target := range kind.both {
			// One that the workflow uses in production is production's, whatever it
			// stands in for.
			if _, used := kind.both[target]; used && kind.then[id] != target {
				return huma.Error403Forbidden(onlyAPerson + "the " + kind.name + " " + strconv.Quote(target) +
					", which the workflow uses in production. Choose another for it")
			}
		}
	}
	return nil
}

// Publish implements staging.Guard.
func (guard agentGuard) Publish(ctx context.Context, document workflow.Document) error {
	return guard.allowed(ctx, document, "put this revision live. It")
}

func (guard agentGuard) allowed(ctx context.Context, document workflow.Document, act string) error {
	issues, err := confinedDocumentIssues(ctx, guard.workflows.credentials, guard.workflows.tenant(ctx), document)
	if err != nil {
		return err
	}
	if len(issues) > 0 {
		return huma.Error403Forbidden("A person has to " + act + " uses what an agent token may not: " + strings.Join(issues, "; "))
	}
	return nil
}

// Get answers get-workflow-staging.
func (handler *Staging) Get(ctx context.Context, input *workflowPathInput) (*stagingOutput, error) {
	// A scoped key that reads the workspace may look. It names credentials and
	// tables of the workspace, so a caller held to one workflow may not.
	if _, bound := boundWorkflow(ctx); bound || handler.service == nil {
		if err := handler.available(ctx); err != nil {
			return nil, err
		}
	}
	return handler.status(ctx, input.ID, nil)
}

func (handler *Staging) status(ctx context.Context, workflowID string, notices []ActivationNotice) (*stagingOutput, error) {
	status, err := handler.service.Status(ctx, handler.workflows.tenant(ctx), workflowID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resource := StagingResource{
		WorkflowID: workflowID, Active: status.Active, Stageable: status.Stageable, BaseURL: status.BaseURL,
		Latest:    StagingVersionResource{ID: status.Latest.ID, Revision: status.Latest.Revision},
		Endpoints: []EndpointResource{}, Needs: []StagingNeedResource{}, Notices: []ActivationNotice{},
	}
	resource.Notices = append(resource.Notices, notices...)
	if status.Staged != nil && status.Staged.Document.Staging != nil {
		scope := status.Staged.Document.Staging
		resource.Staged = &StagingVersionResource{ID: scope.VersionID, Revision: scope.Revision}
		resource.StagedAt = &status.Staged.CreatedAt
	}
	if status.Live != nil {
		resource.Production = &StagingVersionResource{ID: status.Live.ID, Revision: status.Live.Revision}
	}
	if status.Previous != nil {
		resource.Previous = &StagingVersionResource{ID: status.Previous.ID, Revision: status.Previous.Revision}
	}
	for _, binding := range status.Endpoints {
		binding.WorkflowID = workflowID
		resource.Endpoints = append(resource.Endpoints, endpointResource(status.BaseURL, binding))
	}
	for _, need := range status.Needs {
		resource.Needs = append(resource.Needs, stagingNeedResource(need))
	}
	return &stagingOutput{Body: resource}, nil
}

func stagingNeedResource(need staging.Need) StagingNeedResource {
	resource := StagingNeedResource{
		Kind: need.Kind, ID: need.ID, Name: need.Name, CredentialType: need.CredentialType,
		Using: need.Using, UsingName: need.UsingName, Nodes: make([]StagingNodeResource, 0, len(need.Nodes)),
	}
	for _, node := range need.Nodes {
		resource.Nodes = append(resource.Nodes, StagingNodeResource{ID: node.ID, Name: node.Name})
	}
	return resource
}

// Stage answers stage-workflow.
func (handler *Staging) Stage(ctx context.Context, input *stageWorkflowInput) (*stagingOutput, error) {
	ctx, service, err := handler.forCaller(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	body := input.Body
	found, err := service.Stage(audited(ctx, input.SkillsUsed), handler.workflows.tenant(ctx), input.ID, strings.TrimSpace(body.VersionID), staging.Choices{
		Credentials: body.Credentials, DataTables: body.DataTables, Workflows: body.Workflows, Collections: body.Collections, Allow: body.Allow,
	}, body.Reason)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	notices := make([]ActivationNotice, 0, len(found))
	for _, notice := range found {
		notices = append(notices, ActivationNotice{NodeID: notice.NodeID, NodeType: notice.NodeType, Message: notice.Message})
	}
	return handler.status(ctx, input.ID, notices)
}

// Stop answers unstage-workflow.
func (handler *Staging) Stop(ctx context.Context, input *workflowWriteInput) (*stagingOutput, error) {
	ctx, service, err := handler.forCaller(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	if err := service.Stop(audited(ctx, input.SkillsUsed), handler.workflows.tenant(ctx), input.ID); err != nil {
		return nil, handler.problem(ctx, err)
	}
	return handler.status(ctx, input.ID, nil)
}

// Promote answers promote-workflow-staging.
func (handler *Staging) Promote(ctx context.Context, input *moveVersionInput) (*activationOutput, error) {
	ctx, service, err := handler.forCaller(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	versionID, reason := input.read()
	stored, notices, err := service.Promote(audited(ctx, input.SkillsUsed), handler.workflows.tenant(ctx), input.ID, versionID, reason)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &activationOutput{Body: activationResource(ctx, stored, notices)}, nil
}

// Rollback answers rollback-workflow.
func (handler *Staging) Rollback(ctx context.Context, input *moveVersionInput) (*activationOutput, error) {
	ctx, service, err := handler.forCaller(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	versionID, reason := input.read()
	stored, notices, err := service.Rollback(audited(ctx, input.SkillsUsed), handler.workflows.tenant(ctx), input.ID, versionID, reason)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &activationOutput{Body: activationResource(ctx, stored, notices)}, nil
}

// StagingMissing is the structured half of one refused need, so that a caller
// can send the choice without reading the sentence.
type StagingMissing struct {
	Code   string              `json:"code" enum:"staging.missing"`
	NodeID string              `json:"nodeId,omitempty"`
	Need   StagingNeedResource `json:"need"`
}

// stagingFields is the field of the request each kind is chosen in.
var stagingFields = map[string]string{
	workflow.StagingCredential: "credentials", workflow.StagingDataTable: "dataTables",
	workflow.StagingWorkflow: "workflows", workflow.StagingCollection: "collections", workflow.StagingShared: "allow",
}

func (handler *Staging) problem(ctx context.Context, err error) error {
	// What the guard refused is an answer already.
	if refused := huma.StatusError(nil); errors.As(err, &refused) {
		return refused
	}
	if problem := triggerProblem(err); problem != nil {
		return problem
	}
	var missing *staging.MissingError
	if errors.As(err, &missing) {
		problem := &huma.ErrorModel{Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity), Detail: missing.Error()}
		for _, need := range missing.Needs {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{
				// The pointer form, which tells an object of ours from a body that
				// is given back, so that the CLI passes it on.
				Message: need.Sentence(), Location: "body/" + stagingFields[need.Kind],
				Value: StagingMissing{Code: "staging.missing", NodeID: need.Nodes[0].ID, Need: stagingNeedResource(need)},
			})
		}
		return problem
	}
	var target *staging.TargetError
	if errors.As(err, &target) {
		return stagingFieldProblem(stagingFields[target.Kind], target.Error())
	}
	var scope *workflow.StagingScopeError
	if errors.As(err, &scope) {
		return stagingFieldProblem(scope.Field, scope.Error())
	}
	conflicts := []error{staging.ErrNotStaged, staging.ErrStagingChanged, staging.ErrNoPrevious, staging.ErrPreviousChanged}
	if index := slices.IndexFunc(conflicts, func(conflict error) bool { return errors.Is(err, conflict) }); index >= 0 {
		return huma.Error409Conflict(conflicts[index].Error())
	}
	if errors.Is(err, repository.ErrNothingToStage) || errors.Is(err, repository.ErrStagingIDTooLong) {
		return huma.Error422UnprocessableEntity(err.Error())
	}
	return handler.workflows.problem(ctx, err)
}

func stagingFieldProblem(field, detail string) error {
	return &huma.ErrorModel{
		Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity), Detail: detail,
		Errors: []*huma.ErrorDetail{{Message: detail, Location: "body." + field}},
	}
}
