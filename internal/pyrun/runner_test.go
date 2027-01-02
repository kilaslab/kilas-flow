//go:build linux && !race && (arm64 || (amd64 && !amd64.v2))

package pyrun

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

var shared = sync.OnceValues(func() (*Runner, error) { return New(192 << 20) })

func newRunner(t *testing.T) *Runner {
	t.Helper()
	runner, err := shared()
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func job(source string, mode jsrun.Mode, items ...string) jsrun.Job {
	limits := jsrun.DefaultLimits()
	limits.Timeout = 5 * time.Second
	if mode == "" {
		mode = jsrun.ModeAllItems
	}
	return jsrun.Job{Source: source, Mode: mode, Input: "[" + strings.Join(items, ",") + "]", Count: len(items), Limits: limits}
}

func returned(t *testing.T, outputs []string) []map[string]any {
	t.Helper()
	var all []map[string]any
	for _, output := range outputs {
		var items []struct {
			JSON map[string]any `json:"json"`
		}
		if err := json.Unmarshal([]byte(output), &items); err != nil {
			t.Fatal(err, output)
		}
		for _, item := range items {
			all = append(all, item.JSON)
		}
	}
	return all
}

func TestExecute(t *testing.T) {
	runner := newRunner(t)
	const ada, budi = `{"json":{"name":"Ada","n":1}}`, `{"json":{"name":"Budi","n":2}}`
	for _, test := range []struct {
		name, source string
		mode         jsrun.Mode
		want         string
		fails        string
	}{
		{"all items", "return [{'json': {'n': i['json']['n'] + 1}} for i in _items]", "", `[{"json":{"n":2},"paired":null},{"json":{"n":3},"paired":null}]`, ""},
		{"the same items", "for i in _items:\n  i['json']['x'] = 1\nreturn _items", "", `[{"json":{"name":"Ada","n":1,"x":1},"paired":0},{"json":{"name":"Budi","n":2,"x":1},"paired":1}]`, ""},
		{"plain dicts", "return {'a': 1}", "", `[{"json":{"a":1},"paired":null}]`, ""},
		{"a pairing of its own", "return [{'json': {}, 'pairedItem': {'item': 1}}]", "", `[{"json":{},"paired":1}]`, ""},
		{"nothing", "pass", "", `[]`, ""},
		{"each item", "return {'hi': _item['json']['name']}", jsrun.ModeEachItem, `[{"json":{"hi":"Ada"},"paired":0}][{"json":{"hi":"Budi"},"paired":1}]`, ""},
		{"each item, some dropped", "if _item['json']['n'] == 2: return _item", jsrun.ModeEachItem, `[][{"json":{"name":"Budi","n":2},"paired":1}]`, ""},
		{"n8n's older names", "for item in _input.all():\n  item.json.n = item.json.n * 2\n  item.json['m'] = item['json']['name'].lower()\nreturn _input.all()", "", `[{"json":{"name":"Ada","n":2,"m":"ada"},"paired":0},{"json":{"name":"Budi","n":4,"m":"budi"},"paired":1}]`, ""},
		{"n8n's older names, each item", "return {'a': _json.name, 'b': _input.item.json.n}", jsrun.ModeEachItem, `[{"json":{"a":"Ada","b":1},"paired":0}][{"json":{"a":"Budi","b":2},"paired":1}]`, ""},
		{"what JSON has no form for", "import datetime, decimal\nreturn {'d': datetime.date(2027, 1, 2), 'x': decimal.Decimal('1.50')}", "", `[{"json":{"d":"2027-01-02","x":"1.50"},"paired":null}]`, ""},
		{"text of every kind", "return {'t': 'é 😀 \\u2028', 'big': 2**70}", "", "[{\"json\":{\"t\":\"é 😀 \u2028\",\"big\":1180591620717411303424},\"paired\":null}]", ""},
		{"time zones", "import datetime, zoneinfo\nreturn {'t': datetime.datetime(2027, 1, 2, tzinfo=zoneinfo.ZoneInfo('Asia/Jakarta')).isoformat()}", "", `[{"json":{"t":"2027-01-02T00:00:00+07:00"},"paired":null}]`, ""},
		{"a function and a class", "class A:\n  x = 1\ndef f(n): return n + A.x\nreturn {'n': f(1)}", "", `[{"json":{"n":2},"paired":null}]`, ""},

		{"an error's line", "x = 1\nraise KeyError('no')", "", "", "KeyError: 'no' [line 2]"},
		{"an error's item", "return {'n': 1 // (_item['json']['n'] - 2)}", jsrun.ModeEachItem, "", "[line 1, for item 1]"},
		{"syntax", "x = 1\nif x\n  pass", "", "", "SyntaxError: expected ':' [line 2"},
		{"a package", "import pandas", "", "", "there is no module 'pandas' here: this Python has its standard library and no packages from pip [line 1]"},
		{"a module left out", "import sqlite3", "", "", "this Python was built without the module 'sqlite3' [line 1]"},
		{"not items", "return 7", "", "", "the code returned a value of type int, and a list of items was expected"},
		{"not items inside", "return [1]", "", "", "the code returned a value of type int where an item, a dict, was expected"},
		{"not a number", "return {'n': float('nan')}", "", "", "NaN or infinite"},
		{"an item in itself", "x = {}\nx['x'] = x\nreturn x", "", "", "holds itself"},
		{"exit", "import sys\nsys.exit(1)", "", "", "use return"},
		{"a harder exit", "import os\nos._exit(1)", "", "", "os._exit"},
		{"recursion", "def f(): return f()\nf()", "", "", "RecursionError"},
	} {
		t.Run(test.name, func(t *testing.T) {
			executed, err := runner.Execute(job(test.source, test.mode, ada, budi))
			if test.fails != "" {
				if err == nil || !strings.Contains(err.Error(), test.fails) {
					t.Fatalf("failed with %v, want %q", err, test.fails)
				}
				return
			}
			if got := strings.Join(executed.Outputs, ""); err != nil || got != test.want {
				t.Fatalf("gave %s, %v\nwant %s", got, err, test.want)
			}
		})
	}
}

func TestGoesOnPastAFailedItem(t *testing.T) {
	j := job("return {'n': 1 // _item['json']['n']}", jsrun.ModeEachItem, `{"json":{"n":1}}`, `{"json":{"n":0}}`, `{"json":{"n":1}}`)
	j.ContinueOnItemError = true
	executed, err := newRunner(t).Execute(j)
	if err != nil || len(executed.Outputs) != 3 || executed.Outputs[1] != "" || len(executed.Failures) != 1 || executed.Failures[0].Index != 1 {
		t.Fatalf("%+v, %v", executed, err)
	}
	if text := executed.Failures[0].Error.Decode().Error(); !strings.Contains(text, "ZeroDivisionError") {
		t.Error(text)
	}
}

func TestConsole(t *testing.T) {
	j := job("import sys\nprint('a', 1)\nprint('b\\nc', end='')\nprint('oops', file=sys.stderr)\nraise ValueError('x')", "")
	executed, err := newRunner(t).Execute(j)
	if err == nil || len(executed.Console) != 4 {
		t.Fatalf("%+v, %v", executed.Console, err)
	}
	if first, second := executed.Console[0], executed.Console[2]; first.Text != "a 1" || first.Level != "log" || second.Level != "error" || time.Since(first.At) > time.Minute || time.Since(first.At) < -time.Minute {
		t.Errorf("%+v", executed.Console)
	}
	j = job("for i in range(100000): print('x' * 100)", "")
	j.Limits.MaxConsoleBytes = 1000
	executed, err = newRunner(t).Execute(j)
	size := 0
	for _, line := range executed.Console {
		size += len(line.Text) + 1
	}
	if err != nil || !executed.ConsoleTruncated || size > 1000 || size < 900 {
		t.Errorf("%d bytes kept, truncated %v, %v", size, executed.ConsoleTruncated, err)
	}
}

// TestNothingStays is the promise of the image: a run leaves nothing for the next.
func TestNothingStays(t *testing.T) {
	runner := newRunner(t)
	_, err := runner.Execute(job("import json, builtins, sys\njson.mark = 1\nbuiltins.mark = 2\nsys.modules['mark'] = 3\ndel json.loads", ""))
	if err != nil {
		t.Fatal(err)
	}
	executed, err := runner.Execute(job("import json, builtins, sys\nreturn {'left': [hasattr(json, 'mark'), hasattr(builtins, 'mark'), 'mark' in sys.modules, not hasattr(json, 'loads')]}", ""))
	if err != nil || !strings.Contains(executed.Outputs[0], "[false,false,false,false]") {
		t.Error(executed.Outputs, err)
	}
	random := func() string {
		executed, err := runner.Execute(job("import random, uuid\nreturn {'r': random.random(), 'u': uuid.uuid4().hex}", ""))
		if err != nil {
			t.Fatal(err)
		}
		return executed.Outputs[0]
	}
	if first, second := random(), random(); first == second {
		t.Error("two runs drew the same numbers")
	}
}

// TestReach tries what the code of a node must not get at.
func TestReach(t *testing.T) {
	runner := newRunner(t)
	for name, source := range map[string]string{
		"a file":             "open('/etc/passwd').read()",
		"a file by its path": "import os\nos.open('/proc/self/environ', os.O_RDONLY)",
		"a folder":           "import os\nassert set(os.listdir('/')) - {'tz'} and not os.path.exists('/etc') and not os.path.exists('/proc')\nraise OSError('as it should be')",
		"writing":            "open('/x', 'w')",
		"a program":          "import subprocess\nsubprocess.run(['true'])",
		"a fork":             "import os\nos.fork()",
		"a pipe":             "import os\nos.pipe()",
		"a socket":           "import socket\nsocket.create_connection(('127.0.0.1', 80), 1)",
		"a name":             "import socket\nsocket.getaddrinfo('localhost', 80)",
		"a listener":         "import socket\ns = socket.socket()\ns.bind(('127.0.0.1', 0))\ns.listen()",
		"HTTP":               "import urllib.request\nurllib.request.urlopen('http://127.0.0.1')",
		"a thread":           "import threading\nt = threading.Thread(target=print)\nt.start()\nt.join()\nraise",
		"native code":        "import ctypes",
		"an environment":     "import os\nassert dict(os.environ) == {}, os.environ\nraise OSError('as it should be')",
	} {
		executed, err := runner.Execute(job(source, ""))
		var script *jsrun.ScriptError
		if !errors.As(err, &script) || script.Name == "AssertionError" {
			t.Errorf("%s: %v, %v", name, executed.Outputs, err)
		}
	}
}

func TestLimits(t *testing.T) {
	runner := newRunner(t)
	j := job("x = []\nwhile True: x.append('x' * 1000000)", "")
	if _, err := runner.Execute(j); !errors.Is(err, jsrun.ErrMemoryLimit) || !strings.Contains(err.Error(), "192 MiB") {
		t.Errorf("memory: %v", err)
	}
	j = job("return {'x': 'x' * 2000}", "")
	j.Limits.MaxOutputBytes = 1000
	if _, err := runner.Execute(j); !errors.Is(err, jsrun.ErrOutputLimit) {
		t.Errorf("output: %v", err)
	}
	j = job("while True: pass", "")
	j.Limits.Timeout = 300 * time.Millisecond
	began := time.Now()
	if _, err := runner.Execute(j); !errors.Is(err, jsrun.ErrTimeLimit) || time.Since(began) > 2*time.Second || runner.Stuck() {
		t.Errorf("time: %v after %v, stuck %v", err, time.Since(began), runner.Stuck())
	}
	if executed, err := runner.Execute(job("return {'after': 1}", "")); err != nil || len(executed.Outputs) != 1 {
		t.Errorf("after the limits: %v, %v", executed, err)
	}
}

func TestSleep(t *testing.T) {
	began := time.Now()
	executed, err := newRunner(t).Execute(job("import time\nbegan = time.monotonic()\ntime.sleep(0.3)\nreturn {'slept': time.monotonic() - began}", ""))
	if err != nil || time.Since(began) < 300*time.Millisecond || returned(t, executed.Outputs)[0]["slept"].(float64) < 0.3 {
		t.Errorf("%v after %v, %v", executed.Outputs, time.Since(began), err)
	}
}

// TestLeftBehind is code that the interpreter cannot stop: the run ends in time all the
// same, and the runner says that its process is of no more use.
func TestLeftBehind(t *testing.T) {
	for name, source := range map[string]string{
		"catches everything": "while True:\n  try:\n    while True: pass\n  except BaseException: pass",
		"one long call":      "return {'n': sum(range(10**11))}",
		"a sleep":            "import time\ntime.sleep(20)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runner, err := New(MinCeiling)
			if err != nil {
				t.Fatal(err)
			}
			j := job(source, "")
			j.Limits.Timeout = 200 * time.Millisecond
			began := time.Now()
			if _, err := runner.Execute(j); !errors.Is(err, jsrun.ErrTimeLimit) || time.Since(began) > 3*time.Second || !runner.Stuck() {
				t.Errorf("%v after %v, stuck %v", err, time.Since(began), runner.Stuck())
			}
		})
	}
}
