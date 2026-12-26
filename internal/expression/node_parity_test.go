package expression_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

var markRefused = flag.Bool("mark-refused", false, "mark the cases in testdata/node.jsonl that expressions refuse")

// TestExpressionsAnswerAsNodeDoes holds the evaluator to what Node 22 answered for
// the same text: regular expressions, dates, English formats, spread and
// functions with statements. Another value is a bug whatever it is. An error is
// one only where the case is not marked as refused.
//
// scripts/expression-parity.mjs writes the file, from expressions it makes up.
func TestExpressionsAnswerAsNodeDoes(t *testing.T) {
	t.Parallel()
	file, err := os.Open("testdata/node.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	count, marked := 0, bytes.Buffer{}
	for lines := bufio.NewScanner(file); lines.Scan(); count++ {
		var testCase struct {
			Expression string         `json:"e"`
			Item       map[string]any `json:"j"`
			Zone       string         `json:"z"`
			Result     any            `json:"r"`
			Refused    bool           `json:"refused,omitempty"`
		}
		if err := json.Unmarshal(lines.Bytes(), &testCase); err != nil {
			t.Fatal(err)
		}
		template := "{{ " + testCase.Expression + " }}"
		got, err := expression.Evaluate(template, expression.Context{JSON: testCase.Item, Timezone: testCase.Zone, Now: time.UnixMilli(1709630430123)})
		if *markRefused {
			testCase.Refused = err != nil
			line := json.NewEncoder(&marked)
			line.SetEscapeHTML(false)
			if err := line.Encode(testCase); err != nil {
				t.Fatal(err)
			}
		}
		if err != nil {
			if testCase.Refused {
				continue
			}
			t.Errorf("%s in %s of %v: %v, and Node answers %v", testCase.Expression, testCase.Zone, testCase.Item, err, testCase.Result)
			continue
		}
		written, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var read any
		if err := json.Unmarshal(written, &read); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(read, testCase.Result) {
			t.Errorf("%s in %s of %v = %s, and Node answers %v", testCase.Expression, testCase.Zone, testCase.Item, written, testCase.Result)
		}
		if _, err := expression.Inspect(template); err != nil {
			t.Errorf("%s works, and Inspect refuses it: %v", testCase.Expression, err)
		}
	}
	if *markRefused {
		if err := os.WriteFile("testdata/node.jsonl", marked.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if count < 2000 {
		t.Errorf("only %d cases", count)
	}
}
