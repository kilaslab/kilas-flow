package workflow

import (
	"reflect"
	"strings"
	"testing"
)

func TestEndpointStreamNodesReadsTheListAsWritten(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		options any
		want    []string
	}{
		"no options":              {nil, nil},
		"empty":                   {map[string]any{"streamNodes": ""}, nil},
		"one":                     {map[string]any{"streamNodes": "Writer"}, []string{"Writer"}},
		"spaces and blanks":       {map[string]any{"streamNodes": " Writer ,, Summary , "}, []string{"Writer", "Summary"}},
		"repeats kept once":       {map[string]any{"streamNodes": "Writer, Summary, Writer"}, []string{"Writer", "Summary"}},
		"a name with spaces":      {map[string]any{"streamNodes": "Basic LLM Chain"}, []string{"Basic LLM Chain"}},
		"not text is not a list":  {map[string]any{"streamNodes": []any{"Writer"}}, nil},
		"options of another type": {"Writer", nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := EndpointStreamNodes(map[string]any{"options": test.options})
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("EndpointStreamNodes() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestOnlyAStreamingEndpointsNodeNamesAreChecked(t *testing.T) {
	t.Parallel()
	endpoint := func(mode, names string) IRNode {
		return IRNode{ID: "trigger", Name: "API Endpoint", Type: apiEndpointNodeType, Parameters: map[string]any{
			"responseMode": mode, "options": map[string]any{"streamNodes": names},
		}}
	}
	writer := IRNode{ID: "chain", Name: "Writer", Type: "kilasflow.chainLlm"}
	for name, test := range map[string]struct {
		nodes []IRNode
		want  string
	}{
		"every name found":                   {[]IRNode{endpoint("streaming", "Writer, API Endpoint"), writer}, ""},
		"a missing name":                     {[]IRNode{endpoint("streaming", "Writer, Ghost, Spook"), writer}, `"Ghost", "Spook"`},
		"names are matched exactly":          {[]IRNode{endpoint("streaming", "writer"), writer}, `"writer"`},
		"another mode keeps a stale list":    {[]IRNode{endpoint("lastNode", "Ghost"), writer}, ""},
		"a webhook is not an endpoint":       {[]IRNode{{ID: "hook", Name: "Hook", Type: "kilasflow.webhook", Parameters: map[string]any{"responseMode": "streaming", "options": map[string]any{"streamNodes": "Ghost"}}}}, ""},
		"no list streams every node, no err": {[]IRNode{endpoint("streaming", ""), writer}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			issues := &ValidationErrors{}
			validateEndpointStreamNodes(IR{Nodes: test.nodes}, issues)
			if test.want == "" {
				if len(issues.Issues) != 0 {
					t.Fatalf("issues = %+v, want none", issues.Issues)
				}
				return
			}
			if len(issues.Issues) != 1 {
				t.Fatalf("issues = %+v, want one", issues.Issues)
			}
			issue := issues.Issues[0]
			if !strings.HasSuffix(issue.Message, test.want) || issue.NodeID != "trigger" || issue.Path != "/nodes/0/parameters/options/streamNodes" {
				t.Errorf("issue = %+v, want %s on the endpoint's option", issue, test.want)
			}
		})
	}
}
