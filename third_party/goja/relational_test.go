package goja

import "testing"

func TestRelationalOperatorsGoFromLeftToRight(t *testing.T) {
	for src, want := range map[string]string{
		`[3 > 2 > 1, 0 < 50 < 10, 1 < 2 < 3 < 1, 5 >= 4 >= 1, 0 < -1 <= 0].join()`:                                                                             "false,true,false,true,true",
		`["a" in {a: 1} in {true: 1}, [] instanceof Array instanceof Object, 1 < 2 in {true: 1}].join()`:                                                       "true,false,true",
		`let order = ""; const f = (n) => { order += n; return n; }; f(1) < f(2) < f(3); order`:                                                                "123",
		`let s = ""; for (const k = 0 < 1 < 2 ? "a" : "b"; s < "aaa"; ) s += k; s`:                                                                             "aaa",
		`let s = ""; for (var k in {a: 1, b: 2}) s += k; s`:                                                                                                    "ab",
		`class A { #x = 1; static has(o) { return [#x in o, #x in o === true, #x in o in {true: 1}, #x in o < 1].join(); } } A.has(new A()) + " " + A.has({})`: "true,true,true,false false,false,false,true",
	} {
		v, err := New().RunString(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if got := v.String(); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
	for _, src := range []string{`for (var i = 0 in {}; ;) ;`, `class A { #x; f(o) { return #x < o; } }`, `class A { #x; f(o) { return 1 < #x in o; } }`, `class A { #x; f(o) { return #x in #x in o; } }`} {
		if _, err := Compile("", src, false); err == nil {
			t.Errorf("%s: no syntax error", src)
		}
	}
}
