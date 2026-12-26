package goja

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// FAST=eager runs any test with every loop translated at its first pass, and
// FAST=off with none.
func init() {
	switch os.Getenv("FAST") {
	case "eager":
		fastEager.Store(true)
	case "off":
		fastOff.Store(true)
	}
}

// everyWay runs a script interpreted, with its loops translated at the first
// pass, and with them translated once they are hot, and returns what the three
// gave: the value, or the exception with its stack.
func everyWay(t *testing.T, source string) (interpreted, eager, hot string) {
	t.Helper()
	defer func() { fastOff.Store(false); fastEager.Store(false) }()
	run := func() (out string) {
		defer func() {
			if x := recover(); x != nil {
				out = fmt.Sprint("panic: ", x)
			}
		}()
		r := New()
		r.SetMaxCallStackSize(400)
		v, err := r.RunScript("loop.js", source)
		var thrown *Exception
		switch {
		case errors.As(err, &thrown):
			return thrown.String()
		case err != nil:
			return err.Error()
		}
		return v.String()
	}
	fastOff.Store(true)
	interpreted = run()
	fastOff.Store(false)
	fastEager.Store(true)
	eager = run()
	fastEager.Store(false)
	return interpreted, eager, run()
}

func TestTranslatedLoops(t *testing.T) {
	for _, c := range []struct{ name, source, want string }{
		{"a do-while whose only way out is its condition",
			`(function () { let i = 0; do { i++ } while (i < 100); return i })()`, "100"},
		{"a do-while in an eval, for the value it completes with",
			`eval('8; do { switch ("a") { case "a": 9; case "b": 10; continue; } } while (false)')`, "10"},
		{"a do-while as the last thing in a function that loops around it",
			`(function () { let n = 0; for (let k = 0; k < 40; k++) { let i = 0; do { i++; n++ } while (i < k) } return n })()`, "781"},
		{"an exception caught in the same frame sees the locals",
			`(function () { let i = 0, s = 0; try { for (;;) { i++; s += i; if (i === 77) null.x } } catch (e) { return [i, s, e.name].join() } })()`, "77,3003,TypeError"},
		{"an exception inside a block of the loop",
			`(function () { let out = []; for (let i = 0; i < 60; i++) { try { let k = i * 2; if (k % 50 === 0) throw new Error('at ' + k); out.push(k) } catch (e) { out.push(e.message) } finally { out.push('f') } } return out.length + out[0] + out[75] })()`, "120at 0f"},
		{"return inside a try inside a loop",
			`(function () { let log = 0; function f() { for (let i = 0; i < 90; i++) { try { if (i === 50) return i } finally { log++ } } } return f() + ',' + log })()`, "50,51"},
		{"a variable read before its declaration",
			`(function () { let hits = 0; for (let i = 0; i < 50; i++) { try { x; hits += 100 } catch (e) { hits++ } let x = i } return hits })()`, "50"},
		{"a const assigned in a loop",
			`(function () { const c = 1; let hits = 0; for (let i = 0; i < 50; i++) { try { c = i } catch (e) { hits++ } } return c + ',' + hits })()`, "1,50"},
		{"integers past what a float64 holds exactly",
			`(function () { let a = 9007199254740990, out = []; for (let i = 0; i < 40; i++) { a += 1; if (i < 4) out.push(a) } return out.join() + ',' + a })()`,
			"9007199254740991,9007199254740992,9007199254740992,9007199254740992,9007199254740992"},
		{"the sign of zero",
			`(function () { let n = 0, m = 0; for (let i = -30; i < 30; i++) { if (Object.is(i * 0, -0)) n++; if (Object.is(i % 5, -0)) m++; } return n + ',' + m })()`, "30,6"},
		{"shifts take their count modulo 32",
			`(function () { let a = 0, b = 0, c = 0; for (let i = 0; i < 70; i++) { a ^= 1 << i; b ^= -5 >> i; c = (c + (-1 >>> i)) % 4294967291 } return [a, b, c].join() })()`, ""},
		{"NaN in every comparison",
			`(function () { let n = 0; const x = NaN; for (let i = 0; i < 40; i++) { if (i < x) n++; if (i >= x) n++; if (x === x) n++; if (x != x) n += 100; if (!(x <= i)) n += 1000 } return n })()`, "44000"},
		{"numbers and strings mixed",
			`(function () { let s = 0; for (let i = 0; i < 40; i++) { s = i === 20 ? s + 'x' : s + i } return s })()`, ""},
		{"BigInt arithmetic",
			`(function () { let a = 1n; for (let i = 1n; i < 40n; i++) a = a * i % 1000000007n; let e = ''; try { for (let i = 0; i < 40; i++) a = i > 30 ? a + 1 : a } catch (x) { e = x.name } return a + e })()`, ""},
		{"getters, setters and valueOf run once each, in order",
			`(function () { const log = []; const o = { get a() { log.push('g'); return 2 }, set a(v) { log.push('s' + v) } }; const v = { valueOf() { log.push('v'); return 3 } }; for (let i = 0; i < 30; i++) { o.a += v } return log.length + log.slice(0, 4).join('') })()`, "90gvs5g"},
		{"a proxy for an array",
			`(function () { let n = 0; const p = new Proxy([1, 2, 3], { get(t, k) { n++; return t[k] } }); let s = 0; for (let k = 0; k < 30; k++) for (let i = 0; i < p.length; i++) s += p[i]; return s + ',' + n })()`, "180,210"},
		{"an array that shrinks and grows under the loop",
			`(function () { const a = [1, 2, 3, 4, 5, 6, 7, 8]; let s = 0; for (let i = 0; i < 100; i++) { s += a[i % 8] === undefined ? 1000 : a[i % 8]; if (i === 40) a.length = 2; if (i === 80) a[6] = 9 } return s })()`, ""},
		{"holes read the prototype",
			`(function () { Array.prototype[1] = 7; try { const a = [1, , 3]; let s = 0; for (let i = 0; i < 90; i++) s += a[i % 3]; return s } finally { delete Array.prototype[1] } })()`, "330"},
		{"a frozen array and an accessor among the elements",
			`(function () { const a = Object.freeze([1, 2]); const b = [1, 2]; let n = 0; Object.defineProperty(b, 0, { get() { return ++n } }); let s = 0; for (let i = 0; i < 50; i++) { a[0] = 9; s += a[0] + b[0] } return s })()`, "1325"},
		{"typed arrays convert what they are given",
			`(function () { const a = new Uint8Array(4), c = new Uint8ClampedArray(4), f = new Float32Array(4); for (let i = 0; i < 400; i++) { a[i & 7] = i * 1.7; c[i & 3] = i - 50; f[i & 3] += 0.1 } return [a.join(), c.join(), f[0] > 9.99 && f[0] < 10.01].join() })()`, ""},
		{"a detached buffer",
			`(function () { const a = [1, 2, 3]; let s = 0; for (let i = -5; i < 40; i++) { const v = a[i]; if (v !== undefined) s += v; if (a['1'] !== 2 || a[1.5] !== undefined) s += 1000 } return s })()`, "6"},
		{"closures over each pass's own variable",
			`(function () { const f = []; for (let i = 0; i < 50; i++) { let j = i * 2; f.push(() => (i += 1) + (j += 1)) } f[3](); return f[3]() + ',' + f[49]() })()`, "13,149"},
		{"arguments that the loop assigns, sloppy and strict",
			`(function () { function a(x, y) { for (let i = 0; i < 40; i++) x += y; return x + arguments[0] } function b(x, y) { 'use strict'; for (let i = 0; i < 40; i++) x += y; return x + arguments[0] } return a(1, 2) + ',' + b(1, 2) + ',' + a(1) })()`, "162,82,NaN"},
		{"generators keep their loop between two values",
			`(function () { function* g() { for (let i = 0, s = 0; i < 60; i++) { s += i; if (s % 7 === 0) yield s } } return [...g()].join() })()`, ""},
		{"labels out of loops in loops",
			`(function () { let n = 0; outer: for (let i = 0; i < 60; i++) { for (let j = 0; j < 60; j++) { if (j === i) continue outer; if (i === 50) break outer; n++ } } return n })()`, "1225"},
		{"with a function called from the loop and one that loops itself",
			`(function () { function inner(k) { let s = 0; for (let i = 0; i < k; i++) s += i; return s } let t = 0; for (let i = 0; i < 40; i++) t += inner(i); return t })()`, "9880"},
		{"callbacks nested deeper than translated loops may be",
			`(function () { let n = 0; function down(k) { for (let i = 0; i < 2; i++) { n++; if (k > 0 && i === 1) [0].forEach(() => down(k - 1)) } } down(60); return n })()`, "122"},
		{"a loop that throws in a callback of a loop",
			`(function () { let n = 0; for (let i = 0; i < 50; i++) { try { [1, 2, 3].forEach((x) => { for (let j = 0; j < 30; j++) if (j === 25 && x === 2) throw new Error('' + n); n += x }) } catch (e) { n += 10 } } return n })()`, "550"},
		{"an iterator closed by a break",
			`(function () { let closed = 0, n = 0; const it = { [Symbol.iterator]() { return { next: () => ({ value: 1, done: false }), return() { closed++; return {} } } } }; for (let k = 0; k < 30; k++) for (const x of it) { n += x; if (n % 30 === 0) break } return closed + ',' + n })()`, "30,900"},
		{"a generator that throws once the loop over it is hot",
			`(function () { function* pages() { for (let i = 0; i < 30; i++) yield i; throw new Error('page 30') } let n = 0; try { for (const p of pages()) n += p } catch (e) { return n + e.message } return n })()`, "435page 30"},
		{"an iterator that throws, caught by the caller",
			`(function () { const bad = { [Symbol.iterator]() { let i = 0; return { next() { if (i++ >= 30) throw new Error('page 30'); return { value: 1, done: false } } } } }; function total() { let n = 0; for (const x of bad) n += x; return n } try { return total() } catch (e) { return 'caught ' + e.message } })()`, "caught page 30"},
		{"a getter that throws after it looped itself",
			`(function () { let n = 0; const o = { get x() { let s = 0; for (let i = 0; i < 40; i++) s += i; if (n > 50) throw new Error('at ' + n); return s } }; try { for (let i = 0; i < 90; i++) n += o.x > 0 ? 1 : 0 } catch (e) { return e.message } return n })()`, "at 51"},
		{"a case that skips a declaration and comes back from a call",
			`(function () { const id = (v) => v; let sum = 0; try { for (let j = 0; j < 60; j++) { switch (j < 50 ? 0 : 2) { case 0: let x = 5; case id(...[2]): sum += id(1); sum = sum + x } } } catch (e) { return sum + e.name } return sum })()`, "301ReferenceError"},
		{"push when the prototype has a setter for the element",
			`(function () { const a = [1]; let n; Object.defineProperty(Array.prototype, '1', { set(v) {}, configurable: true }); try { for (let i = 0; i < 50; i++) { a.length = 1; n = a.push(i) } } finally { delete Array.prototype[1] } return [n, a.length].join() })()`, "2,2"},
		{"the line of an uncaught exception",
			"function f(a) {\n  let s = 0;\n  for (let i = 0; i < 99; i++) {\n    s += i;\n    if (i > 60)\n      s += a.b.c;\n  }\n}\nf({})", ""},
		{"the line of an exception in a function the loop calls",
			"function g(i) {\n  if (i === 70) throw new Error('seventy');\n  return i;\n}\nfunction f() {\n  let s = 0;\n  for (let i = 0; i < 99; i++) {\n    s +=\n      g(i);\n  }\n}\nf()", ""},
		{"a recursion without an end",
			"function f(n) { for (let i = 0; i < 3; i++) n += i; return f(n) }\nf(0)", ""},
		{"a direct eval that adds to the scope",
			`(function () { var s = 0; for (var i = 0; i < 40; i++) { eval('var q = i * 2; s += q') } return s + q })()`, "1638"},
		{"a with statement",
			`(function () { const o = { x: 1 }; let s = 0; with (o) { for (let i = 0; i < 40; i++) { x += i; s += x } } return s + ',' + o.x })()`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			interpreted, eager, hot := everyWay(t, c.source)
			if c.want != "" && interpreted != c.want {
				t.Errorf("interpreted = %s, want %s", interpreted, c.want)
			}
			if eager != interpreted {
				t.Errorf("translated at once = %s\ninterpreted = %s", eager, interpreted)
			}
			if hot != interpreted {
				t.Errorf("translated when hot = %s\ninterpreted = %s", hot, interpreted)
			}
		})
	}
}

// A loop that is meant to run on registers and quietly does not would cost
// nothing but time, which no other test sees.
func TestUsualHotLoopsAreTranslated(t *testing.T) {
	for name, source := range map[string]string{
		"arithmetic":     `let s = 0; for (let i = 0; i < 1000; i++) s += i * i % 7; return s`,
		"primes":         `let c = 0; for (let n = 2; n < 1000; n++) { let p = true; for (let d = 2; d * d <= n; d++) if (n % d === 0) { p = false; break } if (p) c++ } return c`,
		"array elements": `const a = [3, 1, 2]; let s = 0; for (let i = 0; i < 1000; i++) { a[i % 3] = a[(i + 1) % 3] + 1; s += a[0] } return s`,
		"typed arrays":   `const a = new Float64Array(8); for (let i = 0; i < 1000; i++) a[i & 7] += i / 2; return a[3]`,
		"characters":     `const t = 'some text'; let h = 0; for (let i = 0; i < 1000; i++) h = (h * 31 + t.charCodeAt(i % t.length)) | 0; return h`,
		"Math":           `let s = 0; for (let i = 0; i < 1000; i++) s += Math.floor(Math.sqrt(i)) + Math.max(i, 5); return s`,
		"push":           `const a = []; for (let i = 0; i < 1000; i++) if (i % 3) a.push(i * 2); return a.length`,
		"while":          `let a = 1071, b = 462, n = 0; while (n < 1000) { n++; const r = a % b; a = b; b = r || 462 } return a`,
		"properties":     `const o = { a: 1 }; for (let i = 0; i < 1000; i++) o.a = (o.a + i) & 1023; return o.a`,
	} {
		t.Run(name, func(t *testing.T) {
			p := MustCompile("loop.js", "(function () { "+source+" })()", false)
			if _, err := New().RunProgram(p); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, ins := range p.code {
				f, ok := ins.(*newFunc)
				if !ok {
					continue
				}
				for _, ins := range f.prg.code {
					if e, ok := ins.(*fastEntry); ok && e.bound.Load() != nil && !e.bound.Load().region.off.Load() {
						found = true
					}
				}
			}
			if !found {
				t.Error("the loop still runs on the operand stack")
			}
		})
	}
}

func TestTranslatedLoopsStopWhenInterrupted(t *testing.T) {
	for name, source := range map[string]string{
		"endless":           `for (;;) {}`,
		"do-while":          `let i = 0; do { i++ } while (true)`,
		"nested":            `for (let n = 0; ; n++) for (let i = 0; i < 1e9; i++) n ^= i`,
		"with a catch":      `for (;;) { try { let i = 0; while (true) i++ } catch (e) {} }`,
		"with a finally":    `try { for (let i = 0; ; i++) i |= 0 } finally { globalThis.after = 1 }`,
		"calling functions": `const f = (x) => x + 1; let i = 0; while (true) i = f(i)`,
		"calling builtins":  `let i = 0; while (true) i = Math.max(i, 1)`,
	} {
		t.Run(name, func(t *testing.T) {
			r := New()
			time.AfterFunc(30*time.Millisecond, func() { r.Interrupt("enough") })
			begun := time.Now()
			_, err := r.RunScript("loop.js", "(function () { "+source+" })()")
			var interrupted *InterruptedError
			if !errors.As(err, &interrupted) || interrupted.Value() != "enough" {
				t.Fatalf("error = %v, want the interrupt", err)
			}
			if !strings.Contains(interrupted.String(), "loop.js:1") {
				t.Errorf("the interrupt does not say where: %s", interrupted.String())
			}
			if took := time.Since(begun); took > 5*time.Second {
				t.Errorf("stopped after %s", took)
			}
			r.ClearInterrupt()
			if v, err := r.RunString("let ok = 0; for (let i = 0; i < 100; i++) ok += i; ok"); err != nil || v.ToInteger() != 4950 {
				t.Errorf("after the interrupt: %v, %v", v, err)
			}
		})
	}
}

// Finding the loops takes one walk over the code, however many there are.
func TestManyLoopsCompileQuickly(t *testing.T) {
	flat := "const f = (x) => x; let n = 0;\n" + strings.Repeat("for (let i = 0; i < 1; i++) n += f(i);\n", 20000)
	deep := "const f = (x) => x; let n = 0;\n" + strings.Repeat("for (let i = 0; i < 1; i++) {", 300) + strings.Repeat("f(n);\n", 5000) + strings.Repeat("}", 300)
	for name, source := range map[string]string{"flat": flat, "deep": deep} {
		parsed, err := Parse("loops.js", source)
		if err != nil {
			t.Fatal(err)
		}
		begun := time.Now()
		p, err := CompileAST(parsed, false)
		if err != nil {
			t.Fatal(err)
		}
		compiled := time.Since(begun)
		for i, ins := range p.code {
			p.code[i] = fastUnwrap(ins)
		}
		begun = time.Now()
		p.installLoops()
		if took := time.Since(begun); took > compiled/2+50*time.Millisecond {
			t.Errorf("%s: finding the loops took %s of %s", name, took, compiled)
		}
	}
}

// A value a loop let go of can be collected while the loop still runs.
func TestTranslatedLoopsLetGoOfValues(t *testing.T) {
	for _, value := range []string{"0", "null"} {
		t.Run(value, func(t *testing.T) { testLoopLetsGo(t, value) })
	}
}

func testLoopLetsGo(t *testing.T, value string) {
	r := New()
	freed := make(chan struct{})
	r.Set("big", func() *Object {
		o := r.NewObject()
		runtime.AddCleanup(o, func(struct{}) { close(freed) }, struct{}{})
		return o
	})
	r.Set("done", func() bool {
		runtime.GC()
		select {
		case <-freed:
			return true
		case <-time.After(time.Millisecond):
			return false
		}
	})
	v, err := r.RunString(`(function (letGo) {
		let held = big(), n = 0;
		for (let i = 0; i < 100000; i++) {
			if (i === 50) held = letGo;
			n += i & 1;
			if (i > 5000 && i % 5000 === 0 && done()) return 'freed';
		}
		return 'held' + held;
	})(` + value + `)`)
	if err != nil || v.String() != "freed" {
		t.Errorf("got %v, %v", v, err)
	}
}

// One compiled program is run by many runtimes at once, and its loops are
// translated while others run them.
func TestTranslatedLoopsAreSharedBetweenRuntimes(t *testing.T) {
	for range 20 {
		p := MustCompile("loop.js", `(function (k) {
			const a = [1, 2, 3, 4]; let s = 0;
			for (let i = 0; i < 300; i++) { for (let j = 0; j < 4; j++) { a[j] = (a[j] * 3 + k) % 1009; s += a[j] } }
			return s;
		})`, false)
		want := make([]int64, 8)
		fastOff.Store(true)
		for k := range want {
			want[k] = callShared(t, p, k)
		}
		fastOff.Store(false)
		var all sync.WaitGroup
		for k := range want {
			all.Go(func() {
				if got := callShared(t, p, k); got != want[k] {
					t.Errorf("runtime %d got %d, want %d", k, got, want[k])
				}
			})
		}
		all.Wait()
	}
}

func callShared(t *testing.T, p *Program, k int) int64 {
	r := New()
	v, err := r.RunProgram(p)
	if err != nil {
		t.Error(err)
		return 0
	}
	call, _ := AssertFunction(v)
	v, err = call(nil, r.ToValue(k))
	if err != nil {
		t.Error(err)
		return 0
	}
	return v.ToInteger()
}
