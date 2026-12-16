package n8n_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// Every issue about a node names that node's n8n type and the version n8n
// wrote, whichever pass raised it: a translator, the connection pass or the
// graph checks. They used to raise theirs with no type, and the report showed
// "CheckCommand · v0" (FEAT-s99vdp). An issue about no node names neither, and
// a node that named no version gets no version, never a zero.
func TestImportIssuesCarryTheSourceTypeAndVersion(t *testing.T) {
	t.Parallel()

	result, err := n8n.Import([]byte(`{
	  "name": "Identity",
	  "tags": "not-a-list",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0]},
	    {"id":"b","name":"Fetch","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"position":[200,0],
	     "parameters":{"url":"https://example.com","options":{"bogusOption":true}}},
	    {"id":"c","name":"Shape","type":"n8n-nodes-base.set","position":[400,0],"parameters":{"options":{"bogus":true}}},
	    {"id":"d","name":"Stray","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[0,300]}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"Fetch","type":"main","index":0}]], "ai_weird": [[{"node":"Shape","type":"ai_weird","index":0}]]},
	    "Fetch": {"main": [[{"node":"Shape","type":"main","index":0}]]},
	    "Ghost": {"main": [[{"node":"Shape","type":"main","index":0}]]}
	  }
	}`), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}

	// The JSON is what the report reads, so the assertions are on the wire
	// form: "typeVersion":4.2 as n8n wrote it, and no "typeVersion":0 ever.
	wire := map[string]string{}
	for _, issue := range result.Unsupported {
		encoded, err := json.Marshal(issue)
		if err != nil {
			t.Fatalf("Marshal(%#v) error = %v", issue, err)
		}
		if strings.Contains(string(encoded), `"typeVersion":0`) {
			t.Errorf("issue %s carries a zero version", encoded)
		}
		wire[issue.Reason] = string(encoded)
	}
	find := func(needle string) string {
		t.Helper()
		for reason, encoded := range wire {
			if strings.Contains(reason, needle) {
				return encoded
			}
		}
		t.Fatalf("no issue mentions %q; issues = %v", needle, wire)
		return ""
	}
	wants := func(encoded string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(encoded, part) {
				t.Errorf("issue %s, want it to contain %s", encoded, part)
			}
		}
	}
	lacks := func(encoded string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if strings.Contains(encoded, part) {
				t.Errorf("issue %s, want it without %s", encoded, part)
			}
		}
	}

	// A translator issue, on a fractional version.
	wants(find(`"bogusOption"`), `"type":"n8n-nodes-base.httpRequest"`, `"typeVersion":4.2,`)
	// A translator issue on a node that named no version: the type, no version.
	shape := find(`the Set option "bogus"`)
	wants(shape, `"type":"n8n-nodes-base.set"`)
	lacks(shape, `"typeVersion"`)
	// A connection issue names its node by name only, and is still stamped.
	wants(find(`on channel "ai_weird"`), `"nodeName":"Manual"`, `"type":"n8n-nodes-base.manualTrigger"`, `"typeVersion":1,`)
	// A graph issue about a node: the note on a node no trigger reaches, which
	// the import switched off.
	wants(find(`not connected to any trigger`), `"nodeName":"Stray"`, `"nodeId":"d"`, `"type":"n8n-nodes-base.noOp"`, `"typeVersion":1,`)
	// About a name that is no node: nothing to stamp.
	lacks(find(`starts at "Ghost"`), `"type"`, `"typeVersion"`)
	// A file-level issue names no node, so no type and no version.
	lacks(find(`tags are not a list`), `"type"`, `"typeVersion"`)
}
