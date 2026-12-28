package goja

import (
	"strings"
	"testing"
)

// jsonByTheBook is JSON.stringify as ECMA-262 writes it down, step by step, and a
// maker of odd values. Everything a value or a replacer is asked goes into a log.
const jsonByTheBook = `
'use strict';
const byTheBook = (value, replacer, space) => {
	let list, call; const open = [];
	if (typeof replacer === 'function') call = replacer;
	else if (Array.isArray(replacer)) {
		list = [];
		for (let i = 0; i < replacer.length; i++) {
			const v = replacer[i]; let item;
			if (typeof v === 'string') item = v;
			else if (typeof v === 'number' || v instanceof Number || v instanceof String) item = String(v);
			if (item !== undefined && !list.includes(item)) list.push(item);
		}
	}
	if (space instanceof Number) space = Number(space); else if (space instanceof String) space = String(space);
	const gap = typeof space === 'number' ? ' '.repeat(Math.max(0, Math.min(10, Math.trunc(space)))) : typeof space === 'string' ? space.slice(0, 10) : '';
	let indent = '';
	const quote = (text) => {
		let out = '"';
		for (const c of text) {
			const n = c.codePointAt(0), short = { 8: '\\b', 9: '\\t', 10: '\\n', 12: '\\f', 13: '\\r', 34: '\\"', 92: '\\\\' }[n];
			if (short) out += short;
			else if (n < 32 || n >= 0xd800 && n <= 0xdfff) out += '\\u' + n.toString(16).padStart(4, '0');
			else out += c;
		}
		return out + '"';
	};
	const wrap = (parts, a, b, before) => {
		if (!parts.length) return a + b;
		return gap === '' ? a + parts.join(',') + b : a + '\n' + indent + parts.join(',\n' + indent) + '\n' + before + b;
	};
	const write = (key, holder) => {
		let v = holder[key];
		if (typeof v === 'object' && v !== null || typeof v === 'function' || typeof v === 'bigint') {
			const toJSON = v.toJSON;
			if (typeof toJSON === 'function') v = Reflect.apply(toJSON, v, [key]);
		}
		if (call) v = Reflect.apply(call, holder, [key, v]);
		if (v instanceof Number) v = Number(v); else if (v instanceof String) v = String(v); else if (v instanceof Boolean || v instanceof BigInt) v = v.valueOf();
		if (v === null) return 'null';
		if (v === true) return 'true';
		if (v === false) return 'false';
		if (typeof v === 'string') return quote(v);
		if (typeof v === 'number') return isFinite(v) ? String(v) : 'null';
		if (typeof v === 'bigint') throw new TypeError('a BigInt');
		if (typeof v !== 'object') return undefined;
		if (JSON.isRawJSON(v)) return v.rawJSON;
		if (open.includes(v)) throw new TypeError('a circle');
		open.push(v);
		const before = indent, parts = [], array = Array.isArray(v);
		indent += gap;
		if (array) {
			const n = v.length;
			for (let i = 0; i < n; i++) { const part = write(String(i), v); parts.push(part === undefined ? 'null' : part); }
		} else {
			for (const name of list || Object.keys(v)) { const part = write(name, v); if (part !== undefined) parts.push(quote(name) + (gap === '' ? ':' : ': ') + part); }
		}
		const out = array ? wrap(parts, '[', ']', before) : wrap(parts, '{', '}', before);
		open.pop(); indent = before;
		return out;
	};
	return write('', { '': value });
};

let seed, log, objects;
const random = (n) => { seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0; return Math.floor(seed / 4294967296 * n); };
const pick = (...values) => values[random(values.length)];
const names = ['a', 'b', 'id', 'name', '10', '2', '', 'é', 'say "hi"', 'x\n', '__proto__', 'toString', '😀', '\ud83d', 'length', '01'];
const text = () => pick('', 'plain', 'a "quote"', 'back\\slash', 'tab\tline\nfeed\r\b\f\u0000\u001f\u007f', 'Zoë', '日本 😀', '\ud83d', 'x\ude00y', '\u2028', '</script>');
const number = () => pick(0, -0, 1, -1, 255, -257, 1.5, 1e21, 1e-7, 123456789012, 9007199254740991, NaN, Infinity, -Infinity, 0.1 + 0.2);
const set = (o, name, value) => Object.defineProperty(o, name, { value, writable: true, enumerable: true, configurable: true });
const disturb = (o, name) => {
	const other = pick(...names);
	switch (random(5)) {
	case 0: delete o[other]; break;
	case 1: set(o, other, 'new'); break;
	case 2: if (Array.isArray(o)) o.length = random(3); break;
	case 3: Object.defineProperty(o, other, { value: 'hidden', enumerable: false, configurable: true, writable: true }); break;
	default: if (objects.length) set(pick(...objects), other, name);
	}
};
const make = (depth) => {
	const kind = random(depth > 0 ? 22 : 10);
	switch (kind) {
	case 0: case 1: return text();
	case 2: case 3: return number();
	case 4: return pick(true, false, null);
	case 5: return pick(undefined, Symbol('s'), () => 1, null);
	case 6: return pick(new Number(5), new String('boxed "s"'), new Boolean(false), new Date(0), /x/g, new Map([[1, 2]]), Object(7n));
	case 7: return random(12) ? 7 : 7n;
	case 8: return pick([], {}, Object.create(null), new Uint8Array([1, 2]), JSON.rawJSON('1e1000'), JSON.rawJSON('"é"'));
	case 9: return objects.length && !random(6) ? pick(...objects) : 'leaf';
	case 10: case 11: case 12: {
		const a = Array.from({ length: random(5) }, () => make(depth - 1));
		if (!random(4)) delete a[random(a.length)];
		if (!random(6)) a[a.length + 2] = 'far';
		if (!random(6)) set(a, 'extra', 1);
		if (!random(8)) Object.defineProperty(a, random(3), { get() { log.push('get item'); return make(0); }, enumerable: true, configurable: true });
		objects.push(a); return a;
	}
	case 13: return new Proxy(make(0) instanceof Object ? { p: 1 } : [1, { q: 2 }], { get(t, k, r) { log.push('proxy ' + typeof k + String(k)); return Reflect.get(t, k, r); }, ownKeys(t) { log.push('keys'); return Reflect.ownKeys(t); } });
	case 14: { class Row { constructor() { this.a = 1; } get b() { return 2; } toJSON(key) { log.push('row ' + typeof key + key); return { ...this, key }; } } return new Row(); }
	case 15: { const o = Object.create({ inherited: 1, toJSON: random(2) ? undefined : function (key) { log.push('up ' + key); return this; } }); set(o, 'own', make(depth - 1)); return o; }
	default: {
		const o = random(8) ? {} : Object.create(null);
		for (let i = random(12); i > 0; i--) set(o, random(5) ? pick(...names) : 'n' + i, make(depth - 1));
		const name = pick(...names);
		switch (random(9)) {
		case 0: Object.defineProperty(o, name, { get() { log.push('get ' + name); disturb(o, name); return make(0); }, enumerable: true, configurable: true }); break;
		case 1: set(o, 'toJSON', function (key) { log.push('toJSON ' + typeof key + key); disturb(this, key); return random(2) ? this : make(1); }); break;
		case 2: Object.defineProperty(o, name, { value: 1, enumerable: false, configurable: true }); break;
		case 3: delete o[name]; break;
		case 4: Object.freeze(o); break;
		}
		objects.push(o); return o;
	}
	}
};
const replacer = () => {
	switch (random(6)) {
	case 0: return function (key, value) { log.push('replace ' + typeof key + key + Array.isArray(this)); return random(9) ? value : pick(undefined, 1, 'other', { a: [1] }); };
	case 1: return ['a', 'id', 'a', 10, new Number(2), new String('name'), true, null, 'é'];
	default: return pick(undefined, null, 1, {});
	}
};
const run = (write, start) => {
	seed = start; log = []; objects = [];
	const value = make(4), by = replacer(), space = random(3) ? undefined : pick(0, 1, 2, 20, -1, '\t', 'é', 'more than ten', new Number(3), new String('--'), true);
	let out;
	try { out = String(write(value, by, space)); } catch (error) { out = 'throws ' + error.name; }
	return out + '\n' + log.join('|');
};
`

func TestJSONIsWrittenByTheBook(t *testing.T) {
	r := New()
	if _, err := r.RunString(jsonByTheBook + `
		globalThis.differs = (from, to) => {
			let threw = 0, logged = 0;
			for (let i = from; i < to; i++) {
				const got = run(JSON.stringify, i * 7919), want = run(byTheBook, i * 7919);
				if (got !== want) return 'seed ' + i + '\n got ' + got + '\nwant ' + want;
				threw += got.startsWith('throws'); logged += !got.endsWith('\n');
			}
			return threw > (to - from) / 100 && logged > (to - from) / 20 ? '' : 'too few odd ones: ' + threw + ', ' + logged;
		};`); err != nil {
		t.Fatal(err)
	}
	differs, _ := AssertFunction(r.Get("differs"))
	got, err := differs(_undefined, r.ToValue(0), r.ToValue(3_000))
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "" {
		t.Fatal(got)
	}
}

func TestDeepJSONIsWritten(t *testing.T) {
	const depth = 20_000
	got, err := New().RunString(`let v = 1; for (let i = 0; i < 20000; i++) v = i % 2 ? [v] : { a: v }; JSON.stringify(v)`)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat(`[{"a":`, depth/2) + "1" + strings.Repeat("}]", depth/2); got.String() != want {
		t.Fatalf("%.80s", got)
	}
}
