/**
 * Records how languages write numbers, amounts, dates and relative times, for
 * the expressions: internal/expression/locales_data.go.
 *
 * DEV-ONLY, and CI never runs it. Run it by hand to add a language, or after an
 * ICU release changed one, and review the diff:
 *
 *   node scripts/expression-locales.mjs
 *
 * It also records two files in testdata there: locales.json, expressions and what
 * Node itself answers for them, and moments.json, the same for the vendored Luxon
 * with its languages, which the one in the Code node does not have. To add to that
 * one, add a pair to the file, with null for the answer.
 *
 * Everything is read from the output of Node's own Intl. What a language writes
 * in a way this format cannot hold is left out, and the expression then says
 * that it cannot write it.
 */

import fs from 'node:fs';
import vm from 'node:vm';

const locales = `en-US en-GB en-AU en-CA en-IE en-IN en-NZ en-SG en-ZA id-ID ms-MY fil-PH de-DE de-AT de-CH fr-FR fr-BE fr-CA fr-CH
es-ES es-MX es-AR es-CL es-CO es-US pt-BR pt-PT it-IT nl-NL nl-BE sv-SE da-DK nb-NO fi-FI pl-PL cs-CZ sk-SK hu-HU ro-RO ru-RU uk-UA
tr-TR el-GR ja-JP ko-KR zh-CN zh-TW zh-HK vi-VN th-TH hi-IN`.split(/\s+/);
const currencies = `USD EUR GBP JPY CNY KRW INR IDR SGD MYR THB VND PHP AUD CAD NZD HKD TWD CHF SEK NOK DKK PLN CZK HUF RUB UAH TRY ILS BRL
MXN ARS CLP COP PEN ZAR AED SAR NGN EGP KES PKR BDT LKR RON ISK`.split(/\s+/);

const left = [];
// A year, a month, a day and a time that are told apart however they are written.
const sample = new Date(Date.UTC(2026, 1, 3, 4, 5, 6));
const evening = new Date(Date.UTC(2026, 1, 3, 16, 5, 6));

// format() writes a plain space where formatToParts() has a narrow one.
const write = (locale, options, at = sample) =>
	new Intl.DateTimeFormat(locale, { timeZone: 'UTC', ...options }).formatToParts(at).map(({ type, value }) => ({ type, value: value.replace(/\u202f/g, ' ') }));
const part = (locale, options, type, at) => write(locale, options, at).find((p) => p.type === type)?.value ?? '';

function numberLine(locale, style, options) {
	const format = new Intl.NumberFormat(locale, { ...options, minimumFractionDigits: 1, maximumFractionDigits: 1 });
	const of = (value, type) => format.formatToParts(value).filter((p) => p.type === type).map((p) => p.value);
	const long = of(1234567.5, 'integer');
	const template = (value) =>
		format
			.formatToParts(value)
			.map((p) => ({ integer: '{n}', decimal: '', fraction: '', group: '', minusSign: '{m}', currency: '{c}' })[p.type] ?? p.value)
			.join('')
			// The space beside a currency goes with it: some have one and some not. A
			// sign that stands between the two takes its place.
			.replace(/\{c\}\{m\}/u, '{C}{m}')
			.replace(/\s*\{c\}\s*/u, '{c}');
	return [style, of(1234567.5, 'group')[0] ?? '', of(1.5, 'decimal')[0], of(1234.5, 'integer').length > 1 ? 1 : 2, long.at(-2).length, template(1), template(-1)];
}

function currencyLine(locale, [, , , , , positive]) {
	const [before, after] = positive.split('{c}');
	const symbol = (code) => {
		const text = new Intl.NumberFormat(locale, { style: 'currency', currency: code, minimumFractionDigits: 0, maximumFractionDigits: 0 })
			.formatToParts(1).map((p) => (p.type === 'integer' ? '{n}' : p.value)).join('');
		if (!text.startsWith(before) || !text.endsWith(after)) throw new Error(`${locale} writes ${code} as ${text}, not as ${positive}`);
		return text.slice(before.length, text.length - after.length);
	};
	const plain = symbol('XZZ');
	return ['$', plain.replace('XZZ', '*'), ...currencies.filter((code) => symbol(code) !== plain.replace('XZZ', code)).map((code) => `${code}=${symbol(code)}`)];
}

const months = (locale, options) => Array.from({ length: 12 }, (_, i) => part(locale, options, 'month', new Date(Date.UTC(2026, i, 5))));
const weekdays = (locale, options) => Array.from({ length: 7 }, (_, i) => part(locale, options, 'weekday', new Date(Date.UTC(2026, 1, 2 + i))));

const names = (locale) => ({
	MMMM: months(locale, { month: 'long', day: 'numeric' }),
	LLLL: months(locale, { month: 'long' }),
	MMM: months(locale, { month: 'short', day: 'numeric' }),
	LLL: months(locale, { month: 'short' }),
	EEEE: weekdays(locale, { weekday: 'long', month: 'long', day: 'numeric' }),
	cccc: weekdays(locale, { weekday: 'long' }),
	EEE: weekdays(locale, { weekday: 'short', month: 'long', day: 'numeric' }),
	ccc: weekdays(locale, { weekday: 'short' }),
	a: [sample, evening].map((at) => part(locale, { hour: 'numeric', hour12: true }, 'dayPeriod', at)),
});

// The parts of a date that are asked for together, as weekday, year, month and
// day: n numeric, 2 two digits, s short, l long, - not at all.
const asked = `-nnn -n22 -222 -nl- -ns- -nln -nl2 -nsn -ns2 -n-- --l- --s- --ln --l2 --sn --s2 --nn --22 lnln lnl2 lnsn lnnn ln22 l--- s--- snsn sns2 snln snnn sn22
l-ln l-l2 s-sn s-s2 s-ln l-sn`.split(/\s+/);
const widths = { n: 'numeric', 2: '2-digit', s: 'short', l: 'long' };
const optionsFor = (key) => Object.fromEntries(['weekday', 'year', 'month', 'day'].map((name, i) => [name, widths[key[i]]]).filter(([, width]) => width));
const styles = ['full', 'long', 'medium', 'short'];

function pattern(locale, known, options) {
	const parts = write(locale, options);
	const halves = parts.some(({ type }) => type === 'dayPeriod');
	// Noon is 0 in Japan.
	const hours = !halves ? 'H' : new Intl.DateTimeFormat(locale, options).resolvedOptions().hourCycle === 'h11' ? 'K' : 'h';
	const made = parts.map(({ type, value }) => {
		const number = { day: 'd', month: 'M', year: 'y', hour: hours, minute: 'm', second: 's' }[type];
		if (number && value === `0${Number(value)}`) return `{${number}${number}}`;
		if (type === 'year') return value === '2026' ? '{yyyy}' : value === '26' ? '{yy}' : null;
		if (number && /^\d$/.test(value)) return `{${number}}`;
		if (type === 'literal') return /[{}|=\t]/.test(value) ? null : value;
		const index = { month: 1, weekday: 1, dayPeriod: 0 }[type];
		const token = { month: ['MMMM', 'LLLL', 'MMM', 'LLL'], weekday: ['EEEE', 'cccc', 'EEE', 'ccc'], dayPeriod: ['a'] }[type]?.find((name) => known[name][index] === value);
		return token ? `{${token}}` : null;
	});
	if (made.includes(null)) return null;
	// It has to hold at another time too.
	const other = new Date(Date.UTC(2026, 10, 12, 0, 26, 40));
	const read = {
		d: 12, M: 11, yyyy: 2026, yy: 26, H: 0, h: 12, K: 0, m: 26, s: 40, a: known.a[0],
		...Object.fromEntries(['MMMM', 'LLLL', 'MMM', 'LLL'].map((name) => [name, known[name][10]])),
		...Object.fromEntries(['EEEE', 'cccc', 'EEE', 'ccc'].map((name) => [name, known[name][3]])),
	};
	const text = made.join('');
	const filled = text.replace(/\{(\w+)\}/g, (_, token) => read[token] ?? String(read[token[0]]).padStart(2, '0'));
	return filled === write(locale, options, other).map(({ value }) => value).join('') ? text : null;
}

function dateLines(locale) {
	const known = names(locale);
	const patterns = {};
	const add = (key, options) => {
		const made = pattern(locale, known, options);
		if (made === null) left.push(`${locale} ${key}: ${write(locale, options).map((p) => p.value).join('')}`);
		else patterns[key] = made;
	};
	for (const key of asked) add(key, optionsFor(key));
	for (const style of styles) add(`D${style}`, { dateStyle: style });
	for (const style of ['medium', 'short']) add(`T${style}`, { timeStyle: style });
	// A time by its hour, its minute, whether it has seconds, and its 12 or 24 hours.
	const clocks = ['n', '2'].flatMap((hour) => ['2', 'n'].flatMap((minute) => ['', 's'].flatMap((second) => ['', 'h', 'H'].map((half) => hour + minute + second + half))));
	const clock = (key) => ({
		hour: widths[key[0]], minute: widths[key[1]], ...(key.includes('s') && { second: widths[key[1]] }), ...(/h$/i.test(key) && { hour12: key.endsWith('h') }),
	});
	for (const key of clocks) add(key, clock(key));
	// What stands between a date and a time.
	const between = {};
	const join = (key, date, time) => {
		const whole = (options) => write(locale, options).map((p) => p.value).join('');
		const [first, last, both] = [whole(date), whole(time), whole({ ...date, ...time })];
		if (both.startsWith(first) && both.endsWith(last)) between[key] = both.slice(first.length, both.length - last.length);
		else {
			left.push(`${locale} ${key} with a time: ${both}`);
			between[key] = '?';
		}
	};
	for (const key of asked) if (patterns[key]) join(key, optionsFor(key), { hour: '2-digit', minute: '2-digit' });
	between['l---'] = between['s---'] = '?';
	// Beside a date some languages write the time another way than alone.
	for (const key of asked) {
		if (!patterns[key] || between[key] === '?') continue;
		for (const time of clocks) {
			const made = pattern(locale, known, { ...optionsFor(key), ...clock(time) });
			if (made !== patterns[key] + between[key] + patterns[time]) patterns[`${key}+${time}`] = made ?? '?';
		}
	}
	for (const style of styles) join(`D${style}`, { dateStyle: style }, { timeStyle: 'short' });
	const shared = Object.values(between).sort((a, b) => Object.values(between).filter((x) => x === b).length - Object.values(between).filter((x) => x === a).length)[0];
	// What the reader works out by itself is left out: a name alone is most often
	// the name inside a date, a day with two digits stands where one with one does,
	// a minute is the same either way, and a clock of 12 or 24 hours is the one the language has anyway.
	const same = { LLLL: 'MMMM', LLL: 'MMM', cccc: 'EEEE', ccc: 'EEE' };
	const follows = (key, made) =>
		(key.length === 4 && key[3] === '2' && made === patterns[`${key.slice(0, 3)}n`]?.replace('{d}', '{dd}')) ||
		(/^[n2][n2]s?[hH]$/.test(key) && made === patterns[key.slice(0, -1)]) ||
		(/^[n2]ns?$/.test(key) && made === patterns[`${key[0]}2${key.slice(2)}`]);
	return [
		...Object.entries(known).filter(([name, list]) => `${list}` !== `${known[same[name]]}`).map(([name, list]) => [name, ...list]),
		['p', ...Object.entries(patterns).filter(([key, made]) => !follows(key, made)).map(([key, made]) => `${key}=${made}`)],
		['+', shared, ...Object.entries(between).filter(([, text]) => text !== shared).map(([key, text]) => `${key}=${text}`)],
	];
}

// The languages that have one word for one, and one for any other number.
function relativeLine(locale) {
	const rules = new Intl.PluralRules(locale);
	if ([2, 3, 5, 11, 21, 101].some((n) => rules.select(n) !== 'other')) return [];
	const always = new Intl.RelativeTimeFormat(locale, { numeric: 'always' });
	const word = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
	const shape = (n, unit) => always.formatToParts(n, unit).map((p) => (p.type === 'literal' ? p.value : '{n}')).join('');
	return ['year', 'month', 'week', 'day', 'hour', 'minute', 'second'].map((unit) => [
		`~${unit}`, rules.select(0), shape(1, unit), shape(2, unit), shape(-1, unit), shape(-2, unit), ...[-1, 0, 1].map((n) => word.format(n, unit)),
	]);
}

const lines = [];
for (const locale of locales) {
	const amounts = numberLine(locale, 'currency', { style: 'currency', currency: 'XZZ' });
	const minus = new Intl.NumberFormat(locale).formatToParts(-1)[0].value;
	lines.push(`@${locale}`, ...[
		...(minus === '-' ? [] : [['m', minus]]),
		numberLine(locale, 'decimal', {}), numberLine(locale, 'percent', { style: 'percent' }), amounts, currencyLine(locale, amounts),
		// A year is another one in Thailand.
		...(locale === 'th-TH' ? [] : [...dateLines(locale), ...relativeLine(locale)]),
	].map((fields) => fields.join('|')));
}
const digits = Intl.supportedValuesOf('currency')
	.map((code) => [code, new Intl.NumberFormat('en', { style: 'currency', currency: code }).resolvedOptions().maximumFractionDigits])
	.filter(([, count]) => count !== 2);

const quoted = (text) => `"${text.replace(/["\\]/g, '\\$&').replace(/[^\x20-\x7e\p{L}\p{M}\p{Sc}]/gu, (char) => `\\u${char.charCodeAt(0).toString(16).padStart(4, '0')}`)}\\n"`;
fs.writeFileSync(new URL('../internal/expression/locales_data.go', import.meta.url), `// Code generated by scripts/expression-locales.mjs; DO NOT EDIT.

package expression

// currencyDigits is how many digits after the point an amount has, where that is
// not two.
var currencyDigits = map[string]int{${digits.map(([code, count]) => `"${code}": ${count}`).join(', ')}}

// localeLines is what each language writes, read by readLocale.
const localeLines = "" +
${lines.map((line) => `\t${quoted(line)}`).join(' +\n')}
`);
const calls = (locale) => {
	const numbers = ['', ", { style: 'percent', maximumFractionDigits: 1 }", ", { maximumFractionDigits: 0 }", ", { minimumFractionDigits: 2 }",
		...['USD', 'EUR', 'IDR', 'INR', 'CHF', 'KWD'].map((code) => `, { style: 'currency', currency: '${code}' }`)];
	const dates = ['', "month: 'long', day: 'numeric', year: 'numeric'", "weekday: 'long', year: 'numeric', month: 'long', day: '2-digit'", "month: 'short', day: '2-digit'",
		"month: 'long', year: 'numeric'", "month: 'long'", "weekday: 'short'", "day: '2-digit', month: '2-digit', year: 'numeric'", "dateStyle: 'full'", "dateStyle: 'medium', timeStyle: 'short'",
		"hour: '2-digit', minute: '2-digit'", "hour: 'numeric', minute: '2-digit', hour12: true", "day: 'numeric', month: 'long', year: 'numeric', hour: '2-digit', minute: '2-digit'",
		"day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false"];
	return [
		...['1234567.891', '-1234.5', '0.256'].flatMap((n) => numbers.map((options) => `(${n}).toLocaleString('${locale}'${options})`)),
		...(locale === 'th-TH' ? [] : ['1770091506000', '1789000000000'].flatMap((n) => dates.map((options) => `new Date(${n}).toLocaleString('${locale}', { timeZone: 'UTC'${options && ', '}${options} })`))),
	];
};
const rows = (pairs) => `[\n${pairs.map((pair) => `\t${JSON.stringify(pair)}`).join(',\n')}\n]\n`;
fs.writeFileSync(new URL('../internal/expression/testdata/locales.json', import.meta.url), rows(locales.flatMap(calls).map((source) => [source, eval(source)])));
const luxon = vm.runInContext(`${fs.readFileSync(new URL('../third_party/luxon/luxon.min.js', import.meta.url), 'utf8')};luxon`, vm.createContext({ Intl }));
luxon.Settings.defaultZone = 'Asia/Jakarta';
luxon.Settings.defaultLocale = 'en-US';
luxon.Settings.now = () => Date.UTC(2026, 8, 5, 14, 30, 0, 250);
const ask = new Function('{ DateTime, Duration, Interval }', '$now', 'source', 'return eval(source)');
const momentsFile = new URL('../internal/expression/testdata/moments.json', import.meta.url);
const moments = JSON.parse(fs.readFileSync(momentsFile, 'utf8')).map(([source]) => [source, JSON.parse(JSON.stringify(ask(luxon, luxon.DateTime.now(), source) ?? null))]);
fs.writeFileSync(momentsFile, rows(moments));
console.log(`ICU ${process.versions.icu}: ${locales.length} languages, ${lines.length} lines. Left out:\n${left.join('\n')}`);
