package pyrun

import (
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

func TestJobs(t *testing.T) {
	for _, kind := range []string{Fresh, Snapshot} {
		runner, err := New(kind, 256<<20)
		if err != nil {
			t.Fatal(err)
		}
		run := func(source string) (string, error) {
			limits := jsrun.DefaultLimits()
			limits.Timeout = 3 * time.Second
			executed, err := runner.Execute(jsrun.Job{Source: source, Mode: jsrun.ModeAllItems, Input: `[{"json":{"a":1}}]`, Limits: limits})
			return strings.Join(executed.Outputs, ""), err
		}
		for _, test := range []struct{ source, want, fails string }{
			{"return [{'a': i['json']['a'] + 1} for i in _items]", `[{"json":{"a":2},"paired":null}]`, ""},
			{"import json, re, hashlib, datetime\njson.mark = 1\nreturn {'h': hashlib.sha256(b'a').hexdigest()[:8], 'r': re.sub('a+', 'b', 'caat'), 'f': 0.1 + 0.2}", `[{"json":{"h":"ca978112","r":"cbt","f":0.30000000000000004},"paired":null}]`, ""},
			{"import json\nreturn {'left': hasattr(json, 'mark')}", `[{"json":{"left":false},"paired":null}]`, ""},
			{"x = 1\nraise KeyError('no')", "", "KeyError: 'no' [line 2]"},
			{"while True: pass", "", "time limit"},
			{"x = []\nwhile True: x.append('x' * 1000000)", "", "memory"},
			{"open('/etc/passwd')", "", "FileNotFoundError"},
		} {
			got, err := run(test.source)
			if got != test.want || (err == nil) != (test.fails == "") || err != nil && !strings.Contains(err.Error(), test.fails) {
				t.Errorf("%s: %q gave %q, %v", kind, test.source, got, err)
			}
		}
	}
}
