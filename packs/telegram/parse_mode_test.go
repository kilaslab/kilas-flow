package telegram_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A model's answer with one _ or an open < made Telegram refuse the message,
// and the person in the chat got nothing. Refused, it was not sent, so it goes
// once more without the markup. Every other refusal still fails the step.
func TestAMessageWhoseMarkupDoesNotParseGoesOutAsPlainText(t *testing.T) {
	t.Parallel()
	const unreadable = `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities: Can't find end of the entity starting at byte offset 5"}`
	for name, test := range map[string]struct {
		parameters map[string]any
		answers    []string // "" accepts
		sent       []any    // the parse mode of each call
		refused    string
	}{
		"markdown":      {map[string]any{"operation": "sendMessage", "text": "snake_case", "parseMode": "Markdown"}, []string{unreadable, ""}, []any{"Markdown", nil}, ""},
		"html":          {map[string]any{"operation": "editMessageText", "messageId": "7", "text": "a < b", "parseMode": "HTML"}, []string{unreadable, ""}, []any{"HTML", nil}, ""},
		"parses":        {map[string]any{"operation": "sendMessage", "text": "*hi*", "parseMode": "Markdown"}, []string{""}, []any{"Markdown"}, ""},
		"other refusal": {map[string]any{"operation": "sendMessage", "text": "x", "parseMode": "Markdown"}, []string{`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`}, []any{"Markdown"}, "chat not found"},
		"twice":         {map[string]any{"operation": "sendMessage", "text": "x", "parseMode": "Markdown"}, []string{unreadable, unreadable}, []any{"Markdown", nil}, "parse entities"},
	} {
		var modes []any
		var texts []any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			contents, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(contents, &body)
			modes, texts = append(modes, body["parse_mode"]), append(texts, body["text"])
			w.Header().Set("Content-Type", "application/json")
			if len(modes) > len(test.answers) || test.answers[len(modes)-1] == "" {
				_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, test.answers[len(modes)-1])
		}))
		set := install(t, localPolicy())
		executor, _ := set.executors.Lookup(routing.ExecutorID)
		test.parameters["resource"], test.parameters["chatId"] = "message", "1"
		_, err := executor.Execute(context.Background(), telegramNode(t, set, test.parameters), workflow.NodeInput{}, engine.Request{Credentials: botCredential{baseURL: server.URL}})
		server.Close()
		if test.refused == "" && err != nil || test.refused != "" && (err == nil || !strings.Contains(err.Error(), test.refused)) {
			t.Errorf("%s: error = %v, want %q", name, err, test.refused)
		}
		if !reflect.DeepEqual(modes, test.sent) {
			t.Errorf("%s: sent with the parse modes %v, want %v", name, modes, test.sent)
		}
		for _, text := range texts {
			if text != test.parameters["text"] {
				t.Errorf("%s: sent the text %v, want it unchanged", name, text)
			}
		}
	}
}
