package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func telegramUpdate(t *testing.T, text string) map[string]any {
	t.Helper()
	var update map[string]any
	if err := json.Unmarshal([]byte(text), &update); err != nil {
		t.Fatal(err)
	}
	return update
}

// A restriction holds however it is written, and for every kind of update.
func TestTheTelegramRestrictionsHoldForEveryKindOfUpdate(t *testing.T) {
	t.Parallel()
	const (
		press   = `{"callback_query":{"id":"1","from":{"id":77},"data":"ok","message":{"chat":{"id":55},"from":{"id":9}}}}`
		edited  = `{"edited_message":{"chat":{"id":55},"from":{"id":77}}}`
		channel = `{"channel_post":{"chat":{"id":-10055},"sender_chat":{"id":-10055}}}`
		inline  = `{"inline_query":{"id":"1","from":{"id":77},"query":"kopi"}}`
		poll    = `{"poll":{"id":"5","question":"Buka?"}}`
	)
	accept := nodes.TelegramTriggerKind().Accept
	for _, test := range []struct {
		update string
		fields map[string]any
		want   bool
	}{
		{press, map[string]any{"chatIds": "55"}, true},
		{press, map[string]any{"userIds": "77"}, true},
		{press, map[string]any{"userIds": "9"}, false}, // the bot that sent the button
		{press, map[string]any{"chatIds": "99"}, false},
		{edited, map[string]any{"chatIds": "55", "userIds": "77"}, true},
		{channel, map[string]any{"chatIds": "-10055"}, true},
		{channel, map[string]any{"userIds": "77"}, false},
		{inline, map[string]any{"chatIds": "55"}, false},
		{inline, map[string]any{"userIds": "77"}, true},
		{poll, map[string]any{"userIds": "77"}, false},
		{edited, map[string]any{"chatIds": "55"}, true},
		{edited, map[string]any{"chatIds": float64(55)}, true},
		{edited, map[string]any{"chatIds": float64(56)}, false},
		{edited, map[string]any{"userIds": json.Number("78")}, false},
		{edited, map[string]any{"chatIds": []any{float64(54), "55"}}, true},
		{edited, map[string]any{"chatIds": []any{"54"}}, false},
		{edited, map[string]any{"chatIds": map[string]any{"mode": "expression", "value": "{{ $vars.chat }}"}}, false},
		{edited, map[string]any{"chatIds": "", "userIds": " "}, true},
		{edited, map[string]any{"chatIds": nil, "userIds": []any{}}, true},
	} {
		if accepted, _ := accept(telegramDelivery(t, "", telegramUpdate(t, test.update), map[string]any{"additionalFields": test.fields})); accepted != test.want {
			t.Errorf("%v lets %s in = %v, want %v", test.fields, test.update, accepted, test.want)
		}
	}
}

// The trigger reads its restrictions before there is a run, so an expression
// there is refused when the workflow is published and not met by silence.
func TestATelegramRestrictionIsNoExpression(t *testing.T) {
	t.Parallel()
	definition := telegramDefinition(t)
	for _, test := range []struct {
		value   any
		refused bool
	}{
		{"55, 56", false}, {float64(55), false}, {nil, false}, {"", false},
		{map[string]any{"mode": "expression", "value": "{{ $vars.chat }}"}, true}, {"={{ $vars.chat }}", true},
	} {
		err := definition.ValidateNew(workflow.Node{Parameters: map[string]any{"additionalFields": map[string]any{"userIds": test.value}}})
		if (err != nil) != test.refused || err != nil && !strings.Contains(err.Error(), "Restrict to user IDs") {
			t.Errorf("%v: error = %v, want refused = %v", test.value, err, test.refused)
		}
	}
}

// What answers at a base URL of one's own may be a login page or a proxy's
// error: not a webhook that stands, and no reason to end.
func TestAnAnswerThatIsNotTelegramsIsNoRegisteredWebhook(t *testing.T) {
	t.Parallel()
	var answer string
	policy, server := telegramAPI(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) })
	for name, text := range map[string]string{
		"a page": "<html>Access denied</html>", "a refusal": `{"ok":false,"description":"Unauthorized"}`, "nothing": `{}`, "no webhook": `{"ok":true,"result":{"url":""}}`,
	} {
		answer = text
		if exists, err := nodes.NewTelegramLifecycle(nil).CheckExists(context.Background(), telegramLifecycleContext(t, policy, server.URL, nil)); exists {
			t.Errorf("%s: taken for a registered webhook (error %v)", name, err)
		}
	}
}

// Every kind of file, from a chat as from a channel, comes with the update, and
// an update without one comes alone.
func TestTheTelegramTriggerDownloadsEveryKindOfFile(t *testing.T) {
	t.Parallel()
	var asked, fetched string
	policy, server := telegramAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getFile") {
			asked = r.URL.Query().Get("file_id")
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_path":"documents/nota #7 50%.bin"}}`)
			return
		}
		fetched = r.URL.Path
		_, _ = io.WriteString(w, "BYTES")
	})
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	executor := nodes.NewTelegramTriggerExecutor(nodes.NewTelegramFileClient(policy))
	for _, test := range []struct{ message, id, name string }{
		{`{"photo":[{"file_id":"only"}]}`, "only", "nota #7 50%.bin"},
		{`{"video":{"file_id":"vid"}}`, "vid", "nota #7 50%.bin"},
		{`{"document":{"file_id":"doc","file_name":"Nota Juli.pdf"}}`, "doc", "Nota Juli.pdf"},
		{`{"voice":{"file_id":"voi"}}`, "voi", "nota #7 50%.bin"},
		{`{"text":"Halo"}`, "", ""},
		{`{"location":{"latitude":-6.2,"longitude":106.8}}`, "", ""},
	} {
		for _, container := range []string{"message", "channel_post"} {
			asked, fetched = "", ""
			output, err := executor.Execute(context.Background(), telegramIR(t, map[string]any{"additionalFields": map[string]any{"download": true, "imageSize": "extraLarge"}}), nil,
				engine.Request{Input: workflow.Item{JSON: telegramUpdate(t, `{"`+container+`":`+test.message+`}`)}, Binaries: binary.For(store, "tenant-a", "exec-1"), Credentials: telegramCredential{baseURL: server.URL}})
			if err != nil {
				t.Errorf("%s %s: %v", container, test.message, err)
				continue
			}
			file, attached := output[0][0].Binary["data"]
			if asked != test.id || attached != (test.id != "") || file.FileName != test.name || attached && !strings.HasSuffix(fetched, "/documents/nota #7 50%.bin") {
				t.Errorf("%s %s: asked for %q, fetched %q and attached %+v", container, test.message, asked, fetched, file)
			}
		}
	}
}
