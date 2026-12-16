/**
 * Decodes a literal's escapes the way the server's `scanEscape` does, or null
 * when one is malformed (the server rejects the template, so the shape is the
 * problem to report, not the name).
 */
export function decodeEscapes(raw: string): string | null {
	let decoded = '';
	for (let index = 0; index < raw.length; index++) {
		const char = raw[index];
		if (char !== '\\') {
			decoded += char;
			continue;
		}
		const escape = raw[index + 1];
		if (escape === undefined) return null;
		const simple: Record<string, string> = { n: '\n', t: '\t', r: '\r', b: '\b', f: '\f', v: '\v', '0': '\0' };
		if (escape in simple) {
			decoded += simple[escape];
			index += 1;
		} else if (escape === 'u' && raw[index + 2] === '{') {
			const end = raw.indexOf('}', index + 3);
			const code = end < 0 ? NaN : parseHex(raw.slice(index + 3, end));
			if (Number.isNaN(code) || code > 0x10ffff) return null;
			decoded += String.fromCodePoint(code);
			index = end;
		} else if (escape === 'u' || escape === 'x') {
			const width = escape === 'u' ? 4 : 2;
			const code = parseHex(raw.slice(index + 2, index + 2 + width));
			if (Number.isNaN(code) || index + 2 + width > raw.length) return null;
			decoded += String.fromCodePoint(code);
			index += 1 + width;
		} else {
			const codePoint = raw.codePointAt(index + 1)!;
			const piece = String.fromCodePoint(codePoint);
			decoded += piece;
			index += piece.length;
		}
	}
	return decoded;
}

function parseHex(digits: string): number {
	return /^[0-9a-fA-F]+$/.test(digits) ? parseInt(digits, 16) : NaN;
}

/**
 * Whether a template literal's raw text holds a `${ … }` placeholder, read as
 * the server's scanTemplate reads it: an escaped `\${` is literal text.
 */
export function hasPlaceholder(raw: string): boolean {
	for (let index = 0; index < raw.length; index++) {
		if (raw[index] === '\\') index++;
		else if (raw[index] === '$' && raw[index + 1] === '{') return true;
	}
	return false;
}
