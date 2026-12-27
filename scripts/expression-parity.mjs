// Makes up expressions, asks Node for the answer, and writes both down for
// TestExpressionsAnswerAsNodeDoes (internal/expression/node_parity_test.go).
//
//   node scripts/expression-parity.mjs > internal/expression/testdata/node.jsonl
//   CGO_ENABLED=0 go test ./internal/expression -run AnswerAsNode -mark-refused
//
// The second line marks the ones that expressions here refuse on purpose. With a
// factor and a seed it makes more, and others: `… 50 7` is some 100,000.
import crypto from 'node:crypto';
import { execFileSync } from 'node:child_process';

const factor = Number(process.argv[2] || 1);
let seed = Number(process.argv[3] || 1);
const group = process.argv[4];

if (!group) {
	// A time zone is set once for a process, so each group is one of its own.
	for (const [name, zone] of [['regex', 'UTC'], ['syntax', 'UTC'], ['locale', 'America/New_York'], ['date', 'UTC'], ['date', 'Europe/Berlin'], ['date', 'Asia/Jakarta']]) {
		process.stdout.write(execFileSync(process.execPath, [process.argv[1], factor, seed, name], { env: { ...process.env, TZ: zone, LANG: 'C' }, maxBuffer: 1 << 30 }));
	}
	process.exit();
}

const rnd = () => {
	seed = (seed + 0x6d2b79f5) | 0;
	let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
	t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
	return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const int = (n) => Math.floor(rnd() * n);
const pick = (a) => a[int(a.length)];
const q = (s) => JSON.stringify(s);

const NOW = 1709630430123;
const RealDate = Date;
class FixedDate extends RealDate {
	constructor(...a) {
		if (a.length === 0) super(NOW);
		else super(...a);
	}
	static now() {
		return NOW;
	}
}

/** Writes one case, unless Node has no answer or none that JSON can hold. */
function run(e, j = {}, extra = {}) {
	const item = Object.fromEntries(Object.entries(j).filter(([key]) => e.includes(`$json.${key}`)));
	try {
		const names = Object.keys(extra);
		const v = new Function('$json', 'Date', ...names, 'return (' + e.replace(/;\s*$/, '') + '\n)')(structuredClone(item), FixedDate, ...names.map((n) => extra[n]));
		if (typeof v === 'function' || v instanceof RegExp || (v && typeof v === 'object' && typeof v[Symbol.iterator] === 'function' && !Array.isArray(v))) return;
		process.stdout.write(JSON.stringify({ e, j: item, z: process.env.TZ, r: JSON.parse(JSON.stringify(v) ?? 'null') }) + '\n');
	} catch {
		// Node refuses it.
	}
}

if (group === 'regex') {
	const N = 900 * factor;
	const lits = ['a', 'b', 'c', '1', '2', ' ', '-', '_', ',', ':', 'x', 'A', 'é', 'ß', 'К', 'к', '\\n', '\\t', '\\.', '\\/', '\\*', '\\-', '"', "'", '\\u0041', '\\x62', '{', '}', '😀', '\\$', '\\(', '&', '<', '>', '=', '\\{', '@', 'ſ', 'K'];
	const classes = ['\\d', '\\w', '\\s', '\\D', '\\W', '\\S', '.', '[abc]', '[^abc]', '[a-z]', '[A-Z0-9]', '[^\\w\\s]', '[^\\s]', '[\\s\\S]', '[^]', '[-a]', '[a\\]]', '["\\\']', '[/]', '[^a-z]', '[\\w-]', '[😀a]', '[é-ü]', '[\\u00c0-\\u024f]', '[^\\n]', '[{}]', '[\\D]', '[\\W_]', '[а-я]'];
	const uclasses = ['\\p{L}', '\\p{N}', '[^\\p{L}\\p{N}\\s]', '[\\p{L}-]', '\\p{P}', '\\u{1F600}', '[\\u{1F600}-\\u{1F64F}]', '\\p{Lu}', '\\P{L}'];
	let groups;
	function atom(d, u) {
		const r = rnd();
		if (r < 0.45) return pick(lits);
		if (r < 0.75) return u && rnd() < 0.4 ? pick(uclasses) : pick(classes);
		if (r < 0.80) return pick(['^', '$', '\\b', '\\B']);
		if (d <= 0) return pick(lits);
		if (r < 0.90) { groups++; const n = rnd() < 0.2 ? `?<n${groups}>` : ''; return `(${n}${alt(d - 1, u)})`; }
		if (r < 0.985) return `(?:${alt(d - 1, u)})`;
		return pick(['(?=a)', '(?!a)', '(?<=a)', '\\1']);
	}
	function quant(a) {
		if (/^(\^|\$|\\b|\\B|\(\?[=!<])/.test(a)) return a;
		const r = rnd();
		if (r < 0.6) return a;
		return a + pick(['*', '+', '?', '{2}', '{1,2}', '{2,}', '*?', '+?', '??', '{0,2}?', '{0}']);
	}
	function seq(d, u) { let s = ''; for (let i = 0, n = 1 + int(3); i < n; i++) s += quant(atom(d, u)); return s; }
	function alt(d, u) { let s = seq(d, u); while (rnd() < 0.2) s += '|' + (rnd() < 0.1 ? '' : seq(d, u)); return s; }
	const words = ['a', 'b', 'c', 'abc', 'ab', 'aa', '1', '12', '2024-03-05', ' ', '  ', '\n', '\r\n', '-', '_', 'A', 'B', 'ABC', 'x', 'é', 'É', 'ß', 'ü', 'к', 'К', '😀', '👍🏽', '"', "'", '{', '}', '}}', '/', '*', '.', 'foo@bar.com', '<b>', '</b>', ',', ':', '$', 'ſ', 'K', '\u2028', '\ufeff', 's', 'k', '\t', '&'];
	function subject() { let s = ''; const plain = rnd() < 0.6; for (let i = 0, n = int(9); i < n; i++) s += plain ? words[int(29)] : pick(words); return s; }
	const reps = ["''", "'-'", "'[$&]'", "'$1'", "'<$2$1>'", "'$$'", "'$`|$\\''", "'$01$10$0'", "'$<n1>'", "m => m.toUpperCase()", "(m, a) => '[' + a + ']'", "(m, a, b) => typeof a + typeof b", "'$'", "x => ''", "m => m.length"];
	for (let i = 0; i < N; i++) {
		groups = 0;
		const u = rnd() < 0.25;
		const body = alt(2, u);
		let flags = '';
		for (const f of 'gim s'.replace(' ', '')) if (rnd() < (f === 'g' ? 0.6 : 0.2)) flags += f;
		if (u) flags += 'u';
		const re = rnd() < 0.9 ? `/${body}/${flags}` : `new RegExp(${q(body.replaceAll('\\/', '/'))}, ${q(flags)})`;
		const t = subject();
		const astral = /[\u{10000}-\u{10ffff}]/u.test(t);
		const ops = [`$json.t.replace(${re}, ${pick(reps)})`, `$json.t.replace(${re}, ${pick(reps)})`, `$json.t.match(${re})`, `$json.t.match(${re})?.[0]`, `$json.t.split(${re})`, `$json.t.split(${re}, 2)`, `${re}.test($json.t)`, `${re}.exec($json.t)`, `[...$json.t.matchAll(${re})]`, `$json.t.replaceAll(${re}, ${pick(reps)})`, `$json.t.match(${re})?.groups`, `Array.from($json.t.matchAll(${re}), m => m[1] ?? 'none')`, `[$json.t].map(t => ${re}.test(t) ? 'yes' : 'no')`];
		if (!astral) ops.push(`$json.t.search(${re})`, `$json.t.match(${re})?.index`, `${re}.exec($json.t)?.index`, `$json.t.replace(${re}, (m, a, b, c) => [a, b, c].length)`, `$json.t.replace(/[abc]/${flags}, (m, i) => i)`);
		let op = pick(ops);
		if (astral && /length|\(m, i\)/.test(op)) continue;
		if (/toUpperCase/.test(op) && /ß/.test(t)) continue;
		if (astral && /\(m, a/.test(op)) continue;
		run(op, { t });
	}
}

if (group === 'date') {
	const N = 250 * factor;
	const M = ['January','February','March','April','May','June','July','August','September','October','November','December'];
	const D = ['Sun','Mon','Tue','Wed','Thu','Fri','Sat'];
	const p2 = (n) => String(n).padStart(2, '0');
	function text() {
		const y = 1950 + int(130), m = 1 + int(rnd() < 0.03 ? 14 : 12), d = 1 + int(rnd() < 0.05 ? 33 : 31), h = int(rnd() < 0.03 ? 26 : 24), mi = int(60), s = int(60);
		const zone = pick(['', '', 'Z', '+07:00', '-0330', '+0530']);
		const zone2 = pick(['', '', ' GMT', ' UTC', ' +0200', ' EST', ' PDT', '+07:00', 'Z', ' GMT+0100']);
		const clock = pick([` ${h}:${p2(mi)}`, ` ${p2(h)}:${p2(mi)}:${p2(s)}`, ` ${p2(h)}:${p2(mi)}:${p2(s)}.${int(1000)}`]);
		const half = ` ${int(14)}:${p2(mi)} ${pick(['AM', 'PM', 'am'])}`;
		const mon = pick([M[m - 1], (M[m - 1] || 'Xyz').slice(0, 3)]) ;
		return pick([
			() => `${y}-${p2(m)}-${p2(d)}`, () => `${y}-${p2(m)}`, () => `${y}`, () => `${y}-${m}-${d}`,
			() => `${y}-${p2(m)}-${p2(d)}T${p2(h)}:${p2(mi)}${zone}`, () => `${y}-${p2(m)}-${p2(d)}T${p2(h)}:${p2(mi)}:${p2(s)}${zone}`, () => `${y}-${p2(m)}-${p2(d)}T${p2(h)}:${p2(mi)}:${p2(s)}.${pick(['1', '12', '123', '123456'])}${zone}`,
			() => `${y}-${p2(m)}-${p2(d)}${clock}${zone2}`, () => `${y}/${m}/${d}${pick(['', clock])}`, () => `${m}/${d}/${y}${pick(['', clock, half])}`,
			() => `${pick(['', D[int(7)] + ', '])}${pick([d, p2(d)])} ${mon} ${y}${pick(['', clock + zone2])}`, () => `${pick(['', D[int(7)] + ' '])}${mon} ${d}, ${y}${pick(['', clock + zone2, half])}`, () => `${mon} ${d} ${y}`,
			() => pick(['foo', '', 'today', '12', '2024-1', '2024-03-05T', '05.03.2024', '1709630430']),
		])();
	}
	const num = () => pick([int(3000), int(40) - 5, int(13), int(70), 1.9, -1.5, 1950 + int(130), int(100)]);
	const args = (n) => Array.from({ length: n }, (_, i) => i === 0 ? pick([1950 + int(130), 1950 + int(130), int(120)]) : num()).join(', ');
	const mk = () => pick([() => `new Date(${q(text())})`, () => `new Date(${q(text())})`, () => `new Date(${args(2 + int(6))})`, () => `new Date(${1e12 * rnd() * 2})`, () => `new Date(${int(4e9) * 1000 - 6e11})`, () => 'new Date()', () => `new Date(${pick(['null', 'undefined', 'true', 'NaN', '"x" - 1', '8.64e15', '8.65e15', 'new Date(5)'])})`])();
	const parts = ['FullYear', 'Month', 'Date', 'Day', 'Hours', 'Minutes', 'Seconds', 'Milliseconds'];
	const sets = { FullYear: 3, Month: 2, Date: 1, Hours: 4, Minutes: 3, Seconds: 2, Milliseconds: 1 };
	for (let i = 0; i < N; i++) {
		const d = mk();
		const part = pick(parts), set = pick(Object.keys(sets));
		const call = `set${pick(['', 'UTC'])}${set}(${Array.from({ length: 1 + int(sets[set]) }, () => set === 'FullYear' ? pick([1950 + int(130), num()]) : num()).join(', ')})`;
		run(pick([
			() => `${d}.toISOString()`, () => `${d}.getTime()`, () => `${d}.get${pick(['', 'UTC'])}${part}()`, () => `${d}.${call}`, () => `new Date(${d}.${call}).toISOString()`,
			() => `(() => { const d = ${d}; d.${call}; return d.toISOString(); })()`, () => d, () => `({ d: ${d}, l: [${d}] })`, () => `JSON.stringify({ d: ${d} })`, () => `${d}.toJSON()`, () => `+${d}`, () => `${d} - ${mk()}`, () => `${d} > ${mk()}`,
			() => `Date.UTC(${args(1 + int(7))})`, () => `Date.parse(${q(text())})`, () => `${d}.toDateString()`, () => `${d}.toUTCString()`, () => `${d}.getTimezoneOffset()`, () => `Date.now() - ${d}`, () => `${d} + 'x'`, () => `\`at \${${d}}\``, () => `[${d}].join()`,
			() => `[${d}, 1].map(x => x + 1)`, () => `${d} == ${d}`, () => `typeof ${d}`, () => `isNaN(${d})`, () => `Math.floor((${d} - ${d}) / 864e5)`, () => `new Date(${d}.getTime() + ${int(100)} * 60000).toISOString().split('T')[0]`, () => `String(${d})`, () => `Number(${d})`, () => `${d}.valueOf()`, () => `{...${d}, a: 1}`.replace(/^/, '(') + ')',
		])());
	}
}

if (group === 'locale') {
	const N = 350 * factor;
	const opt = (o) => { const e = Object.entries(o).filter(([, v]) => v !== undefined && rnd() < 0.75); return '{ ' + e.map(([k, v]) => `${k}: ${typeof v === 'string' ? q(v) : v}`).join(', ') + ' }'; };
	const dopt = () => opt({ weekday: pick([undefined, undefined, 'short', 'long']), year: pick(['numeric', 'numeric', '2-digit', undefined]), month: pick(['numeric', '2-digit', 'short', 'long', undefined]), day: pick(['numeric', '2-digit', undefined]), hour: pick([undefined, undefined, 'numeric', '2-digit']), minute: pick([undefined, 'numeric', '2-digit']), second: pick([undefined, undefined, 'numeric', '2-digit']), hour12: pick([undefined, undefined, true, false]), timeZone: pick([undefined, undefined, 'UTC', 'Asia/Jakarta', 'America/New_York']) });
	const loc = () => pick(["'en-US'", "'en-US'", "'en-US'", 'undefined', "'en-GB'", "'en-GB'", "'en-CA'", "'sv-SE'", "'de-DE'"]);
	const nopt = () => opt({ minimumFractionDigits: pick([undefined, 0, 1, 2, 4]), maximumFractionDigits: pick([undefined, 0, 1, 2, 5]), style: pick([undefined, undefined, 'currency', 'percent', 'decimal']), currency: pick(['USD', 'EUR', 'GBP', 'USD', 'IDR']), useGrouping: pick([undefined, undefined, true, false]) });
	const val = () => pick([() => int(1e6), () => int(1e9) / 100, () => rnd() * 1e5, () => -rnd() * 1e4, () => int(1e5) / 1000, () => (int(2000) + 0.5) / 10 ** int(5), () => rnd() * 10 ** (int(40) - 20), () => 0, () => 999.9995, () => 1e21 * rnd(), () => rnd() / 1e7])();
	for (let i = 0; i < N; i++) {
		const d = `new Date(${Math.floor(rnd() * 4e12 - 6e11)})`;
		const a = pick(['', '', `${loc()}`, `${loc()}, ${dopt()}`, `${loc()}, ${dopt()}`, `${loc()}, ${dopt()}`]);
		const b = pick(['', `${loc()}`, `${loc()}, ${nopt()}`, `${loc()}, ${nopt()}`]);
		run(pick([() => `${d}.toLocaleDateString(${a})`, () => `${d}.toLocaleTimeString(${a})`, () => `${d}.toLocaleString(${a})`, () => `(${val()}).toLocaleString(${b})`, () => `(${val()}).toLocaleString(${b})`])());
	}
}

if (group === 'syntax') {
	const N = 700 * factor;
	const S = String.prototype, A = Array.prototype, O = Object.prototype, U = Number.prototype;
	const ext = {
		isEmpty: (v) => v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0) || (typeof v === 'object' && Object.keys(v).length === 0),
	};
	const def = (p, n, f) => Object.defineProperty(p, n, { value: f, enumerable: false, configurable: true, writable: true });
	def(S, 'urlEncode', function (all) { return all ? encodeURI(this) : encodeURIComponent(this); });
	def(S, 'urlDecode', function (all) { return all ? decodeURI(this) : decodeURIComponent(this); });
	def(S, 'base64Encode', function () { return Buffer.from(String(this)).toString('base64'); });
	def(S, 'base64Decode', function () { return Buffer.from(String(this), 'base64').toString(); });
	def(S, 'hash', function (a = 'md5') { return crypto.createHash(a).update(String(this)).digest('hex'); });
	def(S, 'parseJson', function () { return JSON.parse(this); });
	def(S, 'removeTags', function () { return this.replace(/<[^>]*>?/gm, ''); });
	def(S, 'quote', function (m = '"') { return m + this.replaceAll(m, '\\' + m) + m; });
	def(S, 'isEmpty', function () { return this.length === 0; }); def(S, 'isNotEmpty', function () { return this.length > 0; });
	def(A, 'isNotEmpty', function () { return this.length > 0; });
	def(A, 'compact', function () { return this.filter((x) => x !== null && x !== undefined && x !== ''); });
	def(A, 'chunk', function (n) { const r = []; for (let i = 0; i < this.length; i += n) r.push(this.slice(i, i + n)); return r; });
	def(A, 'first', function () { return this[0]; }); def(A, 'last', function () { return this.at(-1); });
	def(O, 'keys', function () { return Object.keys(this); }); def(O, 'hasField', function (n) { return n in this; });
	def(O, 'removeField', function (n) { const { [n]: _, ...r } = this; return r; });
	def(U, 'round', function (d = 0) { return +this.toFixed(d); }); def(U, 'floor', function () { return Math.floor(this); }); def(U, 'ceil', function () { return Math.ceil(this); }); def(U, 'abs', function () { return Math.abs(this); }); def(U, 'isEven', function () { return this % 2 === 0; });
	const extra = { $if: (c, a, b) => (c ? a : b), $ifEmpty: (v, d) => (ext.isEmpty(v) ? d : v), $max: Math.max, $min: Math.min };

	const texts = ['', 'a', 'Hello World', 'x=1; y=2', 'a,b,c', 'ünï cödé', '<p>Hi <b>there</b></p>', '{"a":[1,2]}', '12', 'nil', 'https://ex.com/a b?q=1&r=é', 'a/b/c.txt', "it's \"q\"", 'line1\nline2', ' false '];
	const data = () => ({ s: pick(texts), n: pick([0, 1, -2, 2.5, 1234.567, 7]), b: rnd() < 0.5, z: null, l: Array.from({ length: int(5) }, () => pick([1, 2, 3, 'a', 'b', '', null, 2, 'a'])), nums: Array.from({ length: int(6) }, () => int(9)), o: { a: int(5), b: pick(texts), c: { d: 'deep', name: 'Ada' }, ...(rnd() < 0.4 ? { e: null } : {}) }, rows: Array.from({ length: int(4) }, (_, i) => ({ id: i, name: pick(['Ada', 'Bob', 'Cy']), tags: ['t' + int(3), 'u'], json: { k: int(3), v: pick(texts) } })) });
	const V = (d = 2, names = []) => {
		const r = rnd();
		if (names.length && r < 0.3) return pick(names);
		if (d <= 0 || r < 0.5) return pick(['$json.s', '$json.n', '$json.b', '$json.z', '$json.l', '$json.nums', '$json.o', '$json.o.c', '$json.rows', '$json.none', '$json.o.a', '1', "'t'", 'true', 'null', '[]', '{}', '$json.rows[0]', '$json.o.c.name']);
		return pick([
			() => `[...${L(d - 1, names)}, ${V(d - 1, names)}]`, () => `{ ...${V(d - 1, names)}, k: ${V(d - 1, names)} }`, () => `{ a: 1, ...${pick(['$json.o', '$json.none', '$json.z', '$json.l', '$json.n', '$json.b', '$json.s'])} }`, () => `{ [${pick(["'x' + $json.n", '$json.n', '$json.s', '$json.b', '$json.z', '`k${1}`'])}]: ${V(d - 1, names)} }`,
			() => `(${V(d - 1, names)} ?? ${V(d - 1, names)})`, () => `(${V(d - 1, names)} ? ${V(d - 1, names)} : ${V(d - 1, names)})`, () => `(${V(d - 1, names)} || ${V(d - 1, names)})`, () => `typeof ${V(d - 1, names)}`, () => `typeof missing`, () => `!${V(d - 1, names)}`,
			() => `[...new Set(${L(d - 1, names)})]`, () => `new Set(${L(d - 1, names)}).size`, () => `Array.from(new Set(${L(d - 1, names)}))`, () => `new Set(${L(d - 1, names)}).has(${V(0, names)})`,
			() => `Object.assign({}, ${V(0, names)}, { z: 1 })`, () => `(${V(d - 1, names)} /* a } comment */)`, () => `new Array(${int(4)}).fill(${V(0, names)})`, () => `Array(${int(4)}).fill('').map((_, i) => i)`,
			() => FN(d, names), () => FN(d, names), () => MAP(d, names), () => MAP(d, names),
		])();
	};
	const L = (d, names) => pick(['$json.l', '$json.nums', '$json.rows', '$json.s', '$json.none', '$json.z', '$json.l', '$json.nums', "[1, 'a']", '$json.rows.map(r => r.name)', '$json.s.split(/[\\s,]+/)', ...(d > 0 ? [`[...${L0()}, ...${L0()}]`] : [])]);
	const L0 = () => pick(['$json.l', '$json.nums', '$json.rows', '$json.s']);
	const MAP = (d, names) => pick([
		() => `Object.entries($json.o).map(([key, value]) => ${V(d - 1, [...names, 'key', 'value'])})`, () => `$json.rows.map(({ id, name }) => ${V(d - 1, [...names, 'id', 'name'])})`, () => `$json.rows.map(({ json: { k, v: w = 'none' }, ...rest }, i) => ({ k, w, i, rest }))`,
		() => `$json.rows.map(({ missing = 'dflt', tags: [first, second, third = 3] }) => [missing, first, second, third])`, () => `$json.rows.reduce((acc, { name, id }) => ({ ...acc, [name]: id }), {})`, () => `$json.rows.reduce((acc, r) => [...acc, ...r.tags], [])`, () => `Object.fromEntries(Object.entries($json.o).filter(([k]) => !['a', 'c'].includes(k)))`,
		() => `$json.nums.map((n, i) => { const twice = n * 2; if (twice > 6) { return 'big'; } else if (i === 0) return ${V(d - 1, [...names, 'n', 'twice'])}; return twice; })`, () => `$json.rows.map(r => { const { name, tags } = r, [t] = tags; let x = name + t; return x\n })`, () => `$json.rows.map(function (r, i) { return r.id + i })`,
		() => `$json.nums.map(a => { if (a > 3) return; const b = a; { const b = 9; } return b })`, () => `$json.nums.filter(n => { return n % 2 })`, () => `$json.rows.map(r => { const f = x => x + r.id; return f(1) + f('a') })`,
	])();
	const FN = (d, names) => pick([
		() => `(() => { const v = ${V(d - 1, names)}; const w = ${V(d - 1, [...names, 'v'])}; return ${V(d - 1, [...names, 'v', 'w'])}; })()`, () => `((a, b = ${V(0, names)}) => [a, b])(${V(0, names)})`, () => `(({ a, b: [x] = ['q'] }) => [a, x])({ a: 1 })`, () => `(() => { if (${V(0, names)}) return 'y'; })()`,
		() => `$if(${V(0, names)}, ${V(0, names)}, ${V(0, names)})`, () => `$ifEmpty(${V(0, names)}, 'dflt')`, () => `$max(1, $json.n, 3)`, () => `$min(...$json.nums, 5)`,
		() => `$json.s.urlEncode()`, () => `$json.s.urlEncode(true)`, () => `$json.s.urlEncode().urlDecode()`, () => `$json.s.base64Encode()`, () => `$json.s.base64Encode().base64Decode()`, () => `$json.s.hash(${pick(['', "'sha256'", "'sha1'", "'md5'", "'sha512'", "'sha384'", "'sha224'"])})`, () => `$json.s.parseJson()`, () => `$json.s.removeTags()`, () => `$json.s.quote(${pick(['', '"\'"'])})`, () => `$json.s.isNotEmpty()`, () => `$json.l.isNotEmpty()`, () => `$json.l.compact()`, () => `$json.nums.chunk(${1 + int(3)})`, () => `$json.o.keys()`, () => `$json.o.hasField('e')`, () => `$json.o.hasOwnProperty('${pick(['a', 'q', 'e'])}')`, () => `$json.o.removeField('b')`,
		() => `$json.n.round(${pick(['', '1', '2'])})`, () => `$json.n.floor()`, () => `$json.n.ceil()`, () => `$json.n.abs()`, () => `$json.s.split('/').pop()`, () => `$json.s.split(',').shift()`, () => `[...$json.nums].sort().pop()`, () => `$json.nums.toSorted((a, b) => b - a)`, () => `$json.nums.toReversed()`, () => `$json.s.substr(${int(9) - 4}${pick(['', ', 3', ', -1', ', 100'])})`, () => `$json.s.charCodeAt(${int(6) - 1})`, () => `String.fromCharCode(${65 + int(30)}, ${97 + int(400)}, 55357, 56832)`,
		() => `$json.s.replace('a', m => m + '!')`, () => `$json.s.replaceAll('a', (m, i) => i)`, () => `$json.s.replace(/(\\w+) (\\w+)/, '$2 $1')`, () => `$json.rows.map(r => { const m = r.json.v.match(/(?<k>\\w)=(?<v>\\d)/); return m ? m.groups.v + m.index : null; })`, () => `$json.s.match(/\\w+/g)?.length ?? 0`, () => `$json.nums // the numbers\n .length`, () => `$json.n / 2 / $json.o.a`, () => `$json.nums.length / 2 > 1 ? /a/.test($json.s) : $json.n / 3`, () => `Number.isNaN($json.n)`,
	])();
	const top = (s) => (s.startsWith('{') ? `(${s})` : s);
	for (let i = 0; i < N; i++) {
		const e = top(rnd() < 0.5 ? V(3) : rnd() < 0.5 ? MAP(3, []) : FN(3, [])) + (rnd() < 0.05 ? ';' : '');
		run(e, data(), extra);
	}
}
