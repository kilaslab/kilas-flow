/**
 * Fenced code blocks of a documentation page, and how each one is verified.
 *
 * Two readers share this file so they cannot disagree about what is on a page:
 * `check-snippets.mjs` (type checks and source comparisons, `make
 * docs-snippets-check`) and the Playwright specs that run a page's commands
 * against a real server (`e2e/tests/embed-quickstart.spec.ts`,
 * `e2e/tests/saas-playbook.spec.ts`, `e2e/tests/first-workflow.spec.ts`). It
 * has no dependencies on purpose.
 *
 * A block says how it is verified with an HTML comment on the line above its
 * opening fence. Starlight renders nothing for it:
 *
 *   <!-- snippet: e2e provision -->       run by a Playwright spec (or
 *                                         scripts/smoke-quickstart-docker.mjs), by that id
 *   <!-- snippet: source path/to/file --> copied from that file, compared with it
 *
 * A `js` or `ts` block with no comment is type-checked against the SDK's own
 * sources. A `text` block is not code (a diagram or a quoted message) and is
 * left alone.
 */

/**
 * @typedef {object} Snippet
 * @property {string} lang     the fence's language, '' when it names none
 * @property {string} code     the block's text, without the fence's indentation
 * @property {number} line     1-based line of the block's first code line
 * @property {'e2e' | 'source' | null} kind
 * @property {string} target   the e2e id or the source path, '' without a comment
 */

const tagPattern = /^<!--\s*snippet:\s*(e2e|source)\s+(\S+)\s*-->$/;

/**
 * @param {string} markdown
 * @returns {Snippet[]}
 */
export function parseSnippets(markdown) {
	const lines = markdown.split('\n');
	const snippets = [];
	for (let index = 0; index < lines.length; index += 1) {
		const open = /^(\s*)(`{3,})(\S*)/.exec(lines[index]);
		if (!open) continue;
		const [, indent, fence, lang] = open;
		const tag = tagPattern.exec((lines[index - 1] ?? '').trim());
		const body = [];
		let end = index + 1;
		while (end < lines.length && lines[end].trim() !== fence) {
			body.push(lines[end].startsWith(indent) ? lines[end].slice(indent.length) : lines[end].trimStart());
			end += 1;
		}
		if (end === lines.length) throw new Error(`line ${index + 1}: the code fence is never closed`);
		snippets.push({
			lang,
			code: body.join('\n'),
			line: index + 2,
			kind: tag ? /** @type {'e2e' | 'source'} */ (tag[1]) : null,
			target: tag ? tag[2] : ''
		});
		index = end;
	}
	return snippets;
}

/**
 * What is wrong with a fully verified page's blocks, as one message per block.
 * On such a page nothing may be left to a reader's trust: a command or a JSON
 * document is run by a spec, code is type-checked or compared with its source,
 * and a language this file does not know is refused rather than skipped.
 *
 * @param {Snippet[]} snippets
 * @returns {string[]}
 */
export function unverifiedSnippets(snippets) {
	const problems = [];
	const ids = new Set();
	for (const snippet of snippets) {
		const where = `line ${snippet.line} (${snippet.lang || 'no language'})`;
		if (snippet.kind === 'e2e') {
			if (ids.has(snippet.target)) problems.push(`${where}: the e2e id "${snippet.target}" is used twice`);
			ids.add(snippet.target);
			continue;
		}
		if (snippet.kind === 'source' || snippet.lang === 'text') continue;
		if (snippet.lang === 'js' || snippet.lang === 'ts') continue;
		if (snippet.lang === 'sh' || snippet.lang === 'json') {
			problems.push(`${where}: needs "<!-- snippet: e2e <id> -->" above it, and a spec that runs it`);
			continue;
		}
		problems.push(`${where}: no rule verifies this language; use sh, json, js, ts or text`);
	}
	return problems;
}

/**
 * The e2e blocks of a page, by id.
 *
 * @param {Snippet[]} snippets
 * @returns {Map<string, Snippet>}
 */
export function e2eSnippets(snippets) {
	return new Map(snippets.filter((snippet) => snippet.kind === 'e2e').map((snippet) => [snippet.target, snippet]));
}
