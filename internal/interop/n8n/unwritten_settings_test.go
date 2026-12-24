package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A setting that says no more than its default, however it is stored, one that
// goes out in other words, and one that the node does not read are no losses.
func TestAnExportReportsNoSettingThatIsNoLoss(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	for name, test := range map[string]struct {
		nodeType string
		// lossless holds settings the report has no reason to name, and lost ones
		// it has.
		lossless, lost []map[string]any
		field          string
	}{
		"a date format in other words": {"kilasflow.dateTime", []map[string]any{
			{"operation": "formatDate", "format": "yyyy-MM-ddTHH:mm:ssZZ"},
		}, nil, "format"},
		"a number as text": {"kilasflow.postgres", []map[string]any{
			{"operation": "executeQuery", "query": "SELECT 1", "statementTimeoutSeconds": "30"},
			{"operation": "executeQuery", "query": "SELECT 1", "statementTimeoutSeconds": " 30.0 "},
		}, []map[string]any{
			{"operation": "executeQuery", "query": "SELECT 1", "statementTimeoutSeconds": "31"},
			{"operation": "executeQuery", "query": "SELECT 1", "statementTimeoutSeconds": 31},
		}, "statementTimeoutSeconds"},
		"a switch as text": {"kilasflow.lmChatOpenAi", []map[string]any{
			{"stream": "true"}, {"stream": true},
		}, []map[string]any{{"stream": "false"}, {"stream": false}}, "stream"},
		"a switch without a default as text": {"kilasflow.httpTool", []map[string]any{
			{"url": "https://example.com", "fullResponse": "false"},
		}, []map[string]any{{"url": "https://example.com", "fullResponse": "true"}}, "fullResponse"},
		"a filter without a rule": {"kilasflow.webhook", []map[string]any{
			{"path": "a", "triggerFilter": map[string]any{}},
			{"path": "a", "triggerFilter": map[string]any{"combinator": "and", "conditions": []any{}}},
		}, []map[string]any{{"path": "a", "triggerFilter": map[string]any{"combinator": "and", "conditions": []any{map[string]any{"leftValue": "a"}}}}}, "triggerFilter"},
		"a metadata filter without a key": {"kilasflow.vectorStore", []map[string]any{
			{"mode": "load", "metadataFilter": "{}"}, {"mode": "load", "metadataFilter": " { } "}, {"mode": "load", "metadataFilter": map[string]any{}},
		}, []map[string]any{{"mode": "load", "metadataFilter": `{"a":1}`}}, "metadataFilter"},
		"a metadata filter without a key, on insert": {"kilasflow.vectorStorePinecone", []map[string]any{
			{"mode": "insert", "metadataFilter": "{}"},
		}, []map[string]any{{"mode": "insert", "metadataFilter": `{"a":1}`}}, "metadataFilter"},
		"a sign-in that is not used": {"kilasflow.httpRequest", []map[string]any{
			{"url": "https://example.com", "genericAuthType": "httpBasicAuth"},
			{"url": "https://example.com", "authentication": "none", "genericAuthType": "httpBasicAuth"},
			{"url": "https://example.com", "authentication": "predefinedCredentialType", "nodeCredentialType": "slackApi", "genericAuthType": "httpBasicAuth"},
		}, nil, "genericAuthType"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			said := func(parameters map[string]any) bool {
				_, lossy := exportOf(t, catalogue, workflow.Node{ID: "a", Name: "N", Type: test.nodeType, TypeVersion: workflow.V(1), Parameters: parameters})
				for _, loss := range lossy {
					if loss.Field == test.field {
						return true
					}
				}
				return false
			}
			for _, parameters := range test.lossless {
				if said(parameters) {
					t.Errorf("%v: the report names %s", parameters, test.field)
				}
			}
			for _, parameters := range test.lost {
				if !said(parameters) {
					t.Errorf("%v: the report does not name %s", parameters, test.field)
				}
			}
		})
	}
}
