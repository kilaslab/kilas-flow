/**
 * Reading a sentence the server wrote, so the editor can say it in another
 * language. In a sentence, `{q}` is a name in quotes, `{n}` a number and `{*}`
 * any text.
 *
 * A quoted name ends at its first quote that is not escaped. A name put in the
 * place of an id by withNodeNames is not escaped, and one with a quote in it is
 * then left in English rather than guessed at: the name is its author's text.
 */
const PARTS: Record<string, string> = { '{q}': '"((?:[^"\\\\]|\\\\.)*)"', '{n}': '(\\d+)', '{*}': '([^]+)' };

export function matcher(sentence: string): RegExp {
	const body = sentence
		.split(/(\{[qn*]\})/)
		.map((part) => PARTS[part] ?? part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
		.join('');
	return new RegExp(`^${body}$`);
}

/** Go writes a name with %q, so a quote or a backslash inside it is escaped. */
export function unquote(text: string): string {
	return text.replace(/\\(["\\])/g, '$1');
}
