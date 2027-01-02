package nodes_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

var keepsOld = map[string]any{workflow.OldResultsSetting: true}

// A key whose expression came to nothing is the same one for everybody.
func TestAKeyWithoutItsValueIsRefused(t *testing.T) {
	t.Parallel()
	server := redistest.Start(t)
	for _, test := range []struct {
		key     string
		item    map[string]any
		refused bool
	}{
		{"cart:{{ $json.customer }}", map[string]any{"customer": "7"}, false},
		{"cart:{{ $json.customer }}", map[string]any{"customer": 0}, false},
		{"cart:{{ $json.customer }}", map[string]any{}, true},
		{"cart:{{ $json.customer }}", map[string]any{"customer": nil}, true},
		{"cart:{{ $json.customer }}", map[string]any{"customer": " "}, true},
		{"cart:{{ $json.customer || 'guest' }}", map[string]any{}, false},
		{"{{ $json.shop }}:{{ $json.customer }}", map[string]any{"customer": "7"}, false},
		{"{{ $json.shop }}:{{ $json.customer }}", map[string]any{}, true},
		{"{{ 'cart:' + $json.customer }}", map[string]any{"customer": "7"}, false},
		{"{{ 'cart:' + $json.customer }}", map[string]any{}, true},
		{"{{ $json.shop + ':' + $json.customer }}", map[string]any{"shop": "a"}, false},
		{"{{ ('cart:' + $json.customer).toLowerCase() }}", map[string]any{"customer": "A"}, false},
		{"{{ ('cart:' + $json.customer).toLowerCase() }}", map[string]any{}, true},
		{"{{ `cart:${$json.customer}`.trim() }}", map[string]any{}, true},
		{"{{ 'cart:'.concat($json.customer) }}", map[string]any{}, true},
		{"{{ ['cart', $json.customer].join(':') }}", map[string]any{}, true},
		{"{{ ['cart', $json.shop, $json.customer].join(':') }}", map[string]any{"shop": "a"}, false},
		{"cart:{{ String($json.customer) }}", map[string]any{}, true},
		{"cart:{{ $json.phone.replace('-', '') }}", map[string]any{"phone": "-"}, true},
		{"{{ $json.customer ? 'cart:' + $json.customer : 'guest:' + $json.visit }}", map[string]any{"visit": 1}, false},
		{"{{ $json.customer ? 'cart:' + $json.customer : 'guest:' + $json.visit }}", map[string]any{}, true},
		{"{{ 'cart:' + ($json.customer || '') }}", map[string]any{}, false},
		{"carts{{ $json.draft ? ':draft' : '' }}", map[string]any{}, false},
		{"{{ 'carts' }}", map[string]any{}, false},
	} {
		for _, parameters := range []map[string]any{
			{"operation": "get", "key": asExpression(test.key)}, {"operation": "set", "key": asExpression(test.key), "value": "x"},
			{"operation": "delete", "key": asExpression(test.key)}, {"operation": "push", "list": asExpression(test.key), "messageData": "x"},
		} {
			ir := flowNode(t, nodes.RedisNodeType, parameters)
			ir.Credentials = map[string]string{nodes.RedisCredentialType: "cred-redis"}
			run := func() error {
				_, err := nodes.NewRedisExecutor(redisPolicy(server)).Execute(t.Context(), ir, workflow.NodeInput{"main": {{JSON: test.item}}},
					engine.Request{Credentials: redisCredential(server, nil)})
				return err
			}
			if err := run(); (err != nil) != test.refused || err != nil && !strings.Contains(err.Error(), "came to nothing") {
				t.Errorf("%v of %q with %v = %v, refused = %v", parameters["operation"], test.key, test.item, err, test.refused)
			}
			ir.Settings = keepsOld
			if err := run(); err != nil {
				t.Errorf("a saved step, %v of %q with %v = %v", parameters["operation"], test.key, test.item, err)
			}
		}
	}
	// What the author typed is theirs.
	runRedis(t, server, map[string]any{"operation": "get", "key": "cart:"}, workflow.Item{JSON: map[string]any{}})
}

// People without a phone number must not read each other's conversation.
func TestASessionKeyWithoutItsValueIsRefused(t *testing.T) {
	t.Parallel()
	server := redistest.Start(t)
	builtin, err := ai.NewBufferMemory(ai.Retention{MaxMessages: 40, MaxAge: time.Hour}, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager := nodes.NewMemoryManagerExecutor(builtin, sqlGuard(), redisPolicy(server))
	for _, memory := range []struct{ nodeType, executor, credential string }{
		{nodes.MemoryNodeType, nodes.MemoryExecutorID, ""},
		{nodes.MemoryRedisChatNodeType, nodes.MemoryRedisChatExecutorID, nodes.RedisCredentialType},
		{nodes.MemoryPostgresChatNodeType, nodes.MemoryPostgresChatExecutorID, "postgres"},
	} {
		key := "wa-{{ $json.phone }}"
		ask := func(settings, item map[string]any) error {
			ir := flowNode(t, memory.nodeType, map[string]any{"sessionIdType": "customKey", "sessionKey": asExpression(key)})
			ir.Settings, ir.Credentials = settings, map[string]string{memory.credential: "cred-redis"}
			described, err := flowExecutor(t, memory.executor).Execute(t.Context(), ir, nil, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			descriptor, _ := described[0][0].JSON["$ai"].(map[string]any)
			_, err = runManager(t, manager, descriptor, map[string]any{"mode": "load"}, redisChatCredentials(server), workflow.Item{JSON: item})
			return err
		}
		if err := ask(nil, map[string]any{}); err == nil || !strings.Contains(err.Error(), `the expression in Session key came to nothing, which leaves "wa-" for everyone`) {
			t.Errorf("%s without a phone = %v", memory.nodeType, err)
		}
		for _, settings := range []map[string]any{nil, keepsOld} {
			item := map[string]any{"phone": "62812"}
			if settings != nil {
				item = map[string]any{}
			}
			// No PostgreSQL answers here, which comes after the key.
			if err := ask(settings, item); err != nil && (memory.credential != "postgres" || strings.Contains(err.Error(), "came to nothing")) {
				t.Errorf("%s with %v and %v = %v", memory.nodeType, settings, item, err)
			}
		}
		for written, item := range map[string]map[string]any{
			"{{ ('wa-' + $json.phone).toLowerCase() }}": {}, "wa-{{ String($json.phone) }}": {},
			"{{ $json.phone ? 'wa-' + $json.phone : 'wa-' + $json.mobile }}": {},
			"{{ $json.channel + ':' + $json.thread }}":                       {"channel": "C1"},
			"{{ $json.phone || 'none' }}":                                    {"channel": "C1"},
		} {
			key = written
			if err := ask(nil, item); (err != nil && strings.Contains(err.Error(), "came to nothing")) != (len(item) == 0) {
				t.Errorf("%s with the key %s and %v = %v", memory.nodeType, key, item, err)
			}
		}
	}
}

// Every item without a name wrote over the file of the one before.
func TestAFileWithoutItsNameIsRefused(t *testing.T) {
	t.Parallel()
	fixture := newFilesFixture(t, 1<<20)
	store := fixture.binaries("acme")
	file, err := store.Put("a.pdf", "application/pdf", strings.NewReader("one"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path    string
		json    map[string]any
		written string
	}{
		{"/out/{{ $json.name }}.pdf", map[string]any{"name": "march"}, "out/march.pdf"},
		{"/out/{{ $json.name }}.pdf", map[string]any{}, ""},
		{"{{ $json.name }}.pdf", map[string]any{"name": nil}, ""},
		{"/out/{{ $json.name }}", map[string]any{}, ""},
		{`out\{{ $json.name }}`, map[string]any{}, ""},
		{"/{{ $json.year }}/{{ $json.name }}.pdf", map[string]any{"year": 2027}, ""},
		// A folder that is not there, and a name with something left of it.
		{"/{{ $json.year }}/march.pdf", map[string]any{}, "march.pdf"},
		{"/out/{{ $json.name }}-{{ $json.year }}.pdf", map[string]any{"year": 2027}, "out/-2027.pdf"},
		{"{{ $json.name }}", map[string]any{"name": ".env"}, ".env"},
		{"/out/invoice-{{ $json.name }}.pdf", map[string]any{}, ""},
		{"/{{ $json.year }}/{{ ('Invoice-' + $json.name).toLowerCase() }}.pdf", map[string]any{"year": 2027}, ""},
		{"{{ '/out/invoice-' + $json.name + '.pdf' }}", map[string]any{}, ""},
		{"{{ '/out/invoice-' + $json.name + '.pdf' }}", map[string]any{"name": "may"}, "out/invoice-may.pdf"},
		{"/out/invoice-{{ $json.name || 'none' }}.pdf", map[string]any{}, "out/invoice-none.pdf"},
		{"/out/invoices{{ $json.draft ? '-draft' : '' }}.pdf", map[string]any{}, "out/invoices.pdf"},
	} {
		item := workflow.Item{JSON: test.json, Binary: map[string]workflow.BinaryRef{"data": file}}
		_, err := fixture.run(t, "acme", map[string]any{"operation": "write", "fileName": asExpression(test.path)}, item)
		if test.written == "" {
			if err == nil || !strings.Contains(err.Error(), "an expression in File path and name came to nothing") {
				t.Errorf("%s with %v = %v", test.path, test.json, err)
			}
			continue
		}
		if _, missing := os.Stat(filepath.Join(fixture.root, "acme", test.written)); err != nil || missing != nil {
			t.Errorf("%s with %v = %v, %v", test.path, test.json, err, missing)
		}
	}

	ir := flowNode(t, nodes.ReadWriteFileNodeType, map[string]any{"operation": "write", "fileName": asExpression("{{ $json.name }}.pdf")})
	ir.Settings = keepsOld
	if _, err := nodes.NewReadWriteFileExecutor(fixture.root, fixture.maxBytes).Execute(t.Context(), ir,
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": file}}}},
		engine.Request{Binaries: store, Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "acme"}}); err != nil {
		t.Errorf("a saved step = %v", err)
	}
}
