package n8n_test

import (
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

func TestAModelsJSONFormatCrossesBothWays(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ parameters, option, value string }{
		"lmChatOpenAi":      {`{"model":"gpt-4o","options":{"responseFormat":"json_object"}}`, "responseFormat", "json_object"},
		"lmChatOpenRouter":  {`{"model":"openai/gpt-4o","options":{"responseFormat":"json_object"}}`, "responseFormat", "json_object"},
		"lmChatAzureOpenAi": {`{"model":"prod","options":{"responseFormat":"json_object"}}`, "responseFormat", "json_object"},
		"lmChatDeepSeek":    {`{"model":"deepseek-chat","options":{"responseFormat":"json_object"}}`, "responseFormat", "json_object"},
		"lmChatOllama":      {`{"model":"llama3.2","options":{"format":"json"}}`, "format", "json"},
	} {
		model, own := importOne(t, "@n8n/n8n-nodes-langchain."+name, 1, test.parameters)
		if options, _ := model.Parameters["options"].(map[string]any); options["responseFormat"] != "json_object" {
			t.Errorf("%s: options = %v, want the JSON format", name, model.Parameters["options"])
		}
		for _, issue := range own.Unsupported {
			if issue.Field == "options."+test.option {
				t.Errorf("%s: reported %+v, and it is carried", name, issue)
			}
		}
		exported, err := n8n.Export(importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain."+name, 1, test.parameters)).Document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if options, _ := exportedNode(t, exported.Document, "Legacy").Parameters["options"].(map[string]any); options[test.option] != test.value {
			t.Errorf("%s: exported options = %v, want %s %s", name, options, test.option, test.value)
		}
	}
}

// An agent whose model searched the web by itself answers from memory here.
func TestTheToolsOpenAIRunsAreNamedOnImport(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "@n8n/n8n-nodes-langchain.lmChatOpenAi", 1.3,
		`{"model":{"__rl":true,"mode":"list","value":"gpt-5-mini"},"builtInTools":{"webSearch":{"searchContextSize":"medium"}},"options":{}}`)
	if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "builtInTools" || own.Unsupported[0].Severity != n8n.SeverityDropped {
		t.Errorf("issues = %+v, want the built-in tools named", own.Unsupported)
	}
}

// The newest version of n8n's OpenAI model keeps the format in a group.
func TestTheNewestOpenAIModelsFormatIsRead(t *testing.T) {
	t.Parallel()
	for asked, want := range map[string]struct {
		format any
		report []string
	}{
		`{"type":"json_object","verbosity":"medium"}`: {"json_object", []string{}},
		`{"type":"json_object","verbosity":"low"}`:    {"json_object", []string{"dropped options.textFormat"}},
		`{"type":"text"}`:                                {nil, []string{}},
		`{"type":"text","verbosity":"low"}`:              {nil, []string{"dropped options.textFormat"}},
		`{"type":"json_schema","schema":"{\"type\":1}"}`: {nil, []string{"dropped options.textFormat"}},
	} {
		model, own := importOne(t, "@n8n/n8n-nodes-langchain.lmChatOpenAi", 1.3, `{"model":{"__rl":true,"mode":"list","value":"gpt-5-mini"},"options":{"textFormat":{"textOptions":`+asked+`}}}`)
		options, _ := model.Parameters["options"].(map[string]any)
		if options["responseFormat"] != want.format || !slices.Equal(namedFields(own), want.report) {
			t.Errorf("%s: options %v, report %v, want %v and %v", asked, options, namedFields(own), want.format, want.report)
		}
	}
}
