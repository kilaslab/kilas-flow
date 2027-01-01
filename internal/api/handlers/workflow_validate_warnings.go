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
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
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

// readThoughNotOffered are parameters a node reads in a document from before, or
// from an import, and doesn't show.
var readThoughNotOffered = map[string][]string{
	nodes.EmbeddingsNodeType:    {"mode"},
	"kilasflow.merge":           {"combineBy"},
	nodes.RespondToChatNodeType: {"waitUserReply"},
	nodes.GoogleDriveNodeType:   {"changeFileContent", "inputDataFieldName", "newUpdatedFileName", "permissionsUi", "query"},
}

// choicesOf is what a parameter can be set to, or nil when it takes more than a
// fixed list. A node may declare one key several times, each with the choices of
// another operation.
func choicesOf(key string, known []property.PropertyDefinition) []string {
	var offered []string
	for _, declared := range known {
		if declared.Key != key {
			continue
		}
		if declared.Kind != property.KindOptions || len(declared.Options) == 0 || declared.LoadOptions != nil {
			return nil
		}
		for _, option := range declared.Options {
			if !slices.Contains(offered, option.Value) {
				offered = append(offered, option.Value)
			}
		}
	}
	return offered
}

// unknownParameterWarnings names the parameters a node doesn't have, and the
// choices it doesn't offer. They are
// kept and do nothing, and whoever wrote them from memory, or from another
// product's documentation, sees a run that succeeds without them.
func unknownParameterWarnings(document workflow.Document, catalog workflow.Catalog) []ValidationWarning {
	definitions, ok := catalog.(interface {
		Resolve(nodeType string, version workflow.TypeVersion) (node.Definition, bool)
	})
	if !ok {
		return nil
	}
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		definition, found := definitions.Resolve(candidate.Type, candidate.TypeVersion)
		if !found || candidate.Disabled {
			continue
		}
		check := func(values map[string]any, known []property.PropertyDefinition, path []any, what string) {
			for _, key := range slices.Sorted(maps.Keys(values)) {
				if nothingSet(values[key]) || slices.Contains(readThoughNotOffered[candidate.Type], key) || slices.ContainsFunc(known, func(declared property.PropertyDefinition) bool { return declared.Key == key }) {
					continue
				}
				here := append(slices.Clone(path), key)
				reason := fmt.Sprintf("node %q has no %s %q", candidate.Name, what, expression.PathString(here))
				if near := nearestParameter(key, known); near != "" {
					reason += fmt.Sprintf(", but it has %q", near)
				}
				reason += ": what it doesn't know, it ignores"
				warnings = append(warnings, ValidationWarning{NodeID: candidate.ID, Field: parameterPointer(index, here), Reason: reason})
			}
		}
		choices := func(values map[string]any, known []property.PropertyDefinition, path []any) {
			for _, key := range slices.Sorted(maps.Keys(values)) {
				chosen, _ := values[key].(string)
				offered := choicesOf(key, known)
				if chosen == "" || offered == nil || slices.Contains(offered, chosen) {
					continue
				}
				here := append(slices.Clone(path), key)
				warnings = append(warnings, ValidationWarning{NodeID: candidate.ID, Field: parameterPointer(index, here), Reason: fmt.Sprintf(
					"node %q has %q set to %q, which is none of its choices: %s", candidate.Name, expression.PathString(here), chosen, strings.Join(offered, ", "))})
			}
		}
		check(candidate.Parameters, definition.Parameters, nil, "parameter")
		choices(candidate.Parameters, definition.Parameters, nil)
		for _, declared := range definition.Parameters {
			if options, set := candidate.Parameters[declared.Key].(map[string]any); set && declared.Kind == property.KindCollection && !expression.IsExpression(options) {
				check(options, declared.Fields, []any{declared.Key}, "option")
				choices(options, declared.Fields, []any{declared.Key})
			}
		}
	}
	return warnings
}

// nothingSet is a value that says nothing, such as the empty group another
// product writes for options nobody chose.
func nothingSet(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return typed == ""
	case map[string]any:
		return len(typed) == 0
	case []any:
		return len(typed) == 0
	}
	return false
}

// nearestParameter is the parameter a made-up name most likely meant: the
// longest one that is part of it, or that it is part of.
func nearestParameter(key string, known []property.PropertyDefinition) string {
	key, nearest := strings.ToLower(key), ""
	for _, declared := range known {
		name := strings.ToLower(declared.Key)
		if (strings.Contains(key, name) || strings.Contains(name, key)) && len(name) > len(nearest) {
			nearest = declared.Key
		}
	}
	return nearest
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
