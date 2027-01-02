package nodes_test

import (
	"encoding/json"
	"strings"
	"testing"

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
