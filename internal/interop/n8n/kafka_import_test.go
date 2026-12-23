package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

const kafkaN8NType = "n8n-nodes-base.kafkaTrigger"

func TestTheKafkaTriggerImportsWithItsOptions(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		options    map[string]any
		notes      string
	}{
		"as it stands": {1, `{"topic":"orders","groupId":"n8n"}`, map[string]any{}, ""},
		"every option carried": {1.2, `{"topic":"orders","groupId":"n8n","options":{"fromBeginning":false,"jsonParseMessage":true,"onlyMessage":true,"returnHeaders":true}}`,
			map[string]any{"fromBeginning": false, "jsonParseMessage": true, "onlyMessage": true, "returnHeaders": true}, ""},
		"from the beginning, as somebody chose": {2, `{"topic":"orders","groupId":"n8n","resolveOffset":"immediately","options":{"fromBeginning":true}}`,
			map[string]any{"fromBeginning": true}, ""},
		"options left at n8n's defaults": {1.3, `{"topic":"orders","groupId":"n8n","resolveOffset":"immediately",
			"options":{"batchSize":1,"sessionTimeout":30000,"heartbeatInterval":10000,"keepBinaryData":false,"eachBatchAutoResolve":false}}`, map[string]any{}, ""},
		"a commit after the run, by default": {1.3, `{"topic":"orders","groupId":"n8n"}`, map[string]any{}, "resolveOffset"},
		"a commit after the run":             {2, `{"topic":"orders","groupId":"n8n","resolveOffset":"onCompletion"}`, map[string]any{}, "resolveOffset"},
		"a commit at once":                   {2, `{"topic":"orders","groupId":"n8n","resolveOffset":"immediately"}`, map[string]any{}, ""},
		"1.1 waits when nothing is said":     {1.1, `{"topic":"orders","groupId":"n8n"}`, map[string]any{}, "options.parallelProcessing"},
		"1.1 waits when told to":             {1.1, `{"topic":"orders","groupId":"n8n","options":{"parallelProcessing":false}}`, map[string]any{}, "options.parallelProcessing"},
		"1.1 does not wait when told not to": {1.1, `{"topic":"orders","groupId":"n8n","options":{"parallelProcessing":true}}`, map[string]any{}, ""},
		"1.2 never waits":                    {1.2, `{"topic":"orders","groupId":"n8n"}`, map[string]any{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, kafkaN8NType, test.version, test.parameters)
			want := map[string]any{"topic": "orders", "groupId": "n8n", "options": test.options}
			if imported.Type != n8n.KafkaTriggerNodeType || !reflect.DeepEqual(imported.Parameters, want) {
				t.Fatalf("imported as %s %v, want %v", imported.Type, imported.Parameters, want)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
				t.Errorf("blocking: %#v", blocking)
			}
			if notes := strings.Join(lossyFields(result, "Legacy"), ","); notes != test.notes {
				t.Errorf("notes on %q, want %q", notes, test.notes)
			}
			// It goes back as a trigger that does here what it does there.
			exported := exportedLegacyNode(t, result)
			if exported.Type != kafkaN8NType || exported.TypeVersion != 1.3 || exported.Parameters["resolveOffset"] != "immediately" ||
				!reflect.DeepEqual(exported.Parameters["options"], test.options) {
				t.Errorf("exported as %s %v %v", exported.Type, exported.TypeVersion, exported.Parameters)
			}
		})
	}
}

// A trigger that sets something this server's does not do stays a placeholder
// that says what, rather than running as another trigger.
func TestAKafkaTriggerThatDoesMoreStaysAPlaceholder(t *testing.T) {
	t.Parallel()
	for parameters, reason := range map[string]string{
		`{"topic":"=orders-{{ $vars.stage }}","groupId":"n8n"}`:                           "computes its topic",
		`{"topic":"orders","groupId":"={{ $workflow.id }}"}`:                              "computes its groupId",
		`{"topic":"orders","groupId":"n8n","useSchemaRegistry":true}`:                     "schema registry",
		`{"topic":"orders","groupId":"n8n","resolveOffset":"onSuccess"}`:                  "onSuccess",
		`{"topic":"orders","groupId":"n8n","resolveOffset":"onStatus"}`:                   "onStatus",
		`{"topic":"orders","groupId":"n8n","options":{"batchSize":50}}`:                   "Batch Size",
		`{"topic":"orders","groupId":"n8n","options":{"keepBinaryData":true}}`:            "Keep Message as Binary Data",
		`{"topic":"orders","groupId":"n8n","options":{"allowAutoTopicCreation":true}}`:    "Allow Topic Creation",
		`{"topic":"orders","groupId":"n8n","options":{"jsonParseMessage":"={{ true }}"}}`: "option jsonParseMessage with an expression",
		`{"topic":"orders","groupId":"n8n","options":{"somethingNew":1}}`:                 "somethingNew",
		`{"topic":"orders","groupId":"n8n","options":"={{ {} }}"}`:                        "computes its options",
	} {
		imported, result := importNode(t, kafkaN8NType, 2, parameters)
		blocking := blockingFor(result, "Legacy")
		if imported.Type == n8n.KafkaTriggerNodeType || len(blocking) == 0 || !strings.Contains(blocking[0].Reason, reason) {
			t.Errorf("%s: imported as %s, %#v, want a placeholder that says %q", parameters, imported.Type, blocking, reason)
		}
	}
}
