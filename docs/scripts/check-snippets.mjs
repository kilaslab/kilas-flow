/**
 * Fails when a code block in the documentation stops matching the product.
 *
 * Three checks, by how much a page promises (`make docs-snippets-check`):
 *
 * - Fully verified pages (`verifiedPages`): every block must be accounted for.
 *   A `js`/`ts` block is type-checked against the SDK's own sources, so a
 *   renamed method or a field the API does not take is a build failure. A block
 *   marked `<!-- snippet: source <file> -->` must appear in that file line for
 *   line. Commands and JSON documents must carry an e2e id; the Playwright
 *   specs run those, and fail on an id they do not know.
 * - Every other hand-written page, and the SDK's README: each `js`/`ts` block
 *   must parse. Those pages quote fragments with free names, so they are not
 *   type-checked, but a block that lost its closing bracket is caught. The
 *   generated `reference/` pages are left out: their blocks are signatures, not
 *   statements, and their own generators' drift checks guard them.
 *
 * TypeScript is the SDK's own copy (`sdk/node_modules`), so this needs
 * `pnpm install` in `sdk/` and nothing else.
 */
import { mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { parseSnippets, unverifiedSnippets } from './snippets.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const repoDir = resolve(here, '..', '..');
const sdkDir = join(repoDir, 'sdk');
const contentDir = join(repoDir, 'docs', 'src', 'content', 'docs');
const generatedDir = join(contentDir, 'reference');

/**
 * The pages whose every block is verified. The e2e specs name the same pages,
 * except embed-in-your-saas, whose blocks are all excerpts compared here.
 */
const verifiedPages = [
	'docs/src/content/docs/guides/embed-in-your-saas.md',
	'docs/src/content/docs/guides/embed-quickstart.md',
	'docs/src/content/docs/guides/saas-playbook.md',
	'docs/src/content/docs/start/first-workflow.md'
];

/** Files outside the docs site whose code blocks must at least parse. */
const extraSyntaxFiles = ['sdk/README.md', 'sdk-chat/README.md'];

const ts = createRequire(join(sdkDir, 'package.json'))('typescript');

async function markdownFiles(dir) {
	const found = [];
	for (const entry of await readdir(dir, { withFileTypes: true })) {
		const path = join(dir, entry.name);
		if (entry.isDirectory()) {
			if (path !== generatedDir) found.push(...(await markdownFiles(path)));
		} else if (/\.mdx?$/.test(entry.name)) found.push(path);
	}
	return found;
}

const isCode = (snippet) => snippet.lang === 'js' || snippet.lang === 'ts';

/** `needle` as a run of consecutive lines of `haystack`, indentation ignored. */
function containsLines(haystack, needle) {
	const lines = haystack.split('\n').map((line) => line.trim());
	const wanted = needle.split('\n').map((line) => line.trim());
	for (let start = 0; start + wanted.length <= lines.length; start += 1) {
		if (wanted.every((line, offset) => lines[start + offset] === line)) return true;
	}
	return false;
}

/** Syntax errors of one block, as `file:line: message`. */
function syntaxProblems(file, snippet) {
	const { diagnostics = [] } = ts.transpileModule(snippet.code, {
		reportDiagnostics: true,
		compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 }
	});
	return diagnostics.map((diagnostic) => {
		const { line } = diagnostic.file.getLineAndCharacterOfPosition(diagnostic.start ?? 0);
		return `${file}:${snippet.line + line}: ${ts.flattenDiagnosticMessageText(diagnostic.messageText, ' ')}`;
	});
}

/**
 * Type-checks the given blocks as one program: each block is a module of its
 * own, the SDK's entry points resolve to its sources, and the names a page
 * leaves free are declared in `snippet-globals.d.ts`.
 */
async function typeProblems(blocks) {
	if (blocks.length === 0) return [];
	const scratch = await mkdtemp(join(tmpdir(), 'kilasflow-doc-snippets-'));
	try {
		const origin = new Map();
		for (const [index, { file, snippet }] of blocks.entries()) {
			const path = join(scratch, `snippet-${index}.ts`);
			await writeFile(path, snippet.code + '\n');
			origin.set(path, { file, snippet });
		}
		const program = ts.createProgram([...origin.keys(), join(here, 'snippet-globals.d.ts')], {
			noEmit: true,
			strict: true,
			target: ts.ScriptTarget.ES2022,
			module: ts.ModuleKind.ESNext,
			moduleResolution: ts.ModuleResolutionKind.Bundler,
			// A block with no import is still a module, so two blocks may both
			// declare `client` and a block may shadow a declared global.
			moduleDetection: ts.ModuleDetectionKind.Force,
			lib: ['lib.es2022.d.ts', 'lib.dom.d.ts', 'lib.dom.iterable.d.ts'],
			types: [],
			skipLibCheck: true,
			paths: {
				'@kilaslab/flow-sdk': [join(sdkDir, 'src', 'index.ts')],
				'@kilaslab/flow-sdk/server': [join(sdkDir, 'src', 'server.ts')],
				'@kilaslab/flow-sdk/browser': [join(sdkDir, 'src', 'browser.ts')]
			}
		});
		return ts.getPreEmitDiagnostics(program).map((diagnostic) => {
			const message = ts.flattenDiagnosticMessageText(diagnostic.messageText, ' ');
			const from = diagnostic.file && origin.get(resolve(diagnostic.file.fileName));
			if (!from) return `${diagnostic.file?.fileName ?? 'typescript'}: ${message}`;
			const { line } = diagnostic.file.getLineAndCharacterOfPosition(diagnostic.start ?? 0);
			return `${from.file}:${from.snippet.line + line}: ${message}`;
		});
	} finally {
		await rm(scratch, { recursive: true, force: true });
	}
}

async function main() {
	const problems = [];
	const typed = [];
	let parsed = 0;
	let compared = 0;

	const files = [
		...(await markdownFiles(contentDir)).map((path) => relative(repoDir, path)),
		...extraSyntaxFiles
	].sort();
	for (const page of verifiedPages) {
		if (!files.includes(page)) problems.push(`${page}: listed as a verified page, but the file is missing`);
	}

	for (const file of files) {
		const snippets = parseSnippets(await readFile(join(repoDir, file), 'utf8'));
		const verified = verifiedPages.includes(file);
		if (verified) problems.push(...unverifiedSnippets(snippets).map((problem) => `${file}: ${problem}`));
		for (const snippet of snippets) {
			if (snippet.kind === 'source') {
				compared += 1;
				const source = await readFile(join(repoDir, snippet.target), 'utf8').catch(() => null);
				if (source === null) problems.push(`${file}:${snippet.line}: the source ${snippet.target} does not exist`);
				else if (!containsLines(source, snippet.code)) {
					problems.push(`${file}:${snippet.line}: this block is no longer in ${snippet.target} line for line`);
				}
			} else if (isCode(snippet) && verified) {
				typed.push({ file, snippet });
			} else if (isCode(snippet)) {
				parsed += 1;
				problems.push(...syntaxProblems(file, snippet));
			}
		}
	}
	problems.push(...(await typeProblems(typed)));

	if (problems.length > 0) {
		console.error(problems.join('\n'));
		console.error(`\n${problems.length} problem(s) in documentation code blocks`);
		return 1;
	}
	console.log(
		`documentation code blocks: ${typed.length} type-checked, ${compared} compared with their source, ${parsed} parsed`
	);
	return 0;
}

process.exitCode = await main();
