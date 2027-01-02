package telegram_test

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// botCall is one request to the Bot API: its JSON body, or the form of an
// upload with each file as its name and contents.
type botCall struct {
	path  string
	body  map[string]any
	files map[string][2]string
}

// fakeBot answers every call with one result and keeps what it was sent.
func fakeBot(t *testing.T) (*httptest.Server, *[]botCall) {
	t.Helper()
	calls := &[]botCall{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := botCall{path: strings.TrimPrefix(r.URL.EscapedPath(), "/bot123:ABC"), body: map[string]any{}, files: map[string][2]string{}}
		if kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind == "multipart/form-data" {
			for reader := multipart.NewReader(r.Body, params["boundary"]); ; {
				part, err := reader.NextPart()
				if err != nil {
					break
				}
				contents, _ := io.ReadAll(part)
				if part.FileName() != "" {
					call.files[part.FormName()] = [2]string{part.FileName(), string(contents)}
				} else {
					call.body[part.FormName()] = string(contents)
				}
			}
		} else {
			_ = json.NewDecoder(r.Body).Decode(&call.body)
		}
		*calls = append(*calls, call)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
	}))
	t.Cleanup(server.Close)
	return server, calls
}

// Every call of the node, as the Bot API documents it.
func TestTheNodeMakesTheCallsOfTheBotAPI(t *testing.T) {
	t.Parallel()
	server, calls := fakeBot(t)
	set := install(t, localPolicy())
	executor, _ := set.executors.Lookup(routing.ExecutorID)
	for _, test := range []struct {
		resource, operation, parameters, path, body string
	}{
		{"chat", "get", `{"chatId":"@tokomaju"}`, "/getChat", `{"chat_id":"@tokomaju"}`},
		{"chat", "administrators", `{"chatId":"-1002"}`, "/getChatAdministrators", `{"chat_id":"-1002"}`},
		{"chat", "member", `{"chatId":"-1002","userId":"77"}`, "/getChatMember", `{"chat_id":"-1002","user_id":"77"}`},
		{"chat", "leave", `{"chatId":"-1002"}`, "/leaveChat", `{"chat_id":"-1002"}`},
		{"chat", "setTitle", `{"chatId":"-1002","title":"Gudang"}`, "/setChatTitle", `{"chat_id":"-1002","title":"Gudang"}`},
		{"chat", "setDescription", `{"chatId":"-1002","description":"Stok"}`, "/setChatDescription", `{"chat_id":"-1002","description":"Stok"}`},
		{"message", "deleteMessage", `{"chatId":"5","messageId":"41"}`, "/deleteMessage", `{"chat_id":"5","message_id":"41"}`},
		{"message", "pinChatMessage", `{"chatId":"5","messageId":"41","disableNotification":true}`, "/pinChatMessage", `{"chat_id":"5","message_id":"41","disable_notification":true}`},
		{"message", "unpinChatMessage", `{"chatId":"5","messageId":"41"}`, "/unpinChatMessage", `{"chat_id":"5","message_id":"41"}`},
		{"message", "sendLocation", `{"chatId":"5","latitude":-6.2,"longitude":106.8,"replyToMessageId":40}`, "/sendLocation", `{"chat_id":"5","latitude":-6.2,"longitude":106.8,"reply_to_message_id":40}`},
		{"message", "sendMediaGroup", `{"chatId":"5","media":[{"type":"photo","media":"https://toko.test/1.png"}],"disableNotification":true}`, "/sendMediaGroup",
			`{"chat_id":"5","media":[{"type":"photo","media":"https://toko.test/1.png"}],"disable_notification":true}`},
		{"message", "sendSticker", `{"chatId":"5","file":"https://toko.test/s.webp","replyMarkup":{"force_reply":true,"selective":true}}`, "/sendSticker",
			`{"chat_id":"5","sticker":"https://toko.test/s.webp","reply_markup":{"force_reply":true,"selective":true}}`},
		{"message", "sendAnimation", `{"chatId":"5","file":"CgAC","caption":"Promo","duration":4,"width":320,"height":240,"disableNotification":true}`, "/sendAnimation",
			`{"chat_id":"5","animation":"CgAC","caption":"Promo","duration":4,"width":320,"height":240,"disable_notification":true}`},
		{"message", "sendAudio", `{"chatId":"5","file":"CQAC","duration":185,"performer":"Gamelan","trackTitle":"Lancaran","protectContent":true}`, "/sendAudio",
			`{"chat_id":"5","audio":"CQAC","duration":185,"performer":"Gamelan","title":"Lancaran","protect_content":true}`},
		{"message", "editMessageText", `{"chatId":"5","messageId":"40","text":"<b>Lunas</b>","parseMode":"HTML","disableLinkPreview":true,"replyMarkup":{"inline_keyboard":[[{"text":"Nota","url":"https://toko.test"}]]}}`, "/editMessageText",
			`{"chat_id":"5","message_id":"40","text":"<b>Lunas</b>","parse_mode":"HTML","link_preview_options":{"is_disabled":true},"reply_markup":{"inline_keyboard":[[{"text":"Nota","url":"https://toko.test"}]]}}`},
		{"message", "sendMessage", `{"chatId":"5","text":"Kode: 881","protectContent":true}`, "/sendMessage", `{"chat_id":"5","text":"Kode: 881","protect_content":true}`},
		{"message", "sendMessage", `{"chatId":"5","text":"Kode: 881","protectContent":false}`, "/sendMessage", `{"chat_id":"5","text":"Kode: 881","protect_content":false}`},
		{"callback", "answerQuery", `{"queryId":"q1","text":"Siap","showAlert":true}`, "/answerCallbackQuery", `{"callback_query_id":"q1","text":"Siap","show_alert":true}`},
	} {
		var parameters, want map[string]any
		if json.Unmarshal([]byte(test.parameters), &parameters) != nil || json.Unmarshal([]byte(test.body), &want) != nil {
			t.Fatalf("%s %s: bad test data", test.resource, test.operation)
		}
		parameters["resource"], parameters["operation"] = test.resource, test.operation
		if _, err := executor.Execute(context.Background(), telegramNode(t, set, parameters), workflow.NodeInput{}, engine.Request{Credentials: botCredential{baseURL: server.URL}}); err != nil {
			t.Errorf("%s %s: %v", test.resource, test.operation, err)
			continue
		}
		call := (*calls)[len(*calls)-1]
		if call.body["parse_mode"] == "" {
			delete(call.body, "parse_mode") // none, to the Bot API
		}
		if call.path != test.path || !reflect.DeepEqual(call.body, want) {
			t.Errorf("%s %s sent %s %v, want %s %v", test.resource, test.operation, call.path, call.body, test.path, want)
		}
	}
}

// Each item sends its own file, to its own chat, under its own name.
func TestEveryItemUploadsItsOwnFile(t *testing.T) {
	t.Parallel()
	server, calls := fakeBot(t)
	set := install(t, localPolicy())
	executor, _ := set.executors.Lookup(routing.ExecutorID)
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	scoped := binary.For(store, "tenant-a", "exec-1")
	item := func(chat, property, name, contents, called string) workflow.Item {
		reference, err := scoped.Put(name, "application/pdf", strings.NewReader(contents))
		if err != nil {
			t.Fatal(err)
		}
		return workflow.Item{JSON: map[string]any{"chat": chat, "file": property, "called": called}, Binary: map[string]workflow.BinaryRef{property: reference}}
	}
	template := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	node := telegramNode(t, set, map[string]any{
		"resource": "message", "operation": "sendDocument", "chatId": template("{{ $json.chat }}"), "binaryPropertyName": template("{{ $json.file }}"),
		"fileName": template("{{ $json.called }}"), "replyMarkup": map[string]any{"inline_keyboard": []any{[]any{map[string]any{"text": "Bayar", "callback_data": "pay"}}}},
	})
	request := engine.Request{Credentials: botCredential{baseURL: server.URL}, Binaries: scoped}
	if _, err := executor.Execute(context.Background(), node, workflow.NodeInput{"main": {
		item("1", "nota", "a.pdf", "AAA", "Nota Sari.pdf"), item("2", "data", "b.pdf", "BBB", ""),
	}}, request); err != nil {
		t.Fatal(err)
	}
	for index, want := range []struct {
		chat string
		file [2]string
	}{{"1", [2]string{"Nota Sari.pdf", "AAA"}}, {"2", [2]string{"b.pdf", "BBB"}}} {
		call := (*calls)[index]
		if call.body["chat_id"] != want.chat || call.files["document"] != want.file || call.body["reply_markup"] != `{"inline_keyboard":[[{"callback_data":"pay","text":"Bayar"}]]}` {
			t.Errorf("item %d sent %v with %v, want %v to %s", index, call.body, call.files, want.file, want.chat)
		}
	}

	// A file the item does not have is named, and nothing is sent.
	*calls = nil
	_, err = executor.Execute(context.Background(), telegramNode(t, set, map[string]any{"resource": "message", "operation": "sendPhoto", "chatId": "1", "binaryPropertyName": "foto"}),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
	if err == nil || !strings.Contains(err.Error(), `"foto"`) || len(*calls) != 0 {
		t.Errorf("error = %v after %d calls, want the missing file named before anything is sent", err, len(*calls))
	}
}
