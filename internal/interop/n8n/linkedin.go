package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// LinkedInNodeType is the native node n8n's LinkedIn node imports onto.
const LinkedInNodeType = nodes.LinkedInNodeType

const linkedInRefusalTail = "; it was imported as an unsupported placeholder so nothing is posted differently from how it was written"

// linkedInTopLevel are the parameters n8n's LinkedIn node (version 1) has.
var linkedInTopLevel = map[string]bool{
	"authentication": true, "resource": true, "operation": true, "postAs": true, "person": true,
	"organization": true, "text": true, "shareMediaCategory": true, "binaryPropertyName": true, "additionalFields": true,
}

// refuseUnsupportedLinkedIn names what the native node does not run: a
// resource, operation or media category other than n8n's own, and an
// additional field it does not send. A post published without a part its
// author asked for cannot be taken back, so those arrive as the placeholder.
func refuseUnsupportedLinkedIn(node Node) string {
	for _, key := range []string{"authentication", "resource", "operation", "shareMediaCategory", "postAs"} {
		value, expression := chatSelector(node, key, nodes.LinkedInSelectorDefaults[key])
		if expression {
			continue
		}
		if !slices.Contains(nodes.LinkedInSelectorValues[key], value) {
			return fmt.Sprintf("this LinkedIn node's %s is %q, which KilasFlow's LinkedIn node does not run (it creates posts as a person or an organization, "+
				"with text alone, an article or an image)", key, value) + linkedInRefusalTail
		}
	}
	known := map[string]bool{}
	for _, key := range nodes.LinkedInAdditionalFields {
		known[key] = true
	}
	if unknown := unknownKeys(node.Parameters["additionalFields"], known); len(unknown) > 0 {
		return fmt.Sprintf("this LinkedIn node sets %s, which KilasFlow's LinkedIn node does not send", strings.Join(unknown, ", ")) + linkedInRefusalTail
	}
	return ""
}

// linkedInToKilas carries the parameters across under n8n's names. The
// native node has n8n's defaults, so what the file left out stays out; what
// the node does not read is named, and what n8n itself would not have sent
// for the node as written is said so.
func linkedInToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters))
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		if !linkedInTopLevel[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("n8n's LinkedIn node has no parameter %q that this server knows of, so it was not carried", key),
			})
			continue
		}
		parameters[key] = fromN8NTree(node.Parameters[key])
	}
	postAs, postAsExpression := chatSelector(node, "postAs", nodes.LinkedInSelectorDefaults["postAs"])
	fields, _ := node.Parameters["additionalFields"].(map[string]any)
	if visibility, _ := fields["visibility"].(string); !postAsExpression && postAs == "organization" && visibility != "" && visibility != "PUBLIC" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "additionalFields.visibility",
			Reason: fmt.Sprintf("visibility %s applies to a member's post: an organization's post is public, in n8n and here", visibility),
		})
	}
	if !postAsExpression && postAs == "person" {
		if person := strings.TrimSpace(stringParameter(node.Parameters, "person")); person == "" {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "person",
				Reason: "no person is chosen: the post is made as the member the credential's token belongs to, " +
					"which needs a token granted the openid and profile scopes",
			})
		}
	}
	if media, _ := chatSelector(node, "shareMediaCategory", "NONE"); media == "ARTICLE" && strings.TrimSpace(stringParameter(fields, "originalUrl")) == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "additionalFields.originalUrl",
			Reason: "this article post has no Original URL, which LinkedIn needs to share an article; set one before activating",
		})
	}
	for _, note := range credentialNotes(node, LinkedInNodeType) {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "credentials", Reason: note})
	}
	if len(parameters) == 0 {
		return nil, issues
	}
	return parameters, issues
}

// linkedInToN8N writes the node back under the same keys, restoring the `=`
// on an expression. The API version is this server's own setting.
func linkedInToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	var lossy []Lossy
	if version, present := parameters["apiVersion"]; present {
		delete(parameters, "apiVersion")
		if text, _ := version.(string); strings.TrimSpace(text) != "" {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "apiVersion",
				Reason: "n8n's LinkedIn node sends a LinkedIn-Version of its own and has no setting for it, so the API version was not exported",
			})
		}
	}
	if len(parameters) == 0 {
		return nil, lossy
	}
	return parameters, lossy
}
