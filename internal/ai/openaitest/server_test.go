package openaitest_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

// The server is only worth testing against while it refuses what the API
// refuses, so the refusals are held here one by one.
func TestCheckRefusesWhatTheAPIRefuses(t *testing.T) {
	t.Parallel()

	const user = `{"role":"user","content":"hi"}`
	const asked = `{"role":"assistant","content":"","tool_calls":[{"id":"a","type":"function","function":{"name":"f","arguments":"{}"}},{"id":"b","type":"function","function":{"name":"f","arguments":"{}"}}]}`
	cases := map[string]struct {
		body string
		want string
	}{
		"a plain question":         {`{"model":"m","messages":[` + user + `]}`, ""},
		"no model":                 {`{"messages":[` + user + `]}`, "model"},
		"no messages":              {`{"model":"m","messages":[]}`, "messages is empty"},
		"both calls answered":      {`{"model":"m","messages":[` + user + `,` + asked + `,{"role":"tool","tool_call_id":"b","content":"2"},{"role":"tool","tool_call_id":"a","content":"1"}]}`, ""},
		"one call left unanswered": {`{"model":"m","messages":[` + user + `,` + asked + `,{"role":"tool","tool_call_id":"a","content":"1"}]}`, "no tool messages answering"},
		"a user turn between":      {`{"model":"m","messages":[` + user + `,` + asked + `,` + user + `]}`, "must be followed by tool messages"},
		"a result with no call":    {`{"model":"m","messages":[` + user + `,{"role":"tool","tool_call_id":"a","content":"1"}]}`, "must be a response"},
		"a result with no content": {`{"model":"m","messages":[` + user + `,` + asked + `,{"role":"tool","tool_call_id":"a"}]}`, "needs content"},
		"a choice with no tools":   {`{"model":"m","tool_choice":"required","messages":[` + user + `]}`, "tool_choice"},
		"a name with a space":      {`{"model":"m","tools":[{"type":"function","function":{"name":"my tool"}}],"messages":[` + user + `]}`, "function name"},
		"an array with no items":   {`{"model":"m","tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"list":{"type":"array"}}}}}],"messages":[` + user + `]}`, "missing items"},
		"usage asked of no stream": {`{"model":"m","stream_options":{"include_usage":true},"messages":[` + user + `]}`, "stream_options"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var request openaitest.Request
			if err := json.Unmarshal([]byte(test.body), &request); err != nil {
				t.Fatal(err)
			}
			request.Raw = json.RawMessage(test.body)
			got := openaitest.Check(request)
			if (test.want == "") != (got == "") || !strings.Contains(got, test.want) {
				t.Errorf("Check() = %q, want it to contain %q", got, test.want)
			}
		})
	}
}
