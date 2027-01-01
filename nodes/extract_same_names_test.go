package nodes

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A sheet with two columns called "phone" gave only the second.
func TestExtractFromFileKeepsBothColumnsOfOneName(t *testing.T) {
	t.Parallel()
	files, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(files, "acme", "exec-1")
	ref, err := store.Put("people.csv", "text/csv", bytes.NewReader([]byte("name,phone, phone ,,\nSari,0812,0813,x,y\n")))
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		settings map[string]any
		want     map[string]any
	}{
		{nil, map[string]any{"name": "Sari", "phone": "0812", "phone_1": "0813", "": "y"}},
		{map[string]any{workflow.OldResultsSetting: true}, map[string]any{"name": "Sari", "phone": "0813", "": "y"}},
	} {
		output, err := executeExtractFromFile(t.Context(), workflow.IRNode{Name: "Read", Parameters: map[string]any{"operation": "csv"}, Settings: step.settings},
			workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
		if err != nil {
			t.Fatal(err)
		}
		if got := output[0][0].JSON; !reflect.DeepEqual(got, step.want) {
			t.Errorf("with settings %v: %v, want %v", step.settings, got, step.want)
		}
	}
}

func TestColumnsOfOneNameGetNumbers(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ header, want []string }{
		{[]string{"a", "a", "a"}, []string{"a", "a_1", "a_2"}},
		// A name that the sheet has itself stays with its column.
		{[]string{"a", "a", "a_1", "a_1"}, []string{"a", "a_2", "a_1", "a_1_1"}},
		{[]string{"a", "A", "b"}, []string{"a", "A", "b"}},
	} {
		if got := spreadsheetHeaderKeys(textCells([][]string{test.header})[0], false); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%v: %v, want %v", test.header, got, test.want)
		}
	}
}
