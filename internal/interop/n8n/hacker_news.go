package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// HackerNewsNodeType is the native node an n8n Hacker News node imports onto.
// The mapping in n8n.go spells it out instead, because the node catalogue
// generator reads the type from there; the import tests check that a node
// imports as this type.
const HackerNewsNodeType = nodes.HackerNewsNodeType

// hackerNewsPublishedVersions are the typeVersions n8n's Hacker News node has.
var hackerNewsPublishedVersions = []float64{1}

// hackerNewsToKilas carries n8n's Hacker News node across under its own keys.
//
// The resource and operation are written down when the file left them out,
// as n8n's defaults, so the editor shows the fields the node reads; the
// export leaves them out again. A parameter the selected resource does not
// read is dropped and named. A resource, an operation or a tag the node does
// not run blocks activation by name: every one n8n offers is run here, so
// such a value can only come from a hand-edited file.
func hackerNewsToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters)+2)
	issues := make([]Unsupported, 0)

	resource, resourceIsExpression := chatSelector(node, "resource", nodes.HackerNewsDefaultResource)
	operation, operationIsExpression := "", false
	if !resourceIsExpression {
		operation, operationIsExpression = chatSelector(node, "operation", nodes.HackerNewsDefaultOperation(resource))
	}
	expression := resourceIsExpression || operationIsExpression
	if expression {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "resource",
			Reason: "the resource or operation is an expression: n8n worked it out once, from the first item, and ran every item with it; " +
				"this server works it out for each item, which differs only when the items disagree",
		})
	}

	known := map[string]bool{"resource": true, "operation": true}
	fields := map[string]bool{}
	if expression {
		for _, candidate := range []string{nodes.HackerNewsResourceAll, nodes.HackerNewsResourceArticle, nodes.HackerNewsResourceUser} {
			for _, key := range nodes.HackerNewsParameters(candidate) {
				known[key] = true
			}
			for _, key := range nodes.HackerNewsAdditionalFields(candidate) {
				fields[key] = true
			}
		}
	} else {
		switch {
		case nodes.HackerNewsDefaultOperation(resource) == "":
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "resource",
				Reason: fmt.Sprintf("this node's resource is %v, which the Hacker News node does not read: set it to all, article or user before activating",
					node.Parameters["resource"]),
			})
		case !nodes.HackerNewsSupports(resource, operation):
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "operation",
				Reason: fmt.Sprintf("this node's operation is %v, which the Hacker News node does not run on resource %s: set it to %s before activating",
					node.Parameters["operation"], resource, nodes.HackerNewsDefaultOperation(resource)),
			})
		}
		for _, key := range nodes.HackerNewsParameters(resource) {
			known[key] = true
		}
		for _, key := range nodes.HackerNewsAdditionalFields(resource) {
			fields[key] = true
		}
	}

	for _, key := range sortedKeys(node.Parameters) {
		if !known[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("n8n's Hacker News node does not read %q for resource %s, so it was not carried", key, resource),
			})
			continue
		}
		value := fromN8NTree(node.Parameters[key])
		if key == "additionalFields" {
			value = hackerNewsCarriedFields(node.Parameters[key], fields, &issues)
		}
		parameters[key] = value
	}
	if !resourceIsExpression {
		if _, present := parameters["resource"]; !present {
			parameters["resource"] = resource
		}
		if !operationIsExpression {
			if _, present := parameters["operation"]; !present && operation != "" {
				parameters["operation"] = operation
			}
		}
	}
	issues = append(issues, hackerNewsTagIssues(node.Parameters["additionalFields"])...)
	return parameters, issues
}

// hackerNewsCarriedFields keeps the additional fields the resource reads and
// names the rest.
func hackerNewsCarriedFields(raw any, known map[string]bool, issues *[]Unsupported) any {
	collection, isObject := raw.(map[string]any)
	if !isObject {
		return fromN8NTree(raw)
	}
	kept := make(map[string]any, len(collection))
	for _, key := range sortedKeys(collection) {
		if !known[key] {
			*issues = append(*issues, Unsupported{
				Severity: SeverityDropped, Field: "additionalFields." + key,
				Reason: fmt.Sprintf("n8n's Hacker News node does not read the additional field %q for this resource, so it was not carried", key),
			})
			continue
		}
		kept[key] = fromN8NTree(collection[key])
	}
	return kept
}

// hackerNewsTagIssues blocks a literal tag the search does not read.
func hackerNewsTagIssues(raw any) []Unsupported {
	collection, _ := raw.(map[string]any)
	tags, _ := collection["tags"].([]any)
	var unknown []string
	for _, tag := range tags {
		text, isText := tag.(string)
		if isText && (strings.HasPrefix(text, "=") || slices.Contains(nodes.HackerNewsTagValues(), text)) {
			continue
		}
		unknown = append(unknown, fmt.Sprint(tag))
	}
	if len(unknown) == 0 {
		return nil
	}
	return []Unsupported{{
		Severity: SeverityBlocking, Field: "additionalFields.tags",
		Reason: fmt.Sprintf("this node searches for the tags %s, which the Hacker News node does not read: use %s before activating",
			strings.Join(unknown, ", "), strings.Join(nodes.HackerNewsTagValues(), ", ")),
	}}
}

// hackerNewsToN8N writes the node back as n8n's version 1 saves it:
// expressions with their `=`, and the resource and operation left out where
// they are n8n's defaults.
func hackerNewsToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	resource, resourceIsText := parameters["resource"].(string)
	if !resourceIsText {
		return parameters, nil
	}
	if resource == nodes.HackerNewsDefaultResource {
		delete(parameters, "resource")
	}
	if resource == "" {
		resource = nodes.HackerNewsDefaultResource
	}
	if operation, _ := parameters["operation"].(string); operation != "" && operation == nodes.HackerNewsDefaultOperation(resource) {
		delete(parameters, "operation")
	}
	if len(parameters) == 0 {
		return nil, nil
	}
	return parameters, nil
}
