package handlers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/conditions"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/runcode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// This file is the dry run an agent needs before it saves: `POST
// /workflows/validate` compiles the document the caller supplies and answers
// what the compiler said, saving nothing.
//
// It exists because the loop's other two verbs both *write* — a save appends a
// revision and a run spends an execution — so before this operation the only
// way to ask "would this graph run" was to change the workflow and find out.
//
// Beyond what the compiler checks, it reads every expression without running
// it (see expressionDiagnostics) and builds every Go Code node (checkCode):
// both fail a node on every item, and neither belongs in the compiler that
// every run goes through.
//
// The diagnostics are the import path's (`n8n.ImportIssue`), the same type
// `workflow import` reports and a revision's stored report holds, and the
// severity is the same vocabulary. A second diagnostic type for the same
// question would be a second thing for the editor, the CLI and the import
// report to render, and they would drift.

// validationDocumentID stands in for the identity a create would assign.
//
// A draft posted to /workflows carries no id — POST assigns it — so the
// compiler, which requires one, is given the same placeholder the save path
// uses (workflow.ValidateDraftWithServerID). Nothing is stored under it.
const validationDocumentID = "workflow-server-assigned"

// ValidateWorkflowResource is the whole answer to a dry run: whether the
// document would compile, and every reason it would not.
type ValidateWorkflowResource struct {
	Valid bool `json:"valid" doc:"True when the document compiles and would run"`
	// Diagnostics is never nil, so a client renders one shape on both answers.
	Diagnostics []n8n.ImportIssue `json:"diagnostics" doc:"What the compiler refused, and every expression that does not parse, reads a name that means nothing or names a node the workflow does not have, stated as the import report states it: severity blocking, the node where one is named, the field as a JSON pointer, and the reason naming the node and the parameter by its label"`
	// Warnings never make a document invalid. They are what this dry run could
	// not prove to fail or to work, kept apart from Diagnostics because the import vocabulary has
	// no severity for "unchecked", and borrowing one would misreport it.
	Warnings []ValidationWarning `json:"warnings,omitempty" doc:"What may still fail, or not do what was meant: a credential that is gone or not connected, a parameter or a choice the node doesn't have, an expression stored as plain text, a text in an on/off or a number setting that is neither, a Go Code node this server has no toolchain to compile, and a name that means nothing in a part of an expression that only some items reach. A warning never makes the document invalid"`
}

// ValidationWarning is one thing the dry run left unproven.
type ValidationWarning struct {
	NodeID string `json:"nodeId,omitempty"`
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}

// CodeChecker builds a Go Code node's source the way a run would, so the dry
// run can report a compile error before anything runs.
//
// It answers nil when the source compiled, a *runcode.CompileError when the
// user's code is wrong, and any other error when the source could not be
// checked at all, such as on a deployment with no Go toolchain.
// nodes.CodeExecutor is the production implementation: it builds through the
// same artifact cache a run reads, so a dry run's build is the run's cache
// hit.
//
// Only this operation builds. A save must never wait on a compiler (see
// validateCodeConfiguration in nodes), and validate is the one request whose
// whole purpose is to ask.
type CodeChecker interface {
	CheckCode(ctx context.Context, source string) error
}

type validateWorkflowInput struct {
	Body WorkflowDocumentInput
}

type validateWorkflowOutput struct {
	Body ValidateWorkflowResource
}

// ValidateDocument compiles a supplied draft and reports the diagnostics
// without saving anything.
//
// The catalogue is narrowed to the caller's tenant, which is the half of this
// answer a local check cannot give: a document that references a node this
// tenant may not use has to say so here, because activation would refuse it
// later with the same message and no explanation of why.
func (handler *Workflows) ValidateDocument(ctx context.Context, input *validateWorkflowInput) (*validateWorkflowOutput, error) {
	if handler.workflows == nil {
		return nil, huma.Error503ServiceUnavailable("workflow service unavailable")
	}
	if handler.catalog == nil {
		return nil, huma.Error503ServiceUnavailable("node catalogue unavailable")
	}
	tenant := handler.tenant(ctx)
	document := input.Body.document(validationDocumentID)

	// Compile runs the whole check activation runs — the same compiler, the
	// same tenant-narrowed catalogue. A document that does not even decode as a
	// draft is reported as a diagnostic rather than as a failed request: the
	// caller asked what is wrong with it, and "this field is missing" is that
	// answer.
	_, err := workflow.Compile(document, workflow.CatalogFor(handler.catalog, tenant.ID))

	var validation *workflow.ValidationErrors
	diagnostics := []n8n.ImportIssue{}
	switch {
	case err == nil:
	case errors.As(err, &validation):
		for _, issue := range validation.Issues {
			diagnostics = append(diagnostics, n8n.ImportIssue{
				Severity: n8n.SeverityBlocking,
				NodeID:   issue.NodeID,
				Field:    issue.Path,
				Reason:   issue.Message,
			})
		}
	default:
		// A structurally unreadable draft has no issue list to walk: it never
		// reached the graph, so there is no element to name.
		diagnostics = append(diagnostics, n8n.ImportIssue{
			Severity: n8n.SeverityBlocking,
			Reason:   err.Error(),
		})
	}

	// A draft that never reached the graph has no node worth building, and
	// no expression worth reading.
	var warnings []ValidationWarning
	if err == nil || validation != nil {
		read, unsure := expressionDiagnostics(document, workflow.CatalogFor(handler.catalog, tenant.ID))
		compiled, unchecked := handler.checkCode(ctx, document, validation)
		diagnostics = append(append(diagnostics, read...), compiled...)
		warnings = append(unsure, unchecked...)
		warnings = append(warnings, runtimeWarnings(document)...)
		warnings = append(warnings, textExpressionWarnings(document, workflow.CatalogFor(handler.catalog, tenant.ID))...)
		warnings = append(warnings, unreadTextWarnings(document, workflow.CatalogFor(handler.catalog, tenant.ID))...)
		warnings = append(warnings, unknownParameterWarnings(document, handler.catalog)...)
		warnings = append(warnings, handler.credentialWarnings(ctx, tenant, document)...)
	}
	return &validateWorkflowOutput{Body: ValidateWorkflowResource{
		Valid: len(diagnostics) == 0, Diagnostics: diagnostics, Warnings: warnings,
	}}, nil
}

// checkCode builds every Go Code node that would run and reports what the
// toolchain said, at the user's own line (runcode.Wrap puts the body there).
//
// A node the compiler already refused is skipped, because its source is not
// worth building and the user would read one problem twice; so is a disabled
// node, because it never runs. A build that could not happen is a warning: an
// install with no toolchain may still run the node from its artifact cache,
// and refusing every Code node there would refuse documents that work.
func (handler *Workflows) checkCode(ctx context.Context, document workflow.Document, refused *workflow.ValidationErrors) ([]n8n.ImportIssue, []ValidationWarning) {
	if handler.code == nil {
		return nil, nil
	}
	alreadyRefused := map[string]bool{}
	if refused != nil {
		for _, issue := range refused.Issues {
			alreadyRefused[issue.NodeID] = true
		}
	}
	var diagnostics []n8n.ImportIssue
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		if candidate.Type != nodes.CodeNodeType || candidate.Disabled || alreadyRefused[candidate.ID] {
			continue
		}
		source, _ := candidate.Parameters["code"].(string)
		field := fmt.Sprintf("/nodes/%d/parameters/code", index)
		err := handler.code.CheckCode(ctx, source)
		var compileError *runcode.CompileError
		switch {
		case err == nil:
		case errors.As(err, &compileError):
			diagnostics = append(diagnostics, n8n.ImportIssue{
				Severity: n8n.SeverityBlocking,
				NodeID:   candidate.ID,
				Field:    field,
				Reason:   fmt.Sprintf("node %q %v", candidate.ID, compileError),
			})
		default:
			warnings = append(warnings, ValidationWarning{
				NodeID: candidate.ID,
				Field:  field,
				Reason: fmt.Sprintf("node %q was not compiled, so a compile error would show only when it runs: %v", candidate.ID, err),
			})
		}
	}
	return diagnostics, warnings
}

// runtimeWarnings names what the compiler lets through and a run then stops
// at. They are warnings because activation accepts such a document too: a
// workflow imported without its credentials can be saved and switched on.
func runtimeWarnings(document workflow.Document) []ValidationWarning {
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		if candidate.Disabled {
			continue
		}
		if candidate.Type == "kilasflow.httpRequest" && candidate.Parameters["authentication"] != "none" {
			chosen, _ := candidate.Parameters["genericAuthType"].(string)
			if chosen == "" && candidate.Parameters["authentication"] == "predefinedCredentialType" {
				chosen, _ = candidate.Parameters["nodeCredentialType"].(string)
			}
			if chosen != "" && strings.TrimSpace(candidate.Credentials[chosen]) == "" {
				warnings = append(warnings, ValidationWarning{
					NodeID: candidate.ID, Field: fmt.Sprintf("/nodes/%d/credentials/%s", index, chosen),
					Reason: fmt.Sprintf("node %q signs its request with a %s credential and has none, so a run stops there", candidate.ID, chosen),
				})
			}
		}
		for _, operator := range conditionOperators(candidate.Parameters) {
			if !conditions.Supported(operator) {
				warnings = append(warnings, ValidationWarning{
					NodeID: candidate.ID, Field: fmt.Sprintf("/nodes/%d/parameters", index),
					Reason: fmt.Sprintf("node %q compares with the operation %q, which a %s value does not have, so a run stops there",
						candidate.ID, operator.Operation, operator.Type),
				})
			}
		}
	}
	return warnings
}

// conditionOperators finds the operators of every condition in a node's
// parameters, wherever the node keeps them: a Filter in conditions, a Switch in
// each of its rules. The operator's own shape is what tells a condition from
// any other list.
func conditionOperators(value any) []conditions.Operator {
	var found []conditions.Operator
	switch typed := value.(type) {
	case map[string]any:
		if operator, ok := typed["operator"].(map[string]any); ok {
			kind, hasKind := operator["type"].(string)
			operation, hasOperation := operator["operation"].(string)
			if _, compares := typed["leftValue"]; compares && hasKind && hasOperation {
				found = append(found, conditions.Operator{Type: conditions.ValueType(kind), Operation: operation})
			}
		}
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			found = append(found, conditionOperators(typed[key])...)
		}
	case []any:
		for _, inner := range typed {
			found = append(found, conditionOperators(inner)...)
		}
	}
	return found
}
