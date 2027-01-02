package docedit_test

import (
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/docedit"
)

const compared = `{"id":"w1","schemaVersion":1,"name":"Orders","tags":["shop"],"settings":{"timezone":"Asia/Jakarta"},
	"nodes":[
		{"id":"a","name":"Start","type":"kilasflow.manualTrigger","typeVersion":1,"position":{"x":0,"y":0}},
		{"id":"b","name":"Get","type":"kilasflow.httpRequest","typeVersion":1,"position":{"x":150,"y":0},"parameters":{"url":"https://a.test","method":"GET"},"credentials":{"httpHeaderAuth":"c1"}},
		{"id":"c","name":"Old","type":"kilasflow.set","typeVersion":1,"position":{"x":300,"y":0},"parameters":{}}],
	"connections":[
		{"id":"1","kind":"main","source":{"nodeId":"a","port":"main"},"target":{"nodeId":"b","port":"main"}},
		{"id":"2","kind":"main","source":{"nodeId":"b","port":"main"},"target":{"nodeId":"c","port":"main"}}]}`

func TestCompare(t *testing.T) {
	for name, try := range map[string]struct{ after, want string }{
		"nothing but ids of connections, an id and empty parameters": {
			`{"id":"w2","schemaVersion":1,"name":"Orders","tags":["shop"],"settings":{"timezone":"Asia/Jakarta"},
	"nodes":[
		{"id":"a","name":"Start","type":"kilasflow.manualTrigger","typeVersion":1,"position":{"x":0,"y":0},"parameters":{},"disabled":false},
		{"id":"b","name":"Get","type":"kilasflow.httpRequest","typeVersion":1,"position":{"x":150,"y":0},"parameters":{"method":"GET","url":"https://a.test"},"credentials":{"httpHeaderAuth":"c1"}},
		{"id":"c","name":"Old","type":"kilasflow.set","typeVersion":1,"position":{"x":300,"y":0}}],
	"connections":[
		{"id":"9","kind":"main","source":{"nodeId":"b","port":"main"},"target":{"nodeId":"c","port":"main"}},
		{"id":"8","kind":"main","source":{"nodeId":"a","port":"main"},"target":{"nodeId":"b","port":"main"}}]}`,
			`{"identical":true,"cosmeticOnly":false,"nodes":[],"connections":[],"settings":[],"pinnedOutput":[],"other":[]}`,
		},
		"everything": {
			`{"id":"w1","schemaVersion":1,"name":"Orders 2","settings":{"timezone":"Asia/Jakarta","errorWorkflow":"w9"},
	"nodes":[
		{"id":"a","name":"Start","type":"kilasflow.manualTrigger","typeVersion":1,"position":{"x":0,"y":0},"disabled":true},
		{"id":"b","name":"Get orders","type":"kilasflow.httpRequest","typeVersion":1,"position":{"x":150,"y":5},"parameters":{"url":"https://b.test","method":"GET"},"credentials":{"httpHeaderAuth":"c2"}},
		{"id":"d","name":"New","type":"kilasflow.set","typeVersion":1,"position":{"x":300,"y":0}}],
	"connections":[
		{"id":"1","kind":"main","source":{"nodeId":"a","port":"main"},"target":{"nodeId":"b","port":"main"}},
		{"id":"2","kind":"main","source":{"nodeId":"b","port":"main"},"target":{"nodeId":"d","port":"main"}}],
	"pinData":{"Start":[]}}`,
			`{"identical":false,"cosmeticOnly":false,"name":{"field":"name","before":"Orders","after":"Orders 2"},"nodes":[` +
				`{"nodeId":"d","name":"New","type":"kilasflow.set","status":"added"},` +
				`{"nodeId":"c","name":"Old","type":"kilasflow.set","status":"removed"},` +
				`{"nodeId":"a","name":"Start","type":"kilasflow.manualTrigger","status":"changed","changes":[{"field":"disabled","before":false,"after":true}]},` +
				`{"nodeId":"b","name":"Get orders","type":"kilasflow.httpRequest","status":"changed","changes":[` +
				`{"field":"parameters.url","before":"https://a.test","after":"https://b.test"},` +
				`{"field":"credentials.httpHeaderAuth","before":"c1","after":"c2"},` +
				`{"field":"name","before":"Get","after":"Get orders"},` +
				`{"field":"position","before":{"x":150,"y":0},"after":{"x":150,"y":5}}]}],` +
				`"connections":[{"status":"added","kind":"main","source":"Get orders","sourcePort":"main","target":"New","targetPort":"main"},` +
				`{"status":"removed","kind":"main","source":"Get orders","sourcePort":"main","target":"Old","targetPort":"main"}],` +
				`"settings":[{"field":"errorWorkflow","after":"w9"}],"pinnedOutput":["Start"],"other":["tags"]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(docedit.Compare(read(t, []byte(compared)), read(t, []byte(try.after))))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != try.want {
				t.Errorf("got  %s\nwant %s", got, try.want)
			}
		})
	}
}

func TestARenamedNodeKeepsItsPinnedOutput(t *testing.T) {
	before := read(t, []byte(`{"nodes":[{"id":"a","name":"A"},{"id":"b","name":"B"}],"pinData":{"A":[{"json":{"n":1}}],"B":[]}}`))
	after := clone(t, before)
	if _, err := docedit.Rename(after, "a", "A2"); err != nil {
		t.Fatal(err)
	}
	if got := docedit.Compare(before, after); len(got.PinnedOutput) != 0 || len(got.Nodes) != 1 {
		t.Errorf("a rename reads as %+v", got)
	}
	delete(after["pinData"].(map[string]any), "B")
	if got := docedit.Compare(before, after).PinnedOutput; len(got) != 1 || got[0] != "B" {
		t.Errorf("PinnedOutput = %v, want B", got)
	}
}
