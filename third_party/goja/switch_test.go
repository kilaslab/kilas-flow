package goja

import "testing"

func TestSwitchWithVariablesAndEval(t *testing.T) {
	for src, want := range map[string]string{
		`(function (v) { switch (v) { case 1: let a = "one"; return eval("a"); default: return "other"; } })(1)`:                                                                                    "one",
		`(function (v) { switch (v) { case 1: let a = 1; default: eval("v += 1"); return v; } })(5)`:                                                                                                "6",
		`(function () { let r = ""; for (let i = 0; i < 60; i++) switch (i % 3) { case 0: const k = i; r = eval("k + 1"); break; case 1: continue; case eval("2"): r += "."; } return r; })()`:      "58.",
		`(function () { switch (3) { case 1: let a; case 2: eval("1"); } return "past"; })()`:                                                                                                       "past",
		`(function () { let r = []; switch (2) { case 1: let a = 1; break; case 2: r.push(() => 7, eval("8")); function f() { return 9; } r.push(f); } return [r[0](), r[1], r[2]()].join(); })()`:  "7,8,9",
		`(function () { let a = 1, s = 0; for (const x of [1, 2]) { let y = x; switch (y) { case 1: let a = 5; s += eval("a + y"); break; case 2: s += eval("(() => y)()"); } } return s + a; })()`: "9",
		`(function () { try { switch (1) { case 1: let a = 2; eval("throw a"); } } catch (e) { return "caught " + e; } })()`:                                                                        "caught 2",
		`eval("switch (2) { case 2: let q = 4; eval('q') + 1 }")`:                                                                                                                                   "5",
		`switch (2) { case 2: let q = 4; eval("q") + 1 }`:                                                                                                                                           "5",
		`(function () { with ({w: 3}) { switch (w) { case 3: let a = 1; return a + w; } } })()`:                                                                                                     "4",
	} {
		v, err := New().RunString(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if got := v.String(); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
}
