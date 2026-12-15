package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/endpointcrud"
)

type datastoreEndpointWorkflowInput struct {
	ID             string `path:"id" minLength:"1" doc:"Datastore identifier"`
	Resource       string `query:"resource" maxLength:"40" doc:"Path segment the API is served under, such as products: 1 to 40 lower-case letters, digits or hyphens, starting with a letter. Empty derives it from the table's name"`
	Version        string `query:"version" maxLength:"16" doc:"Endpoint version, v1 when empty"`
	Authentication string `query:"authentication" enum:"apiKey,none," doc:"apiKey (the default) answers callers holding one of the workspace's endpoint keys; none answers anyone. Other modes need a credential and are chosen in the editor"`
	Operations     string `query:"operations" maxLength:"64" doc:"Comma-separated subset of list, get, create, update and delete. Empty means all five"`
}

type datastoreEndpointWorkflowOutput struct {
	Body struct {
		Document WorkflowDocumentInput `json:"document" doc:"A workflow draft that serves the table as a REST resource. Nothing is saved: create it with POST /workflows, then activate it"`
	}
}

// EndpointWorkflow writes the workflow that serves one data table as a REST
// resource. It reads and saves nothing: the draft goes through POST
// /workflows like any other, so every check a created workflow meets applies
// to it, and the API is an ordinary workflow its author can change.
func (handler *Datastores) EndpointWorkflow(ctx context.Context, input *datastoreEndpointWorkflowInput) (*datastoreEndpointWorkflowOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	definition, err := handler.store.GetDatastore(ctx, handler.tenants.Resolve(ctx).ID, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	var operations []string
	for _, operation := range strings.Split(input.Operations, ",") {
		if operation = strings.TrimSpace(operation); operation != "" {
			operations = append(operations, operation)
		}
	}
	document, err := endpointcrud.Build(*definition, endpointcrud.Options{
		Resource:       input.Resource,
		Version:        input.Version,
		Authentication: input.Authentication,
		Operations:     operations,
	})
	if errors.Is(err, endpointcrud.ErrInvalid) {
		return nil, huma.Error422UnprocessableEntity(strings.TrimPrefix(err.Error(), endpointcrud.ErrInvalid.Error()+": "))
	}
	if err != nil {
		return nil, serverProblem(ctx, "endpoint workflow could not be written", err)
	}
	output := &datastoreEndpointWorkflowOutput{}
	output.Body.Document = WorkflowDocumentInput{
		SchemaVersion: document.SchemaVersion,
		Name:          document.Name,
		Nodes:         document.Nodes,
		Connections:   document.Connections,
		Settings:      document.Settings,
	}
	return output, nil
}

func (handler *Datastores) registerEndpointWorkflow(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-datastore-endpoint-workflow", Method: http.MethodGet, Path: "/datastores/{id}/endpoint-workflow",
		Summary: "Draft a REST API for a datastore",
		Description: "Returns a workflow draft that serves the data table as a REST resource: list (keyset pages), get, create, update and delete, each an API Endpoint with a request schema built from the table's columns. " +
			"Nothing is saved; create the draft with POST /workflows and activate it.",
		Tags: []string{"Datastores"},
	}, handler.EndpointWorkflow)
}
