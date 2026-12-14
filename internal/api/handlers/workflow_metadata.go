package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file is host metadata on workflows (FEAT-7t0xks): the embedding host's
// own key/value map — an external reference, a folder, a flag — set on create
// and with PUT /workflows/{id}/metadata, filtered by in GET /workflows, and
// handed back by the POST /events fan-out.
//
// It belongs to the host, so only an unconfined caller writes it: the tenant's
// own key, or the signed-in dashboard, which acts as the tenant. An embed
// session and a scoped key (an agent token) are refused, the same way they
// are refused activation: a host may route its own traffic by these keys
// ("this workflow takes over the reply"), and a credential handed to an end
// user's browser or to an agent must not be able to re-route it. A scoped key
// reads metadata, since it acts for the tenant; an embed session does not see
// it at all, since the map is the host's and the session is its customer's.
//
// Metadata is not part of the document. A save does not carry it and appends
// no change to it, a restore does not roll it back, and setting it appends no
// revision.

// metadataDoc is the shared description of the field, kept in one place so the
// create body and the metadata operation cannot document two different rules.
const metadataDoc = "The host's own key/value labels for this workflow, such as an external reference, a folder or a flag. " +
	"At most 32 keys; each key 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -; each value at most 512 bytes; " +
	"at most 8 KiB as JSON. Not part of the workflow document or its revisions. " +
	"Set only with the tenant's own key or the dashboard: an embed session or an agent token is refused with 403. " +
	"Filter the list by it with ?metadata=key=value."

// workflowCreateInput is the create body: the document, and optionally the
// host metadata the new workflow starts with. It is the document input plus
// one field rather than a field on the document input itself because a save,
// a validation and a draft run take that input too, and none of them sets
// metadata.
type workflowCreateInput struct {
	WorkflowDocumentInput
	Metadata map[string]string `json:"metadata,omitempty" doc:"Host metadata the new workflow starts with. Absent or empty means none. Set it in the same request rather than afterwards so the workflow never exists unlabelled. Same rules as PUT /workflows/{id}/metadata."`
}

// setWorkflowMetadataInput replaces a workflow's host metadata.
type setWorkflowMetadataInput struct {
	ID   string `path:"id" minLength:"1" doc:"Workflow identifier"`
	Body struct {
		Metadata map[string]string `json:"metadata" required:"true" doc:"The workflow's whole host metadata after this request: keys absent here are removed, and an empty object clears it."`
	}
}

// SetMetadata replaces a workflow's host metadata without appending a revision.
func (handler *Workflows) SetMetadata(ctx context.Context, input *setWorkflowMetadataInput) (*workflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	if err := hostMetadataAuthorityProblem(ctx); err != nil {
		return nil, err
	}
	if err := workflow.ValidateMetadata(input.Body.Metadata); err != nil {
		return nil, metadataProblem(ctx, err, "body.metadata")
	}
	store, ok := handler.workflows.(repository.WorkflowMetadataStore)
	if !ok {
		return nil, huma.Error503ServiceUnavailable("workflow storage cannot hold host metadata")
	}
	stored, err := store.SetMetadata(ctx, handler.tenant(ctx), input.ID, input.Body.Metadata)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &workflowOutput{Body: workflowResource(ctx, stored)}, nil
}

// hostMetadataAuthorityProblem refuses a metadata write from a confined
// caller. It is 403, before the map is looked at: what the caller may do is a
// question about its authority, and answering it first keeps a refusal from
// reading as a validation error the caller can fix.
func hostMetadataAuthorityProblem(ctx context.Context) error {
	if _, _, caller, confined := confinedCaller(ctx); confined {
		return huma.Error403Forbidden(caller + " cannot set host metadata: it belongs to the host and is set with the tenant's own key")
	}
	return nil
}

// metadataProblem renders a refused metadata map as a 422 with one error per
// issue, each located at the entry it is about (body.metadata.folder), the
// notation huma's own validator uses, so a host places it the same way.
func metadataProblem(ctx context.Context, err error, location string) error {
	var refused *workflow.MetadataError
	if !errors.As(err, &refused) {
		return serverProblem(ctx, "workflow metadata could not be checked", err)
	}
	problem := &huma.ErrorModel{
		Status: http.StatusUnprocessableEntity,
		Title:  http.StatusText(http.StatusUnprocessableEntity),
		Detail: refused.Error(),
	}
	for _, issue := range refused.Issues {
		problem.Errors = append(problem.Errors, &huma.ErrorDetail{Message: issue.Message, Location: location + issue.Path})
	}
	return problem
}

// metadataMatches parses the list's ?metadata= conditions: key=value for an
// exact value, or a bare key for any value. The key is everything before the
// first "=", which is why "=" is outside the key alphabet; the value is the
// rest, so a value may itself contain "=".
func metadataMatches(conditions []string) ([]repository.MetadataMatch, error) {
	if len(conditions) == 0 {
		return nil, nil
	}
	matches := make([]repository.MetadataMatch, 0, len(conditions))
	problem := &huma.ErrorModel{Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity)}
	for index, condition := range conditions {
		key, value, hasValue := strings.Cut(condition, "=")
		if !workflow.ValidMetadataKey(key) {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{
				Message: fmt.Sprintf("metadata filter %q must be key=value or key, with a key of 1 to %d characters from A-Z, a-z, 0-9, _ . : and -",
					condition, workflow.MaxMetadataKeyLength),
				Location: fmt.Sprintf("query.metadata[%d]", index),
			})
			continue
		}
		if len(value) > workflow.MaxMetadataValueBytes {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{
				Message:  fmt.Sprintf("metadata filter value of %q must not be longer than %d bytes", key, workflow.MaxMetadataValueBytes),
				Location: fmt.Sprintf("query.metadata[%d]", index),
			})
			continue
		}
		matches = append(matches, repository.MetadataMatch{Key: key, Value: value, AnyValue: !hasValue})
	}
	if len(problem.Errors) > 0 {
		problem.Detail = problem.Errors[0].Message
		return nil, problem
	}
	return matches, nil
}

// visibleMetadata is the metadata a caller is shown: none to an embed session,
// whose holder is the host's customer rather than the host.
func visibleMetadata(ctx context.Context, metadata map[string]string) map[string]string {
	if _, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		return nil
	}
	return metadata
}
