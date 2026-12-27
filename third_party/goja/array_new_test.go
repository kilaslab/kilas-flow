package goja

import (
	"runtime"
	"testing"
)

// What a new element of an array does where something other than the array has a say, in
// the interpreter and in a loop that is translated.
func TestNewElementsAskThePrototypes(t *testing.T) {
	for name, src := range map[string]string{
		"a setter on Array.prototype": `
			const seen = [];
			Object.defineProperty(Array.prototype, 3, {set(v) { seen.push(v) }, get() { return 'theirs' }, configurable: true});
			try {
				const a = [], b = [], c = new Array(5);
				for (let i = 0; i < 5; i++) { a[i] = i; c[i] = 10 + i }
				for (let i = 0; i < 3; i++) b.push(i);
				b.push('pushed');
				same([0, 1, 2, 'theirs', 4], Array.from({length: 5}, (_, i) => a[i]));
				same([3, 13, 'pushed'], seen);
				same([false, 5, 4, false], [a.hasOwnProperty(3), a.length, b.length, c.hasOwnProperty(3)]);
				same([1, 2, 3, 4], [1, 2, 3, 4, 5].slice(0, 4));
				same([1, 2, 3, 4], Array.from([1, 2, 3, 4], x => x));
				same([1, 2, 3, 4], [1, 2].concat([3, 4]));
			} finally { delete Array.prototype[3] }
			const after = []; for (let i = 0; i < 5; i++) after[i] = i;
			same([0, 1, 2, 3, 4], after);`,
		"a setter on Object.prototype": `
			const seen = [];
			Object.defineProperty(Object.prototype, '2', {set(v) { seen.push(v) }, configurable: true});
			try {
				const a = [];
				for (let i = 0; i < 4; i++) a[i] = i;
				same([[2], 4, false], [seen, a.length, a.hasOwnProperty(2)]);
			} finally { delete Object.prototype[2] }`,
		"a value on a prototype": `
			Array.prototype[1] = 'p'; Object.prototype[2] = 'q';
			try {
				const a = [];
				for (let i = 0; i < 4; i++) a[i] = i;
				same([0, 1, 2, 3], a);
				same([undefined, 'p', 'q'], [new Array(3)[0], new Array(3)[1], new Array(3)[2]]);
			} finally { delete Array.prototype[1]; delete Object.prototype[2]; Array.prototype.length = 0 }`,
		"what is read-only on a prototype": `
			'use strict';
			Object.defineProperty(Array.prototype, 1, {value: 'fixed', writable: false, configurable: true});
			try {
				const a = [];
				throws(TypeError, () => { for (let i = 0; i < 4; i++) a[i] = i });
				same([0], Array.from({length: a.length}, (_, i) => a[i]));
				throws(TypeError, () => [0].push(1));
			} finally { delete Array.prototype[1] }`,
		"a class of its own": `
			class List extends Array { set 1(v) { this.taken = v } }
			const a = new List();
			for (let i = 0; i < 3; i++) a[i] = i;
			same([1, false, 3, true], [a.taken, a.hasOwnProperty(1), a.length, a.slice(0, 1) instanceof List]);`,
		"another prototype or none": `
			const a = [], b = [];
			Object.setPrototypeOf(a, {set 1(v) { this.taken = v }});
			Object.setPrototypeOf(b, null);
			for (let i = 0; i < 3; i++) { a[i] = i; b[i] = i }
			same([1, 3, 3, 1], [a.taken, a.length, b.length, b[1]]);`,
		"a prototype that is a proxy": `
			const seen = [], a = [];
			Object.setPrototypeOf(a, new Proxy(Array.prototype, {set(target, key, value, receiver) { seen.push(key); return Reflect.set(target, key, value, receiver) }}));
			for (let i = 0; i < 3; i++) a[i] = i;
			same([['0', '1', '2'], 3], [seen, a.length]);`,
		"Object.prototype's own names": `
			Object.prototype.extra = 1; Array.prototype.more = 2;
			try { const a = []; for (let i = 0; i < 3; i++) a[i] = i; same([0, 1, 2], a) } finally { delete Object.prototype.extra; delete Array.prototype.more }`,
	} {
		runArrayTest(t, name, src)
	}
}

func TestNewElementsAskTheArray(t *testing.T) {
	for name, src := range map[string]string{
		"frozen, sealed and not extensible": `
			for (const close of [Object.freeze, Object.seal, Object.preventExtensions]) {
				const a = close([1, 2]);
				for (let i = 0; i < 4; i++) a[i] = i;
				same(2, a.length);
				throws(TypeError, () => a.push(1));
				(() => { 'use strict'; throws(TypeError, () => { for (let i = 0; i < 4; i++) a[i] = i }) })();
			}`,
		"a length that cannot be written": `
			const a = [1, 2, , 4];
			Object.defineProperty(a, 'length', {writable: false});
			for (let i = 0; i < 6; i++) a[i] = i;
			same([[0, 1, 2, 3], 4], [a, a.length]);
			(() => { 'use strict'; throws(TypeError, () => { for (let i = 0; i < 6; i++) a[i] = i }) })();`,
		"holes": `
			const a = new Array(6);
			for (let i = 1; i < 6; i += 2) a[i] = i;
			same([['1', '3', '5'], 6, 3], [Object.keys(a), a.length, a.filter(() => true).length]);
			for (let i = 0; i < 6; i++) a[i] = -i;
			same([0, -1, -2, -3, -4, -5].map(x => x + 0), a.map(x => x + 0));
			delete a[2]; for (let i = 2; i < 3; i++) a[i] = 'again';
			same('again', a[2]);
			const b = []; for (let i = 4; i >= 0; i--) b[i] = i;
			same([0, 1, 2, 3, 4], b);
			same([true, false, true], [0 in [1, , 3].slice(), 1 in [1, , 3].slice(), 2 in [1, , 3].slice()]);
			same([4, false], [[1, , 3].concat([, 5]).length + -1, 3 in [1, , 3].concat([, 5])]);`,
		"a gap that makes it sparse": `
			const a = [];
			for (let i = 0; i < 3; i++) a[i * 1000000] = i;
			same([2000001, ['0', '1000000', '2000000']], [a.length, Object.keys(a)]);
			for (let i = 0; i < 3000; i++) a[i] = i;
			same([2000001, 2999, 1], [a.length, a[2999], a[1000000]]);
			const b = new Array(100000);
			for (let i = 99990; i < 100000; i++) b[i] = i;
			for (let i = 0; i < 99990; i++) b[i] = i;
			same([100000, 4999950000], [b.length, b.reduce((x, y) => x + y)]);`,
		"what is no index": `
			const a = [];
			for (const key of [-1, 1.5, 4294967295, 4294967296, '01', NaN]) a[key] = key;
			for (let i = 4294967295; i < 4294967297; i++) a[i] = i;
			same([0, 6], [a.length, Object.keys(a).length]);
			for (let i = 4294967293; i < 4294967295; i++) a[i] = i;
			same(4294967295, a.length);`,
		"an element that is defined": `
			const a = [], seen = [];
			Object.defineProperty(a, 0, {get() { return 'g' }, set(v) { seen.push(v) }});
			Object.defineProperty(a, 1, {value: 'v', writable: false});
			for (let i = 0; i < 3; i++) a[i] = i;
			same([['g', 'v', 2], [0]], [a, seen]);
			same(['g', 'v', 2, 'g', 'v', 2], a.concat(a));`,
		"attributes of a new one": `
			for (const a of [Array.from({length: 2}, () => 1), [1, 2, 3].slice(1), [1].concat(2), (() => { const a = []; for (let i = 0; i < 2; i++) a[i] = i; return a })()])
				same({writable: true, enumerable: true, configurable: true}, (({writable, enumerable, configurable}) => ({writable, enumerable, configurable}))(Object.getOwnPropertyDescriptor(a, 1)));`,
		"a species that hands out a full or closed array": `
			const a = [1, 2, 3], full = [9, 9], closed = Object.freeze([]);
			a.constructor = {[Symbol.species]: function() { return full }};
			same([[1, 2], true], [a.slice(0, 2), a.slice(0, 2) === full]);
			a.constructor = {[Symbol.species]: function() { return closed }};
			throws(TypeError, () => a.slice(0, 2));`,
		"growing": `
			const a = [], b = [];
			for (let i = 0; i < 200000; i++) { a[i] = i; b.push(i) }
			let wrong = 0;
			for (let i = 0; i < 200000; i++) if (a[i] !== i || b[i] !== i) wrong++;
			a.length = 5; for (let i = 5; i < 10; i++) a[i] = 'new';
			same([0, 200000, [0, 1, 2, 3, 4, 'new', 'new', 'new', 'new', 'new']], [wrong, b.length, a]);`,
	} {
		runArrayTest(t, name, src)
	}
}

func runArrayTest(t *testing.T, name, src string) {
	t.Helper()
	const helpers = `
		function same(want, got) { if (JSON.stringify(want) !== JSON.stringify(got)) throw new Error('got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)) }
		function throws(kind, run) { try { run() } catch (e) { if (e instanceof kind) return; throw e } throw new Error('nothing was thrown') }`
	if _, err := New().RunString(helpers + "\n;(function() {" + src + "\n})()"); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

// An array that is filled one by one is copied about once in all, and an element costs
// nothing but its place.
func TestFillingAnArrayTakesLittleMemory(t *testing.T) {
	for name, src := range map[string]string{
		"by index":    `(function() { const a = []; for (let i = 0; i < 200000; i++) a[i] = true; return a.length })()`,
		"into holes":  `(function() { const a = new Array(200000); for (let i = 0; i < 200000; i++) a[i] = true; return a.length })()`,
		"with push":   `(function() { const a = []; for (let i = 0; i < 200000; i++) a.push(true); return a.length })()`,
		"with fill":   `new Array(200000).fill(true).length`,
		"with slice":  `(function() { const a = new Array(200000).fill(true); return a.slice(0, 100000).length * 2 })()`,
		"with concat": `(function() { const a = new Array(100000).fill(true); return a.concat(a).length })()`,
	} {
		program := MustCompile(name, src, false)
		vm := New()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		length, err := vm.RunProgram(program)
		runtime.ReadMemStats(&after)
		if err != nil || length.ToInteger() != 200000 {
			t.Fatalf("%s: %v, %v", name, length, err)
		}
		const elements = 200000 * 16
		if bytes, count := after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs; bytes > 8*elements || count > 250_000 {
			t.Errorf("%s took %d KB in %d pieces for %d KB of elements", name, bytes>>10, count, elements>>10)
		}
	}
}
