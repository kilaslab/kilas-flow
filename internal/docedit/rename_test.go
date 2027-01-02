package docedit_test

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/docedit"
)

func TestRenameRewritesEveryWayToReadANode(t *testing.T) {
	raw, err := os.ReadFile("testdata/rename.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct{ From, To, Text, Want string }
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, try := range file.Cases {
		document := map[string]any{"nodes": []any{
			map[string]any{"id": "1", "name": try.From},
			map[string]any{"id": "2", "name": "reader", "parameters": map[string]any{"deep": []any{map[string]any{"value": try.Text}}}},
		}}
		if _, err := docedit.Rename(document, "1", try.To); err != nil {
			t.Errorf("%q to %q: %v", try.From, try.To, err)
			continue
		}
		reader := document["nodes"].([]any)[1].(map[string]any)["parameters"]
		got := reader.(map[string]any)["deep"].([]any)[0].(map[string]any)["value"]
		if got != try.Want {
			t.Errorf("%q to %q in %s\n got %s\nwant %s", try.From, try.To, try.Text, got, try.Want)
		}
	}
	if len(file.Cases) < 20 {
		t.Errorf("only %d cases were read", len(file.Cases))
	}
}

func TestRenameChangesTheWholeDocument(t *testing.T) {
	document := read(t, []byte(`{"name":"w","futureField":{"n":12345678901234567890},"nodes":[
		{"id":"a","name":"Get orders","parameters":{"sum":"{{ $('Get orders').isExecuted }}"}},
		{"id":"b","name":"Mail","parameters":{"body":"{{ $('Get orders').item.json.id }} and {{ $('Get orders').item.json.to }}",
			"original":{"text":"{{ $('Get orders').item }}"}},"settings":{"note":"{{ $('Get orders').item }}"}}],
		"pinData":{"Get orders":[{"json":{}}],"Mail":[]}}`))
	changed, err := docedit.Rename(document, "Get orders", "  Orders ")
	if err != nil || changed != 4 {
		t.Fatalf("Rename() = %d, %v; want 4 places", changed, err)
	}
	want := read(t, []byte(`{"name":"w","futureField":{"n":12345678901234567890},"nodes":[
		{"id":"a","name":"Orders","parameters":{"sum":"{{ $('Orders').isExecuted }}"}},
		{"id":"b","name":"Mail","parameters":{"body":"{{ $('Orders').item.json.id }} and {{ $('Orders').item.json.to }}",
			"original":{"text":"{{ $('Get orders').item }}"}},"settings":{"note":"{{ $('Orders').item }}"}}],
		"pinData":{"Orders":[{"json":{}}],"Mail":[]}}`))
	if !reflect.DeepEqual(document, want) {
		t.Errorf("got  %v\nwant %v", document, want)
	}
}

func TestRenameRefusesWhatWouldMixNodesUp(t *testing.T) {
	document := read(t, []byte(`{"nodes":[{"id":"a","name":"A"},{"id":"b","name":"B"},{"id":"c","name":"C"},{"id":"d","name":"C"}]}`))
	before := clone(t, document)
	for _, try := range []struct {
		node, to string
		want     error
	}{
		{"A", "B", docedit.ErrNameTaken}, {"A", " ", docedit.ErrNoName}, {"x", "y", docedit.ErrNoNode},
		{"C", "y", docedit.ErrAmbiguous}, {"A", "A", nil},
	} {
		if _, err := docedit.Rename(document, try.node, try.to); !errors.Is(err, try.want) {
			t.Errorf("%s to %q = %v, want %v", try.node, try.to, err, try.want)
		}
	}
	if !reflect.DeepEqual(document, before) {
		t.Error("a refused rename changed the document")
	}
	if _, err := docedit.Rename(document, "d", "D"); err != nil {
		t.Errorf("by its id: %v", err)
	}
}
