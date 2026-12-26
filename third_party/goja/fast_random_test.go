package goja

import (
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A generator of random programs that spend their time in loops, to compare
// the translated loops with the interpreter. Every program ends: a loop counts
// its passes and a function calls none that comes before it.
type loopWriter struct {
	*rand.Rand
	out    strings.Builder
	indent int
	vars   []loopVar
	labels []string
	funcs  []string
	loops  int
	serial int
	budget int
	inFunc bool
	inTry  bool
}

type loopVar struct {
	name  string
	kind  int // see the constants
	fixed bool
}

const (
	loopNumber = iota
	loopText
	loopArray
	loopObject
	loopAny
)

func (w *loopWriter) line(format string, args ...any) {
	w.out.WriteString(strings.Repeat("  ", w.indent))
	fmt.Fprintf(&w.out, format, args...)
	w.out.WriteByte('\n')
}

func (w *loopWriter) pick(options ...string) string { return options[w.IntN(len(options))] }

func (w *loopWriter) name(prefix string) string {
	w.serial++
	return prefix + strconv.Itoa(w.serial)
}

func (w *loopWriter) variable(kind int, write bool) (string, bool) {
	var found []string
	for _, v := range w.vars {
		if (v.kind == kind || kind < 0) && !(write && v.fixed) {
			found = append(found, v.name)
		}
	}
	if len(found) == 0 {
		return "", false
	}
	return found[w.IntN(len(found))], true
}

func (w *loopWriter) constant() string {
	return w.pick("0", "1", "2", "3", "7", "-1", "-5", "10", "255", "256", "1000", "65535", "2147483647", "-2147483648", "4294967295",
		"9007199254740991", "-9007199254740991", "0.5", "1.5", "-0.25", "1e21", "NaN", "Infinity", "-Infinity", "-0", "3.0", "1e-7")
}

func (w *loopWriter) number(depth int) string {
	if depth <= 0 {
		if name, ok := w.variable(loopNumber, false); ok && w.IntN(3) > 0 {
			return name
		}
		return w.constant()
	}
	switch w.IntN(22) {
	case 0, 1, 2, 3, 4, 5:
		return "(" + w.number(depth-1) + " " + w.pick("+", "-", "*", "/", "%") + " " + w.number(depth-1) + ")"
	case 6, 7, 8:
		return "(" + w.number(depth-1) + " " + w.pick("&", "|", "^", "<<", ">>", ">>>") + " " + w.number(depth-1) + ")"
	case 9:
		return w.pick("-", "+", "~") + "(" + w.any(depth-1) + ")"
	case 10:
		return "Math." + w.pick("floor", "ceil", "trunc", "abs", "sqrt", "round") + "(" + w.number(depth-1) + ")"
	case 11:
		return "Math." + w.pick("min", "max", "imul") + "(" + w.number(depth-1) + ", " + w.number(depth-1) + ")"
	case 12:
		if name, ok := w.variable(loopArray, false); ok {
			return name + ".length"
		}
	case 13:
		if name, ok := w.variable(loopText, false); ok {
			return w.pick(name+".length", name+".charCodeAt("+w.number(0)+")")
		}
	case 14:
		if name, ok := w.variable(loopNumber, true); ok {
			return "(" + w.pick(name+"++", name+"--", "++"+name, "--"+name) + ")"
		}
	case 15:
		if name, ok := w.variable(loopNumber, true); ok {
			return "(" + name + " " + w.pick("=", "-=", "*=", "|=", ">>>=") + " " + w.number(depth-1) + ")"
		}
	case 16:
		return "(" + w.condition(depth-1) + " ? " + w.number(depth-1) + " : " + w.number(depth-1) + ")"
	case 17:
		if len(w.funcs) > 0 {
			return w.funcs[w.IntN(len(w.funcs))] + "(" + w.number(depth-1) + ", " + w.number(0) + ")"
		}
	case 18:
		if name, ok := w.variable(loopObject, false); ok {
			return w.pick(name+".a", name+".b", name+".count", "moody.value")
		}
	case 19:
		if name, ok := w.variable(loopArray, false); ok {
			return name + "[" + w.index(name) + "]"
		}
	case 20:
		return "(" + w.number(depth-1) + " " + w.pick("&&", "||", "??") + " " + w.number(depth-1) + ")"
	}
	return w.number(0)
}

func (w *loopWriter) index(array string) string {
	return w.pick("0", "1", "(("+w.number(0)+") & 7)", "("+w.number(1)+") % 5", array+".length - 1", w.number(0))
}

func (w *loopWriter) text(depth int) string {
	switch w.IntN(8) {
	case 0, 1:
		return w.pick(`""`, `"a"`, `"abc"`, `"12"`, `"é"`, `"x y"`, `"3.5"`)
	case 2:
		if depth > 0 {
			return "(" + w.text(depth-1) + " + " + w.any(depth-1) + ")"
		}
	case 3:
		if depth > 0 {
			return "`<${" + w.any(depth-1) + "}>`"
		}
	case 4:
		if name, ok := w.variable(loopText, false); ok {
			return name + "[" + w.number(0) + "]"
		}
	case 5:
		return "String(" + w.number(0) + ")"
	}
	if name, ok := w.variable(loopText, false); ok {
		return name
	}
	return `"t"`
}

func (w *loopWriter) any(depth int) string {
	switch w.IntN(12) {
	case 0:
		return w.pick("undefined", "null", "true", "false", "10n", "-3n")
	case 1, 2:
		return w.text(depth)
	case 3:
		return w.condition(depth)
	case 4:
		if name, ok := w.variable(-1, false); ok {
			return name
		}
	case 5:
		return "typeof " + w.number(0)
	case 6:
		return w.pick("special", "moody")
	}
	return w.number(depth)
}

func (w *loopWriter) condition(depth int) string {
	operator := w.pick("<", "<=", ">", ">=", "===", "!==", "==", "!=")
	switch w.IntN(9) {
	case 0:
		return "(" + w.any(depth-1) + " " + operator + " " + w.any(depth-1) + ")"
	case 1:
		if depth > 0 {
			return "(" + w.condition(depth-1) + " " + w.pick("&&", "||") + " " + w.condition(depth-1) + ")"
		}
	case 2:
		return "!" + w.condition(depth-1)
	case 3:
		return "(" + w.text(0) + " " + operator + " " + w.text(0) + ")"
	case 4:
		return "(" + w.any(0) + ")"
	}
	return "(" + w.number(depth-1) + " " + operator + " " + w.number(depth-1) + ")"
}

func (w *loopWriter) declare() {
	name := w.name("v")
	keyword := w.pick("let", "let", "var", "const")
	kind := w.IntN(5)
	value := ""
	switch kind {
	case loopNumber:
		value = w.number(1)
	case loopText:
		value = w.text(1)
	case loopArray:
		value = w.pick("[1, 2, 3]", "[]", "[0.5, 'x', null, 4]", "[1, , 3]", "Object.freeze([1, 2])", "new Array(6).fill(0)", "new Uint8Array(4)", "new Float64Array(3)", "[[1], [2]]")
	case loopObject:
		value = w.pick("{ a: 1, b: 2, count: 0 }", "{ a: 'x', get b() { log.push('get'); return 3; } }", "{ set count(v) { log.push(v); } }", "Object.freeze({ a: 1 })")
	default:
		value = w.any(1)
	}
	w.line("%s %s = %s;", keyword, name, value)
	w.vars = append(w.vars, loopVar{name, kind, keyword == "const"})
}

func (w *loopWriter) block(statements int) {
	held := len(w.vars)
	w.indent++
	for range 1 + w.IntN(statements) {
		w.statement()
	}
	w.indent--
	w.vars = w.vars[:held]
}

func (w *loopWriter) statement() {
	if w.budget--; w.budget < 0 {
		w.line("log.push(%s);", w.any(0))
		return
	}
	switch w.IntN(30) {
	case 0, 1, 2, 3:
		w.declare()
	case 4, 5, 6, 7, 8:
		if name, ok := w.variable(loopNumber, true); ok {
			w.line("%s %s %s;", name, w.pick("=", "+=", "-=", "*=", "%=", "&=", "<<=", "/="), w.number(2))
			w.line("if (typeof %s === 'string') %s = clip(%s);", name, name, name)
		}
	case 9:
		if name, ok := w.variable(loopText, true); ok {
			w.line("%s %s %s;", name, w.pick("=", "+="), w.text(1))
			w.line("if (%s.length > 200) %s = 's';", name, name)
		}
	case 10, 11, 12:
		if name, ok := w.variable(loopArray, false); ok {
			switch w.IntN(4) {
			case 0:
				w.line("if (%s.length < 50 && %s.push) %s.push(clip(%s));", name, name, name, w.any(1))
			case 1:
				w.line("%s[%s & 15] %s clip(%s);", name, w.number(1), w.pick("=", "*="), w.any(1))
			case 2:
				w.line("%s[%s & 15]%s;", name, w.number(0), w.pick("++", "--"))
			default:
				w.line("%s[%s] = clip(%s);", name, w.pick("0", "1", "'0'", "'k'", "1.0"), w.number(1))
			}
		}
	case 13:
		if name, ok := w.variable(loopObject, false); ok {
			field := name + "." + w.pick("a", "b", "count", "extra")
			w.line("%s %s clip(%s);", field, w.pick("=", "+=", "-="), w.any(1))
			w.line("if (typeof %s === 'string') %s = clip(%s);", field, field, field)
		}
	case 14, 15, 16:
		w.line("if (%s) {", w.condition(1))
		w.block(3)
		if w.IntN(2) == 0 {
			w.line("} else {")
			w.block(3)
		}
		w.line("}")
	case 17, 18, 19, 20, 21:
		w.loop()
	case 22:
		if len(w.labels) > 0 {
			label := w.labels[w.IntN(len(w.labels))]
			w.line("if (%s) %s;", w.condition(0), w.pick("break", "continue", "break "+label, "continue "+label))
		}
	case 23:
		w.line("try {")
		w.block(4)
		catches := w.IntN(3) > 0
		if catches {
			w.line("} catch (e) {")
			w.line("  log.push('caught ' + (e && e.name) + ' ' + (e && e.message));")
			w.block(2)
		}
		if !catches || w.IntN(3) == 0 {
			w.line("} finally {")
			w.block(2)
		}
		w.line("}")
	case 24:
		w.line("if (%s) throw %s;", w.condition(0), w.pick("new Error('thrown')", w.any(0)))
	case 25:
		if name, ok := w.variable(loopNumber, true); ok {
			w.line("[1, 2, 3].forEach((x) => { %s += x; });", name)
		}
	case 26:
		if name, ok := w.variable(-1, false); ok {
			w.line("later.push(() => %s);", name)
		}
	case 27:
		w.line("switch (%s) {", w.number(1))
		for range 1 + w.IntN(3) {
			w.line("case %s:", w.pick(w.constant(), w.constant(), "same(...["+w.constant()+"])"))
			w.block(2)
			if w.IntN(2) == 0 {
				w.line("  break;")
			}
		}
		w.line("default:")
		w.block(2)
		w.line("}")
	case 28:
		w.line("log.push(%s);", w.any(2))
	case 29:
		if w.inFunc && w.IntN(3) == 0 {
			w.line("if (%s) return %s;", w.condition(0), w.any(1))
		}
	}
}

func (w *loopWriter) loop() {
	if w.loops >= 3 {
		return
	}
	w.loops++
	label := w.name("loop")
	counter := w.name("i")
	held := len(w.vars)
	passes := w.pick("3", "9", "40", "70")
	if w.loops > 1 {
		passes = w.pick("2", "5", "12", "30")
	}
	// Every loop burns the fuel that bounds the program, each in one of these
	// ways, because the exit it adds decides how the loop is laid out.
	guard, last, more := "if (--fuel < 0) break "+label+";", "", ""
	switch w.IntN(5) {
	case 0:
		guard, last = "", guard
	case 1, 2:
		guard, more = "", " && --fuel > 0"
	}
	w.labels = append(w.labels, label)
	w.line("%s:", label)
	closing := "}"
	switch w.IntN(8) {
	case 7:
		w.line("for (const %s of %s(%s)) {", counter, w.pick("breaks", "yields"), passes)
		w.vars = append(w.vars, loopVar{counter, loopNumber, true})
	case 0, 1, 2:
		keyword := w.pick("let", "let", "var")
		step := w.pick(counter+"++", "++"+counter, counter+" += 1", counter+" += 2")
		w.line("for (%s %s = 0; %s < %s%s; %s) {", keyword, counter, counter, passes, more, step)
		w.vars = append(w.vars, loopVar{counter, loopNumber, true})
	case 3:
		w.line("for (let %s = %s, n%s = 0; n%s < %s%s; n%s++) {", counter, w.number(1), counter, counter, passes, more, counter)
		w.vars = append(w.vars, loopVar{counter, loopNumber, false})
	case 4:
		w.line("for (const %s of [1, 2.5, 'x', %s]) {", counter, w.any(0))
		w.vars = append(w.vars, loopVar{counter, loopNumber, true})
	case 5:
		w.line("for (const %s in { a: 1, b: 2, c: 3 }) {", counter)
		w.vars = append(w.vars, loopVar{counter, loopText, true})
	default:
		w.line("do {")
		if last != "" {
			guard, last = last, "" // a continue would pass it by
		}
		closing = "} while ((" + w.condition(1) + ")" + more + ");"
	}
	if guard != "" {
		w.line("  %s", guard)
	}
	w.block(5)
	if last != "" {
		w.line("  %s", last)
	}
	w.line("%s", closing)
	w.vars = w.vars[:held]
	w.labels = w.labels[:len(w.labels)-1]
	w.loops--
}

func writeLoops(seed uint64) string {
	w := &loopWriter{Rand: rand.New(rand.NewPCG(seed, 14)), budget: 60}
	if w.IntN(4) == 0 {
		w.line("'use strict';")
	}
	w.line("const log = [], later = []; let fuel = 3000;")
	w.line("const special = { valueOf() { log.push('valueOf'); return 4; }, toString() { return 'S'; } };")
	w.line("let calls = 0, mood = true; const moody = { get value() { if (++calls %% 37 === 0 && mood) throw new Error('get ' + calls); return calls %% 5; }, valueOf() { if (++calls %% 41 === 0 && mood) throw new TypeError('valueOf ' + calls); return calls %% 9 - 4; } };")
	w.line("const breaks = (n) => ({ [Symbol.iterator]() { let i = 0; return { next() { if (i >= n && n %% 2 === 0) throw new Error('next ' + i); return { value: i, done: i++ >= n }; }, return() { log.push('closed'); return {}; } }; } });")
	w.line("function* yields(n) { try { for (let i = 0; i < n; i++) yield i; if (n === 12) throw new Error('yields'); } finally { log.push('end'); } }")
	w.line("const same = (v) => v;")
	w.line("const clip = (v) => typeof v === 'string' && v.length > 200 ? 's' : Array.isArray(v) && String(v).length > 200 ? [7] : v;")
	outer := w.vars
	for range w.IntN(3) {
		name := w.name("f")
		held := w.vars
		w.vars = append(append([]loopVar(nil), outer...), loopVar{"p", loopNumber, false}, loopVar{"q", loopNumber, false})
		if w.IntN(3) == 0 {
			w.line("const %s = (p, q) => {", name)
		} else {
			w.line("function %s(p, q) {", name)
		}
		w.inFunc = true
		w.budget += 15
		w.block(6)
		if w.IntN(4) == 0 {
			w.line("  if (fuel < 0) return %s;", "p")
		}
		w.line("  return %s;", w.pick("p", "q", "p + q"))
		w.line("}")
		w.inFunc = false
		w.vars = held
		w.funcs = append(w.funcs, name)
	}
	w.line("let n0 = 0, n1 = 1.5, s0 = 'text', a0 = [1, 2, 3, 4], o0 = { a: 1, b: 2, count: 0 };")
	w.vars = append(w.vars, loopVar{"n0", loopNumber, false}, loopVar{"n1", loopNumber, false}, loopVar{"s0", loopText, false},
		loopVar{"a0", loopArray, false}, loopVar{"o0", loopObject, false})
	w.line("let end = 'ended';")
	w.line("try {")
	for range 6 {
		w.statement()
	}
	w.loop()
	w.line("} catch (e) { end = 'threw ' + (e && e.name) + ' ' + (e && e.message); }")
	w.line("mood = false;")
	w.line("const show = (v) => typeof v === 'bigint' ? v + 'n' : Object.is(v, -0) ? '-0' : typeof v === 'object' && v !== null ? Object.keys(v).slice(0, 60).map((k) => k + '=' + String(v[k])).join() : typeof v + ' ' + String(v);")
	w.line("return [end, fuel, show(n0), show(n1), show(s0), show(a0), show(o0), log.slice(0, 400).map(show).join('|'), log.length, later.slice(0, 40).map((f) => { try { return show(f()); } catch (e) { return e.name; } }).join('|')].join('\\n');")
	return w.out.String()
}

// runLoops runs a program for at most the time given.
func runLoops(source string, limit time.Duration) (out string, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("panic: %v", x)
		}
	}()
	program, err := Compile("loops.js", "(function () {\n"+source+"\n})()", false)
	if err != nil {
		return "", err
	}
	r := New()
	timer := time.AfterFunc(limit, func() { r.Interrupt("too long") })
	defer timer.Stop()
	v, err := r.RunProgram(program)
	if err != nil {
		return "", err
	}
	return v.String(), nil
}

// around is the part of a text where it begins to differ from another.
func around(text, other string) string {
	at := 0
	for at < len(text) && at < len(other) && text[at] == other[at] {
		at++
	}
	return fmt.Sprintf("at %d: ...%s", at, text[max(0, at-120):min(len(text), at+120)])
}

// TestTranslatedLoopsAtRandom runs random programs with every loop translated
// at its first pass and with none, and they have to agree on every variable,
// every logged value and every error. FAST_SEEDS=from-to runs others.
func TestTranslatedLoopsAtRandom(t *testing.T) {
	from, to := uint64(1), uint64(1500)
	if testing.Short() {
		to = 200
	}
	if seeds := os.Getenv("FAST_SEEDS"); seeds != "" {
		if _, err := fmt.Sscanf(seeds, "%d-%d", &from, &to); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { fastOff.Store(false); fastEager.Store(false) }()
	failures := 0
	for seed := from; seed <= to; seed++ {
		source := writeLoops(seed)
		fastOff.Store(true)
		want, wantErr := runLoops(source, 2*time.Second)
		fastOff.Store(false)
		if _, long := wantErr.(*InterruptedError); long {
			continue
		}
		if wantErr != nil {
			// The programs are valid and catch what they throw.
			t.Errorf("seed %d, interpreted: %v", seed, wantErr)
			if failures++; failures >= 3 {
				t.FailNow()
			}
			continue
		}
		for _, eager := range []bool{true, false} {
			fastEager.Store(eager)
			got, gotErr := runLoops(source, 20*time.Second)
			if got != want || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
				failures++
				if dir := os.Getenv("FAST_SOURCE"); dir != "" {
					_ = os.WriteFile(fmt.Sprintf("%s/seed-%d.js", dir, seed), []byte(source), 0o600)
				}
				t.Errorf("seed %d, eager %v: interpreted (%v)\n%s\ntranslated (%v)\n%s", seed, eager, wantErr, around(want, got), gotErr, around(got, want))
				break
			}
		}
		if failures >= 3 {
			t.FailNow()
		}
	}
}
