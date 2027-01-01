package n8n_test

import (
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// telegramImport imports one Telegram node and returns its parameters as JSON.
func telegramImport(t *testing.T, version float64, parameters string) (n8n.ImportResult, map[string]any) {
	t.Helper()
	result := importFixture(t, fmt.Sprintf(`{"name":"T","nodes":[
	  {"id":"a","name":"Telegram","type":"n8n-nodes-base.telegram","typeVersion":%v,"position":[0,0],"parameters":%s}
	],"connections":{}}`, version, parameters))
	return result, nodeByName(result.Document, "Telegram").Parameters
}

// An export leaves out what is still at its default, so the commonest nodes
// name no operation, no binary field and no parse mode.
func TestTelegramImportFillsInWhatN8NLeavesOut(t *testing.T) {
	t.Parallel()

	for resource, operation := range map[string]string{"file": "get", "chat": "get", "callback": "answerQuery"} {
		if _, got := telegramImport(t, 1.2, `{"resource":"`+resource+`","fileId":"f","queryId":"q","chatId":"1"}`); got["operation"] != operation {
			t.Errorf("resource %s imports with operation %v, want %s", resource, got["operation"], operation)
		}
	}

	_, photo := telegramImport(t, 1.2, `{"operation":"sendPhoto","chatId":"1","binaryData":true}`)
	if photo["binaryPropertyName"] != "data" {
		t.Errorf("parameters = %v, want the file in data uploaded", photo)
	}
	_, link := telegramImport(t, 1.2, `{"operation":"sendPhoto","chatId":"1","file":"https://x.test/a.png","binaryPropertyName":"data"}`)
	if link["binaryPropertyName"] != nil || link["file"] != "https://x.test/a.png" {
		t.Errorf("parameters = %v, want the link sent while Binary File is off", link)
	}

	for _, test := range []struct {
		version       float64
		parameters    string
		mode, preview any
	}{
		{1.2, `{"chatId":"1","text":"*hi*","additionalFields":{"appendAttribution":false}}`, "Markdown", true},
		{1.1, `{"chatId":"1","text":"*hi*"}`, "Markdown", nil},
		{1.2, `{"chatId":"1","text":"hi","additionalFields":{"parse_mode":"HTML","disable_web_page_preview":false}}`, "HTML", false},
		{1.2, `{"operation":"editMessageText","chatId":"1","messageId":"2","text":"hi"}`, nil, nil},
	} {
		result, got := telegramImport(t, test.version, test.parameters)
		if got["parseMode"] != test.mode || got["disableLinkPreview"] != test.preview {
			t.Errorf("%s: parse mode %v and preview off %v, want %v and %v", test.parameters, got["parseMode"], got["disableLinkPreview"], test.mode, test.preview)
		}
		for _, issue := range result.Unsupported {
			if issue.Field == "additionalFields.appendAttribution" {
				t.Errorf("%s: reports %q, and there is nothing to append", test.parameters, issue.Reason)
			}
		}
	}
}

func TestTelegramImportCarriesTopicsKeyboardsAndAlbums(t *testing.T) {
	t.Parallel()

	_, callback := telegramImport(t, 1.2, `{"resource":"callback","queryId":"q","additionalFields":{"text":"Done","show_alert":true}}`)
	if callback["text"] != "Done" || callback["showAlert"] != true {
		t.Errorf("parameters = %v, want the answer's text and alert", callback)
	}
	if _, topic := telegramImport(t, 1.2, `{"chatId":"1","text":"hi","additionalFields":{"message_thread_id":7}}`); topic["messageThreadId"] != float64(7) {
		t.Errorf("parameters = %v, want the topic", topic)
	}

	button := `{"rows":[{"row":{"buttons":[{"text":"={{ $json.a }}","additionalFields":{"request_contact":true}}]}}]}`
	for _, test := range []struct{ parameters, want string }{
		{`"replyMarkup":"replyKeyboard","replyKeyboard":` + button + `,"replyKeyboardOptions":{"resize_keyboard":true}`,
			`{"keyboard":[[{"request_contact":true,"text":{"mode":"expression","value":"{{ $json.a }}"}}]],"resize_keyboard":true}`},
		{`"replyMarkup":"forceReply","forceReply":{"force_reply":true}`, `{"force_reply":true}`},
		{`"replyMarkup":"replyKeyboardRemove","replyKeyboardRemove":{"remove_keyboard":true}`, `{"remove_keyboard":true}`},
		{`"replyMarkup":"none"`, `null`},
	} {
		result, got := telegramImport(t, 1.2, `{"chatId":"1","text":"hi",`+test.parameters+`}`)
		if markup := asJSON(t, got["replyMarkup"]); markup != test.want {
			t.Errorf("%s imports as %s, want %s", test.parameters, markup, test.want)
		}
		// And back: n8n reads the keyboard's type and its own collection.
		exported, err := n8n.Export(result.Document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		_, again := telegramImport(t, 1.2, asJSON(t, exported.Document.Nodes[0].Parameters))
		if markup := asJSON(t, again["replyMarkup"]); markup != test.want {
			t.Errorf("%s comes back from an export as %s", test.parameters, markup)
		}
	}

	_, album := telegramImport(t, 1.2, `{"operation":"sendMediaGroup","chatId":"1","media":{"media":[
	  {"media":"https://x.test/1.png","additionalFields":{"caption":"one","parse_mode":"HTML"}},{"type":"video","media":"https://x.test/2.mp4"}]}}`)
	want := `[{"caption":"one","media":"https://x.test/1.png","parse_mode":"HTML","type":"photo"},{"media":"https://x.test/2.mp4","type":"video"}]`
	if media := asJSON(t, album["media"]); media != want {
		t.Errorf("media = %s, want %s", media, want)
	}
}
