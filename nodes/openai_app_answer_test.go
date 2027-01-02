package nodes_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A step made in n8n reads the answer where n8n's node puts it.
func TestOpenAIAppWritesItsAnswerWhereItIsReadToo(t *testing.T) {
	t.Parallel()
	for name, try := range map[string]struct {
		shape     string
		json      bool
		want      map[string]any
		wantUnder string
	}{
		"content only":        {"content", false, nil, ""},
		"message":             {"message", false, map[string]any{"role": "assistant", "content": `{"a":1}`}, "message"},
		"message, JSON":       {"message", true, map[string]any{"role": "assistant", "content": map[string]any{"a": 1.0}}, "message"},
		"the provider's list": {"choices", false, map[string]any{"role": "assistant", "content": `{"a":1}`}, "choices"},
	} {
		provider := answerWith(t, &[]map[string]any{}, `{"a":1}`)
		t.Cleanup(provider.Close)
		output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
			"modelId": modelLocator("gpt-4o-mini"), "answerAs": try.shape, "jsonOutput": try.json,
			"messages": map[string]any{"messageValues": []any{map[string]any{"role": "user", "content": "hi"}}},
		}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: openAICredentialWithURL(provider.URL)})
		if err != nil {
			t.Fatal(err)
		}
		item := output[0][0].JSON
		message, _ := item["message"].(map[string]any)
		if choices, _ := item["choices"].([]any); len(choices) == 1 {
			message, _ = choices[0].(map[string]any)["message"].(map[string]any)
		}
		if !reflect.DeepEqual(message, try.want) || item["content"] != `{"a":1}` {
			t.Errorf("%s: item = %#v, want %#v under %q", name, item, try.want, try.wantUnder)
		}
		for _, key := range []string{"message", "choices"} {
			if _, present := item[key]; present != (key == try.wantUnder) {
				t.Errorf("%s: %s is present: %v", name, key, present)
			}
		}
	}
}

// A picture with an address of its own needs no file on the item.
func TestOpenAIAppReadsPicturesByTheirAddresses(t *testing.T) {
	t.Parallel()
	var sent string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = string(body)
		_, _ = io.WriteString(w, assistantAnswer("a fox"))
	}))
	t.Cleanup(provider.Close)
	output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"resource": "image", "operation": "analyze", "modelId": modelLocator("gpt-4o-mini"), "text": "what?",
		"imageUrls": "https://a.example/1.png, https://a.example/2.png",
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: openAICredentialWithURL(provider.URL)})
	if err != nil {
		t.Fatal(err)
	}
	if output[0][0].JSON["content"] != "a fox" || !strings.Contains(sent, `{"url":"https://a.example/1.png"}`) || !strings.Contains(sent, `{"url":"https://a.example/2.png"}`) {
		t.Errorf("output = %#v for the request %s", output[0][0].JSON, sent)
	}
}

// An expression can come out empty, such as the notes of a new customer. The
// step failed, where the rest of the conversation has all it needs.
func TestOpenAIAppLeavesOutAMessageThatCameOutEmpty(t *testing.T) {
	t.Parallel()
	var asked []map[string]any
	provider := answerWith(t, &asked, "ok")
	t.Cleanup(provider.Close)
	run := func(content string) error {
		_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
			"modelId": modelLocator("gpt-4o-mini"),
			"messages": map[string]any{"messageValues": []any{
				map[string]any{"role": "system", "content": expr("{{ $json.notes }}")},
				map[string]any{"role": "user", "content": content},
			}},
		}, workflow.NodeInput{"main": {{JSON: map[string]any{"notes": ""}}}}, engine.Request{Credentials: openAICredentialWithURL(provider.URL)})
		return err
	}
	if err := run("hi"); err != nil {
		t.Fatal(err)
	}
	if messages, _ := asked[0]["messages"].([]any); len(messages) != 1 {
		t.Errorf("sent %#v, want the user's message alone", asked[0]["messages"])
	}
	if err := run(" "); err == nil || !strings.Contains(err.Error(), "every message came out empty") {
		t.Errorf("with nothing to send: %v", err)
	}
}
