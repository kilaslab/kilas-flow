/**
 * What a `/` in an expression is: a division, the start of a regular expression
 * or that of a comment. A port of the server's `slashes`
 * (internal/expression/scan.go): quotes and braces inside a regular expression
 * or a comment close nothing, on either side.
 */
export class Slashes {
	private commentEnd = 0;
	private beforeComment = -1;
	private open = false;

	/** A text whose expression begins at `from`. */
	constructor(
		private readonly text: string,
		private readonly from = 0
	) {}

	/** The index of the last character of the comment or the pattern that begins at `index`, or -1 for a division. */
	skip(index: number): number {
		if (this.open) return -1;
		const { text, from } = this;
		const comment = text[index + 1] === '/' || text[index + 1] === '*';
		if (!comment && !beginsValue(text, from, this.before(index))) return -1;
		const end = comment ? commentEnd(text, index) : patternEnd(text, index);
		if (end < 0) {
			// The text is no expression then, and each later one would be looked for to the end.
			this.open = true;
			return -1;
		}
		if (comment) {
			this.beforeComment = this.before(index);
			this.commentEnd = end;
		}
		return end - 1;
	}

	/** The last character before `index` that is not white space or a comment, or -1. */
	private before(index: number): number {
		for (let at = index - 1; at >= this.from; at--) {
			if (this.commentEnd > this.from && at === this.commentEnd - 1) return this.beforeComment;
			if (!' \t\n\r'.includes(this.text[at])) return at;
		}
		return -1;
	}
}

const WORD = /[$\w\u0080-\uffff]/;

function beginsValue(text: string, from: number, last: number): boolean {
	if (last < from) return true;
	if (`)]}'"\`.`.includes(text[last])) return false;
	if (!WORD.test(text[last])) return true;
	// `return /a/.test(b)`: a statement begins with that word.
	let start = last;
	while (start > from && WORD.test(text[start - 1])) start--;
	if (text.slice(start, last + 1) !== 'return') return false;
	for (start--; start >= from; start--) {
		if (!' \t\n\r'.includes(text[start])) return ';{})'.includes(text[start]);
	}
	return false;
}

/** Just past the comment at `index`, or -1. A `//` ends before a `}}`, which ends the expression. */
function commentEnd(text: string, index: number): number {
	if (text[index + 1] === '*') {
		const end = text.indexOf('*/', index + 2);
		return end < 0 ? -1 : end + 2;
	}
	END_OF_LINE.lastIndex = index + 2;
	return END_OF_LINE.exec(text)?.index ?? text.length;
}

const END_OF_LINE = /[\n\r]|\}\}/g;

/** Just past the regular expression at `index`, flags included, or -1 when it does not end on its line. */
function patternEnd(text: string, index: number): number {
	let inClass = false;
	for (let at = index + 1; at < text.length; at++) {
		const char = text[at];
		if (char === '\\') {
			at++;
			if (text[at] === '\n' || text[at] === '\r') return -1;
		} else if (char === '\n' || char === '\r') {
			return -1;
		} else if (char === '[') {
			inClass = true;
		} else if (char === ']') {
			inClass = false;
		} else if (char === '/' && !inClass) {
			at++;
			while (at < text.length && WORD.test(text[at])) at++;
			return at;
		}
	}
	return -1;
}
