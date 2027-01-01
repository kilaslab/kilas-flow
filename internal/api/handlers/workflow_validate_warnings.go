package handlers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The editor helps a person past these before a document exists: it makes an
// expression out of `{{` as it is typed, and shows on the node that its
// credential is gone or not connected. Whoever writes the document elsewhere, an
// agent above all, gets a run that sends the braces as they are, or stops.

// literalTemplate is an expression's braces around something only an expression
// reads. Braces alone are common in text that is sent on: a message template of
// another service has its own.
var literalTemplate = regexp.MustCompile(`\{\{[^{}]*\$(?:json|node|input|items|binary|now|today|vars|workflow|execution|runIndex|itemIndex|\()`)

// literalTemplateWarnings names the fixed texts that hold an expression, which
// is sent as it is written. Code is left alone: it may build such a text.
func literalTemplateWarnings(document workflow.Document) []ValidationWarning {
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		if candidate.Disabled || candidate.Type == nodes.StickyNoteNodeType {
			continue
		}
		var walk func(value any, path []any)
		walk = func(value any, path []any) {
			if expression.IsExpression(value) {
				return
			}
			switch typed := value.(type) {
			case map[string]any:
				for _, key := range slices.Sorted(maps.Keys(typed)) {
					if !strings.HasSuffix(strings.ToLower(key), "code") {
						walk(typed[key], append(slices.Clone(path), key))
					}
				}
			case []any:
				for position, entry := range typed {
					walk(entry, append(slices.Clone(path), position))
				}
			case string:
				if literalTemplate.MatchString(typed) {
					warnings = append(warnings, ValidationWarning{
						NodeID: candidate.ID, Field: parameterPointer(index, path),
						Reason: fmt.Sprintf(`node %q: parameter %q holds an expression as plain text, so it is used as it is written. To have it worked out, store {"mode":"expression","value":"…"} there`,
							candidate.Name, expression.PathString(path)),
					})
				}
			}
		}
		walk(candidate.Parameters, nil)
	}
	return warnings
}

// mostCredentialsChecked bounds the reads one dry run makes of the store.
const mostCredentialsChecked = 50

// credentialWarnings names the attached credentials a run would stop at: one
// that is not there, and one that a person still has to connect.
//
// An embed session is told nothing here. Its grant says which credentials it may
// know of, and whether any other exists is not its to learn.
func (handler *Workflows) credentialWarnings(ctx context.Context, tenant repository.TenantScope, document workflow.Document) []ValidationWarning {
	if _, embedded := middleware.EmbedSessionFrom(ctx); embedded || handler.credentials == nil {
		return nil
	}
	problems := map[string]string{}
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		if candidate.Disabled {
			continue
		}
		for _, credentialType := range slices.Sorted(maps.Keys(candidate.Credentials)) {
			id := strings.TrimSpace(candidate.Credentials[credentialType])
			if id == "" {
				continue
			}
			problem, known := problems[id]
			if !known {
				if len(problems) == mostCredentialsChecked {
					return warnings
				}
				problem = handler.credentialProblem(ctx, tenant, id)
				problems[id] = problem
			}
			if problem != "" {
				warnings = append(warnings, ValidationWarning{
					NodeID: candidate.ID, Field: fmt.Sprintf("/nodes/%d/credentials/%s", index, credentialType),
					Reason: fmt.Sprintf("node %q: %s, so a run stops there", candidate.Name, problem),
				})
			}
		}
	}
	return warnings
}

// credentialProblem is why a run could not use a stored credential, or "". A
// store that cannot be read is not the document's problem.
func (handler *Workflows) credentialProblem(ctx context.Context, tenant repository.TenantScope, id string) string {
	record, err := handler.credentials.Get(ctx, tenant, id)
	if errors.Is(err, repository.ErrNotFound) {
		return fmt.Sprintf("the credential %s does not exist in this workspace", id)
	}
	if err != nil {
		return ""
	}
	if connected, isOAuth := credentials.OAuthConnected(record); isOAuth && !connected {
		return fmt.Sprintf("the credential %q is not connected yet: a person opens it on the Credentials page and presses Connect", record.Name)
	}
	return ""
}
