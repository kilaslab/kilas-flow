package nodes_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// One delivery of Meta's can hold what happened in several conversations. Each
// change is an item, and of the statuses only those that were asked for.
func TestTheWhatsAppTriggerGivesAnItemForEveryChangeAskedFor(t *testing.T) {
	t.Parallel()
	var delivery map[string]any
	if err := json.Unmarshal([]byte(`{"object":"whatsapp_business_account","entry":[
	  {"id":"1","changes":[
	    {"field":"messages","value":{"contacts":[{"wa_id":"62811"}],"messages":[{"id":"m1"}]}},
	    {"field":"messages","value":{"statuses":[{"id":"a","status":"sent"},{"id":"b","status":"failed"}]}},
	    {"field":"messages","value":{"statuses":[{"id":"c","status":"read"}]}}]},
	  {"id":"2","changes":[
	    {"field":"account_update","value":{"event":"VERIFIED_ACCOUNT"}},
	    {"field":"messages","value":{"messages":[{"id":"m2"}],"statuses":[{"id":"d","status":"sent"}]}}]}]}`), &delivery); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		updates, statuses []any
		want              []string
	}{
		"messages alone":      {[]any{"messages"}, nil, []string{"m1", "m2"}},
		"no status":           {[]any{"messages"}, []any{}, []string{"m1", "m2"}},
		"failed and read":     {[]any{"messages"}, []any{"failed", "read"}, []string{"m1", "b", "c", "m2"}},
		"every status":        {[]any{"messages"}, []any{"all"}, []string{"m1", "a b", "c", "m2 d"}},
		"the account as well": {[]any{"messages", "account_update"}, nil, []string{"m1", "VERIFIED_ACCOUNT", "m2"}},
		"the account":         {[]any{"account_update"}, []any{"all"}, []string{"VERIFIED_ACCOUNT"}},
	} {
		output, err := nodes.WhatsAppTriggerExecutor{}.Execute(context.Background(), workflow.IRNode{Parameters: map[string]any{
			"updates": test.updates, "options": map[string]any{"messageStatusUpdates": test.statuses},
		}}, nil, engine.Request{Input: workflow.Item{JSON: delivery}})
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(output[0]))
		for _, item := range output[0] {
			told, _ := item.JSON["event"].(string)
			for _, key := range []string{"messages", "statuses"} {
				list, _ := item.JSON[key].([]any)
				for _, entry := range list {
					if told != "" {
						told += " "
					}
					told += entry.(map[string]any)["id"].(string)
				}
			}
			got = append(got, told)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: items %q, want %q", name, got, test.want)
		}
	}
}
