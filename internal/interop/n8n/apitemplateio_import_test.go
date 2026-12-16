package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const apiTemplateIoN8NType = "n8n-nodes-base.apiTemplateIo"

// The shapes the template library uses (an image with overrides, a PDF from
// JSON properties) and the rows forms import as the native node with nothing
// blocking, pass the node's validation, and go back out as they came.
func TestAPITemplateIoShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	if n8n.APITemplateIoNodeType != nodes.APITemplateIoNodeType {
		t.Fatalf("the adapter names %q and the node pack %q", n8n.APITemplateIoNodeType, nodes.APITemplateIoNodeType)
	}
	definition, found := registry(t).Get(nodes.APITemplateIoNodeType, workflow.V(1))
	if !found {
		t.Fatal("the APITemplate.io node is not registered")
	}
	for _, test := range []struct{ name, parameters string }{
		{"an image by its defaults", `{"imageTemplateId":"79667b2b1876e347"}`},
		{"an image with JSON overrides", `{"imageTemplateId":"79667b2b1876e347","jsonParameters":true,
			"overridesJson":"=[{\"name\":\"text_1\",\"text\":\"{{ $json.title }}\"}]"}`},
		{"an image with override rows", `{"imageTemplateId":"tpl","overridesUi":{"overrideValues":[
			{"propertiesUi":{"propertyValues":[{"key":"name","value":"text_1"},{"key":"text","value":"={{ $json.title }}"}]}}]}}`},
		{"a PDF from JSON", `{"resource":"pdf","pdfTemplateId":"pdf-1","jsonParameters":true,"propertiesJson":"={{ JSON.stringify($json) }}",
			"download":true,"binaryProperty":"invoice","options":{"fileName":"={{ $json.id }}.pdf"}}`},
		{"a PDF from rows", `{"resource":"pdf","operation":"create","pdfTemplateId":"pdf-1",
			"propertiesUi":{"propertyValues":[{"key":"name","value":"Ann"}]}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, apiTemplateIoN8NType, 1, test.parameters)
			if imported.Type != nodes.APITemplateIoNodeType {
				t.Fatalf("imported as %q: %+v", imported.Type, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
				t.Fatalf("blocking issues = %+v", blocking)
			}
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Field != "credentials" {
					t.Errorf("issue %s %s: %s", issue.Severity, issue.Field, issue.Reason)
				}
			}
			if err := definition.Validate(imported); err != nil {
				t.Errorf("Validate() error = %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != apiTemplateIoN8NType || exported.TypeVersion != 1 {
				t.Fatalf("exported as %s v%v", exported.Type, exported.TypeVersion)
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(test.parameters), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("round trip = %#v, want %#v", exported.Parameters, want)
			}
		})
	}
}

// An expression as the resource is carried, with a note that it is now
// worked out for each item.
func TestAPITemplateIoNotesAnExpressionResource(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, apiTemplateIoN8NType, 1, `{"resource":"={{ $json.kind }}","imageTemplateId":"a","pdfTemplateId":"b"}`)
	if imported.Type != nodes.APITemplateIoNodeType {
		t.Fatalf("imported as %q: %+v", imported.Type, result.Unsupported)
	}
	lossy := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy && issue.Field == "resource" {
			lossy = true
		}
	}
	if !lossy {
		t.Errorf("no note on the expression resource: %+v", result.Unsupported)
	}
}

// What the native node does not do imports as a placeholder that says why.
func TestAPITemplateIoRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		version          float64
		reason           string
	}{
		{"the account", `{"resource":"account","operation":"get"}`, 1, "account's information"},
		{"another resource", `{"resource":"video"}`, 1, `resource is "video"`},
		{"another operation", `{"operation":"delete","imageTemplateId":"a"}`, 1, "image: delete"},
		{"a parameter it does not read", `{"imageTemplateId":"a","webhookUrl":"https://example.com"}`, 1, `sets "webhookUrl"`},
		{"an option it does not read", `{"imageTemplateId":"a","download":true,"options":{"fileName":"a.png","expiration":5}}`, 1, `option "expiration"`},
		{"another version", `{"imageTemplateId":"a"}`, 2, "version 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, apiTemplateIoN8NType, test.version, test.parameters)
			if imported.Type == nodes.APITemplateIoNodeType {
				t.Fatalf("imported as the native node: %#v", imported.Parameters)
			}
			found := false
			for _, issue := range blockingFor(result, "Legacy") {
				if strings.Contains(issue.Reason, test.reason) {
					found = true
				}
			}
			if !found {
				t.Errorf("blocking issues = %+v, want one naming %q", blockingFor(result, "Legacy"), test.reason)
			}
		})
	}
}
