package nodes_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A model set to JSON answers without the fences and the words around it that a
// step after the agent cannot read.
func TestAModelSetToJSONIsAskedForIt(t *testing.T) {
	t.Parallel()
	for format, want := range map[string]any{"json_object": map[string]any{"type": "json_object"}, "text": nil} {
		var received map[string]any
		provider := answerOnce(&received, 0)
		resolver := openAICredential("127.0.0.1")
		descriptor := runProviderModel(t, nodes.OpenAIChatModelNodeType, nodes.OpenAIChatModelExecutorID,
			nodes.OpenAICredentialType, map[string]any{
				"model": modelLocator("gpt-test"), "baseUrl": provider.URL, "stream": false,
				"options": map[string]any{nodes.ModelOptionResponseFormat: format},
			}, resolver)
		_, err := runAgentWith(t, nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil), descriptor, resolver)
		provider.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := received["response_format"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s sends response_format %v, want %v", format, got, want)
		}
	}
}
