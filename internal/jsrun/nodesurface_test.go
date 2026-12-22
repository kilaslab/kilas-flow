package jsrun

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// nodeSurfaceWalker lists the own properties of every built-in of a bare VM,
// and of its prototype, by path. The two intrinsics no global names are listed
// under the names the specification gives them.
const nodeSurfaceWalker = `(function () {
  var surface = {};
  function keys(object) {
    return Object.getOwnPropertyNames(object).concat(Object.getOwnPropertySymbols(object).map(function (symbol) {
      return '@@' + String(symbol).slice(14, -1);
    })).sort();
  }
  surface[''] = keys(globalThis);
  Object.getOwnPropertyNames(globalThis).sort().forEach(function (name) {
    var value = globalThis[name];
    if (value === null || (typeof value !== 'object' && typeof value !== 'function') || value === globalThis) return;
    surface[name] = keys(value);
    if (typeof value === 'function' && value.prototype) surface[name + '.prototype'] = keys(value.prototype);
  });
  var typed = Object.getPrototypeOf(Int8Array);
  surface['%TypedArray%'] = keys(typed);
  surface['%TypedArray%.prototype'] = keys(typed.prototype);
  surface['%IteratorPrototype%'] = keys(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())));
  return JSON.stringify(surface);
})()`

// The Node.js engine takes away what goja does not have, so that code sees the
// same built-ins on both. This holds the list it does that by to goja's own;
// rewrite it with -update-surface after an engine upgrade.
func TestTheNodeEngineKnowsGojasBuiltins(t *testing.T) {
	value, err := goja.New().RunString(nodeSurfaceWalker)
	if err != nil {
		t.Fatal(err)
	}
	var surface map[string][]string
	if err := json.Unmarshal([]byte(value.String()), &surface); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.MarshalIndent(surface, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	// One owner a line, so a change to one shows as one.
	text := strings.ReplaceAll(strings.ReplaceAll(string(encoded), "\n  ", " "), "\n ]", " ]") + "\n"
	if *updateSurface {
		if err := os.WriteFile("nodesurface.json", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if text != string(gojaSurface) {
		t.Fatal("goja's built-ins are not the ones nodesurface.json lists; rewrite it with -update-surface and review the difference")
	}
}
