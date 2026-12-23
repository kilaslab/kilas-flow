/**
 * Renders the host SDK's API reference into the docs site from its source.
 *
 * The SDK (@kilaslab/flow-sdk, sdk/) is TypeScript whose documentation lives in
 * JSDoc blocks beside the declarations it describes. TypeDoc would render
 * those blocks, but it is not a dependency of any project in this repository
 * and the docs build stays Node-only, so this script does what the other
 * generated references do: read the source of truth and emit committed
 * Markdown, with a --check that fails when the two disagree.
 *
 * Usage:
 *
 *   node scripts/generate-sdk-reference.mjs          # regenerate the page
 *   node scripts/generate-sdk-reference.mjs --check  # fail if the page is stale
 *
 * What it reads — never a copy of any of it:
 *
 * - sdk/package.json, for the entry-point table (the exports map is the
 *   authority on subpaths) and the version;
 * - sdk/src/version.ts, for SDK_VERSION (which the release tooling already
 *   pins against package.json);
 * - sdk/src/server.ts, sdk/src/browser.ts and sdk/src/http.ts, for every
 *   exported symbol and every public KilasFlowClient method, with the first
 *   paragraph of each one's JSDoc.
 *
 * The class's methods are grouped under the `// --- Section ---` markers the
 * source itself uses, so the page's structure is the source's structure. A
 * declaration that disappears from the page changes the committed file, which
 * the check catches.
 */

import { readFile, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const sdkDir = join(repoDir, 'sdk');
const pagePath = join(repoDir, 'docs', 'src', 'content', 'docs', 'reference', 'sdk.md');

/**
 * Parses one TypeScript source file into the declarations a reference page
 * can render: exported symbols and — inside `export class` bodies — public
 * methods, each carrying the JSDoc block that preceded it and the group
 * marker (`// --- Name ---`) it appeared under.
 *
 * Line-based on purpose. The SDK's style is uniform (tabs, one declaration
 * per line, JSDoc above), and a full parser would add a dependency the docs
 * build does not have.
 */
function parseSource(text) {
	const lines = text.split('\n');
	const declarations = [];
	let pendingDoc;
	let group = '';
	let className = '';
	let braceDepth = 0;

	// The first paragraph of a JSDoc block, as one line of prose.
	const firstParagraph = (block) => {
		const text = block.join(' ').replace(/\s+/g, ' ').trim();
		return (text.split(/(?<=\.)\s+(?=[A-Z])/)[0] ?? '').replace(/\{@link (?:KilasFlowClient\.)?([^}]+)\}/g, '`$1`')
			// A ticket of this repository says nothing to a reader.
			.replace(/\s*\([A-Z]+-[a-z0-9]{6}\)/g, '')
			.trim();
	};

	for (let index = 0; index < lines.length; index += 1) {
		const line = lines[index];
		const trimmed = line.trim();

		const marker = /^\/\/\s*---\s*(.+?)\s*-+$/.exec(trimmed);
		if (marker) {
			group = marker[1].trim();
			continue;
		}

		if (trimmed.startsWith('/**')) {
			const block = [trimmed.replace(/^\/\*\*/, '').replace(/\*\/$/, '')];
			if (!trimmed.endsWith('*/')) {
				let scan = index + 1;
				for (; scan < lines.length && !lines[scan].trim().endsWith('*/'); scan += 1) {
					block.push(lines[scan].trim().replace(/^\* ?/, ''));
				}
				if (scan < lines.length) block.push(lines[scan].trim().replace(/\*\/$/, ''));
				index = scan;
			}
			const text = firstParagraph(block);
			// A JSDoc block inside a declaration documents a member or a
			// parameter, not the next export; only a block at the top level of
			// the file or the class body attaches to a declaration.
			if (className ? line.startsWith('\t') && !line.startsWith('\t\t') : !line.startsWith('\t')) {
				pendingDoc = text;
			}
			continue;
		}

		braceDepth += (line.match(/\{/g) ?? []).length - (line.match(/\}/g) ?? []).length;
		if (className && braceDepth <= 0) className = '';

		const classMatch = /^export class ([A-Za-z_$][\w$]*)/.exec(trimmed);
		const methodMatch = className && /^\t(?:async )?(?:\* )?([A-Za-z_$][\w$]*)\(/.test(line) && !line.startsWith('\t#')
			? /^\t(?:async )?(?:\* )?([A-Za-z_$][\w$]*)\(/.exec(line)
			: null;
		const exportKind =
			/^export (?:async )?function\*? ([A-Za-z_$][\w$]*)/.exec(trimmed)?.[0] ? ['function', /^export (?:async )?function\*? ([A-Za-z_$][\w$]*)/.exec(trimmed)[1]] :
			/^export interface ([A-Za-z_$][\w$]*)/.exec(trimmed) ? ['interface', /^export interface ([A-Za-z_$][\w$]*)/.exec(trimmed)[1]] :
			/^export type ([A-Za-z_$][\w$]*)/.exec(trimmed) ? ['type', /^export type ([A-Za-z_$][\w$]*)/.exec(trimmed)[1]] :
			/^export const ([A-Za-z_$][\w$]*)/.exec(trimmed) ? ['const', /^export const ([A-Za-z_$][\w$]*)/.exec(trimmed)[1]] :
			null;

		if (classMatch) {
			className = classMatch[1];
			declarations.push({ kind: 'class', name: className, doc: pendingDoc, group, code: `class ${className}`, line: index + 1 });
			pendingDoc = undefined;
			continue;
		}
		if (methodMatch) {
			declarations.push({ kind: 'method', name: methodMatch[1], doc: pendingDoc, group, code: signatureFrom(lines, index, 'method'), line: index + 1 });
			pendingDoc = undefined;
			continue;
		}
		if (exportKind) {
			declarations.push({ kind: exportKind[0], name: exportKind[1], doc: pendingDoc, group, code: signatureFrom(lines, index, exportKind[0]), line: index + 1 });
			pendingDoc = undefined;
			continue;
		}
		if (trimmed.length > 0 && !trimmed.startsWith('//')) pendingDoc = undefined;
	}
	return declarations;
}

/**
 * Collects a declaration as a reader needs it: a method or function up to the
 * body's opening brace on one line, an interface with its fields, a type or a
 * const up to its semicolon. Comments go, and so does the last `signal`
 * argument every request method has: the page says it once.
 *
 * Parentheses and braces are counted separately, because a signature ends
 * where its parentheses have closed and a `{` or `;` follows — a brace
 * inside the parentheses (an object-literal default) must not end it early,
 * and the body's own braces must not extend it.
 */
function signatureFrom(lines, start, mode) {
	if (mode === 'interface') {
		const end = lines.findIndex((line, index) => index >= start && /\}\s*$/.test(line) && !line.startsWith('\t'));
		return withoutComments(lines.slice(start, end + 1).join('\n'))
			.split('\n')
			.map((line) => line.trimEnd().replace(/\t/g, '  '))
			.filter((line) => line.trim())
			.join('\n')
			.replace(/^export /, '');
	}
	let text = '';
	let parens = 0;
	let braces = 0;
	for (let index = start; index < Math.min(lines.length, start + 60); index += 1) {
		const trimmed = lines[index].trim();
		text += (text ? '\n' : '') + trimmed;
		for (const character of trimmed) {
			if (character === '(' || character === '[') parens += 1;
			if (character === ')' || character === ']') parens -= 1;
			if (character === '{') braces += 1;
			if (character === '}') braces -= 1;
		}
		const endsDeclaration =
			mode === 'method' || mode === 'function'
				? parens === 0 && (/[{;]$/.test(trimmed) || braces < 0)
				: parens === 0 && braces === 0 && /;$/.test(trimmed);
		if (endsDeclaration) break;
	}
	const flat = withoutComments(text)
		.replace(/\s+/g, ' ')
		.replace(/;$/, '')
		.replace(/\s*\{$/, '')
		.replace(/^export /, '')
		.replace(/^async /, '')
		.replace(/\(\s+/g, '(')
		.replace(/,?\s+\)/g, ')')
		.replace(/(?:, )?signal\?: AbortSignal\)/, ')')
		.replace(/= \| /, '= ')
		.trim();
	// A long union reads as a list.
	if (mode !== 'type' || flat.length <= 100) return flat;
	const [name, ...union] = flat.split(/ = | \| (?=\{|')/);
	return [`${name} =`, ...union.map((member) => `  | ${member}`)].join('\n');
}

function withoutComments(text) {
	return text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
}

function renderDeclaration(entry) {
	const lines = ['```ts', entry.code, '```'];
	if (entry.doc) lines.push('', entry.doc);
	return lines.join('\n');
}

async function main() {
	const check = process.argv.includes('--check');
	const pkg = JSON.parse(await readFile(join(sdkDir, 'package.json'), 'utf8'));
	const versionSource = await readFile(join(sdkDir, 'src', 'version.ts'), 'utf8');
	const sdkVersion = /SDK_VERSION = '([^']+)'/.exec(versionSource)?.[1] ?? pkg.version;
	if (sdkVersion !== pkg.version) {
		throw new Error(`sdk-reference: package.json says ${pkg.version} but src/version.ts says ${sdkVersion} — make sdk-version-check owns this`);
	}

	const server = parseSource(await readFile(join(sdkDir, 'src', 'server.ts'), 'utf8'));
	const browser = parseSource(await readFile(join(sdkDir, 'src', 'browser.ts'), 'utf8'));
	// http.ts is no entry point: of what it holds, the page has the error, its
	// problem and the options the client takes.
	const fromHTTP = ['KilasFlowError', 'ProblemDetail', 'TransportOptions'];
	const http = parseSource(await readFile(join(sdkDir, 'src', 'http.ts'), 'utf8')).filter((entry, index, all) => {
		const owner = all.slice(0, index).findLast((earlier) => earlier.kind === 'class')?.name;
		return fromHTTP.includes(entry.kind === 'method' ? owner : entry.name);
	});

	// Methods are grouped under the `// --- Section ---` markers the client
	// class body uses; a class comes with its constructor and the methods no
	// marker covers. The other exports are the module's functions and types.
	const headingOf = (entry) => {
		if (entry.kind === 'method') return entry.group || entry.owner;
		if (entry.kind === 'class') return entry.name;
		return entry.kind === 'function' ? 'Functions' : 'Types';
	};
	const renderModule = (title, subtitle, declarations) => {
		let owner = '';
		const entries = [];
		for (const entry of declarations) {
			if (entry.kind === 'class') owner = entry.name;
			if (entry.name === 'constructor') {
				entries.find((candidate) => candidate.name === owner).code = entry.code.replace('constructor', `new ${owner}`);
				continue;
			}
			// An overloaded method is one entry with each way to call it. The
			// signature with the body comes last and is none of them.
			const previous = entries.at(-1);
			if (entry.kind === 'method' && previous?.name === entry.name) {
				previous.overloads = [...(previous.overloads ?? [previous.code]), entry.code];
				previous.code = previous.overloads.slice(0, -1).join('\n');
				continue;
			}
			entries.push({ ...entry, owner });
		}
		const order = ['Functions', ...new Set(entries.map(headingOf).filter((heading) => heading !== 'Functions' && heading !== 'Types')), 'Types'];
		const lines = [`## ${title}`, '', subtitle, ''];
		for (const heading of order) {
			const members = entries.filter((entry) => headingOf(entry) === heading);
			if (members.length === 0) continue;
			lines.push(`### ${heading}`, '');
			for (const entry of members) {
				if (entry.kind !== 'class') lines.push(`#### \`${entry.name}\``, '');
				lines.push(renderDeclaration(entry), '');
			}
		}
		return lines.join('\n').trimEnd();
	};

	const serverPage = renderModule(
		'Server',
		'Import from `@kilaslab/flow-sdk/server`. The client holds your API key, so never send this module to a browser. Make one client for each key.',
		[...server, ...http]
	);
	const browserPage = renderModule(
		'Browser',
		'Import from `@kilaslab/flow-sdk/browser`. It opens the editor in your page, controls it and follows a run. It needs no API key.',
		browser
	);
	// What each entry point of the package is for; a new one needs its line.
	const purposes = {
		'.': 'Everything, and the types of the API. Not for a browser.',
		'./server': 'Your server: the client for the API.',
		'./browser': 'Your page: the embedded editor and the events of a run.'
	};
	const entryRows = Object.keys(pkg.exports ?? {}).map((subpath) => {
		if (!purposes[subpath]) throw new Error(`sdk-reference: sdk/package.json exports ${subpath}, which scripts/generate-sdk-reference.mjs has no line for`);
		return `| \`@kilaslab/flow-sdk${subpath.replace(/^\./, '')}\` | ${purposes[subpath]} |`;
	}).join('\n');

	const counted = (declarations, kind) => declarations.filter((entry) => entry.kind === kind).length;
	const page = `---
title: SDK reference
description: "Every method, function and type of @kilaslab/flow-sdk."
---

<!-- Generated from sdk/src and sdk/package.json by scripts/generate-sdk-reference.mjs. Do not edit by hand. -->

This is version ${sdkVersion}. The [JavaScript SDK guide](/guides/sdk/) shows how to install and use it.

| Import | For |
| --- | --- |
${entryRows}

A method that sends a request also takes an \`AbortSignal\` as its last argument. The signatures below leave it out.

${serverPage}

${browserPage}
`;

	if (!check) {
		await writeFile(pagePath, page);
		console.log(`sdk-reference: wrote ${pagePath} (SDK ${sdkVersion}, ${counted(server, 'method')} client methods, ${counted(server, 'function') + counted(browser, 'function')} exported functions)`);
		return;
	}
	let committed;
	try {
		committed = await readFile(pagePath, 'utf8');
	} catch {
		throw new Error('sdk-reference: reference/sdk.md is missing. Run `node scripts/generate-sdk-reference.mjs` and commit the result.');
	}
	if (committed !== page) {
		throw new Error('sdk-reference: reference/sdk.md is stale. Run `node scripts/generate-sdk-reference.mjs` and commit the result.');
	}
	console.log(`sdk-reference: reference/sdk.md fresh (SDK ${sdkVersion}, ${counted(server, 'method')} client methods)`);
}

try {
	await main();
} catch (error) {
	console.error(error.message);
	process.exit(1);
}
