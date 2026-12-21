/**
 * A component wrapper (`@kilaslab/flow-react`, `@kilaslab/flow-vue` or
 * `@kilaslab/flow-svelte`), checked the way a consumer receives it.
 *
 *   node sdk/scripts/check-wrapper-package.mjs <flow-react|flow-vue|flow-svelte> [--keep]
 *
 * The wrappers' own `pnpm check` resolves `@kilaslab/flow-sdk` through
 * `link:../sdk` and their sources under `moduleResolution: bundler`; neither is
 * what a host gets. So this packs the wrapper and the SDK, unpacks both into
 * `node_modules` of a scratch project outside the repository, links the
 * framework (and its types) from the wrapper's own install, and then:
 *
 *   - holds the tarball's file list to the same allowlist as the SDK's
 *     (`packProblems`), plus every `exports` target;
 *   - holds the manifest to the SDK's coordinates and the wrapper's peer rules
 *     (`manifestProblems`, `wrapperSdkProblems`);
 *   - typechecks a consumer importing the package root under `bundler`,
 *     `node16` and `nodenext`, which is where a relative import that lost its
 *     `.js` extension fails (TS2835) while `bundler` stays green;
 *   - imports the package at runtime in Node and checks the two components.
 *
 * A Svelte package ships `.svelte` sources for the host's compiler, so Node
 * cannot import it raw. For `flow-svelte` the last step is instead: compile
 * every shipped `.svelte` component and `.svelte.js` module with the
 * consumer's `svelte/compiler` (client and server), and run `svelte-check` on
 * a consumer `.svelte` component that uses both components, typed callbacks
 * and `bind:this`, besides the `.ts` typecheck above.
 *
 * Offline by construction: nothing is fetched. The framework comes from the
 * wrapper's node_modules (so `pnpm install` in the wrapper is a prerequisite,
 * as for `make wrappers-check`), and the SDK is the packed tree, so sdk/dist
 * must be built first (`make sdk-build`); the wrapper's `prepack` builds the
 * wrapper itself.
 *
 * Every phase runs and all failures are reported before exiting 1, as in
 * check-package.mjs, except that a failed unpack skips the phases that need it.
 */
import { existsSync } from 'node:fs';
import { mkdir, mkdtemp, readdir, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

import { packSdk, run } from './lib/pack.mjs';
import {
	RELEASE_PACKAGES,
	manifestProblems,
	packProblems,
	readCanonicalSource,
	wrapperSdkProblems
} from './lib/release.mjs';

const sdkDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const repoDir = resolve(sdkDir, '..');

const usage = 'usage: node sdk/scripts/check-wrapper-package.mjs <flow-react|flow-vue|flow-svelte> [--keep]';

/**
 * Per framework: what the consumer imports and asserts, and which installed
 * packages the scratch project borrows from the wrapper's node_modules.
 * The unreleased-SDK rule is left out here on purpose: it is about the moment
 * of release (it is in `release.mjs facts`), while this check runs on every
 * CI build, where main carries unreleased SDK work as a matter of course.
 */
const FRAMEWORKS = {
	react: {
		borrow: ['react', '@types/react'],
		consumer: [
			"import { KilasFlowDatastore, KilasFlowEditor, KilasFlowExecutions } from '@kilaslab/flow-react';",
			"import type { DatastoreCallbacks, EmbedCallbacks, KilasFlowDatastoreHandle, KilasFlowDatastoreProps, KilasFlowEditorHandle, KilasFlowEditorProps, KilasFlowExecutionsProps, SessionRefresher } from '@kilaslab/flow-react';",
			"import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';",
			'',
			'declare const session: EmbedSessionHandle;',
			'const refresh: SessionRefresher = async () => session;',
			"const callbacks: EmbedCallbacks = { onWorkflowSaved: (event) => console.log(event.revision) };",
			"const editorProps: KilasFlowEditorProps = { baseUrl: 'https://flows.example', session, refreshSession: refresh, ...callbacks };",
			"const runsProps: KilasFlowExecutionsProps = { baseUrl: 'https://flows.example', session, filters: { status: 'failed' } };",
			"const gridCallbacks: DatastoreCallbacks = { onRowsChanged: (event) => console.log(event.change, event.count) };",
			"const gridProps: KilasFlowDatastoreProps = { baseUrl: 'https://flows.example', session, refreshSession: refresh, ...gridCallbacks };",
			'const editor: typeof KilasFlowEditor = KilasFlowEditor;',
			'const runs: typeof KilasFlowExecutions = KilasFlowExecutions;',
			'const grid: typeof KilasFlowDatastore = KilasFlowDatastore;',
			'let handle: KilasFlowEditorHandle | null = null;',
			'let gridHandle: KilasFlowDatastoreHandle | null = null;',
			'',
			'// @ts-expect-error the exports map must block deep imports',
			"import type {} from '@kilaslab/flow-react/dist/react.js';",
			'',
			'export { editor, editorProps, grid, gridHandle, gridProps, handle, runs, runsProps };',
			''
		],
		runtimeNames: ['KilasFlowDatastore', 'KilasFlowEditor', 'KilasFlowExecutions'],
		// A React Server Component tree (the Next.js App Router) may import only
		// a module that declares itself a client module; without the directive
		// the components fail there with "useRef only works in Client Components".
		clientModules: ['dist/index.js', 'dist/react.js']
	},
	vue: {
		borrow: ['vue'],
		consumer: [
			"import { KilasFlowDatastore, KilasFlowEditor, KilasFlowExecutions } from '@kilaslab/flow-vue';",
			"import type { DatastoreCallbacks, EmbedCallbacks, KilasFlowDatastoreExposed, KilasFlowEditorExposed, SessionRefresher } from '@kilaslab/flow-vue';",
			"import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';",
			"import { defineComponent, h } from 'vue';",
			'',
			'declare const session: EmbedSessionHandle;',
			'const refresh: SessionRefresher = async () => session;',
			"const callbacks: EmbedCallbacks = { onWorkflowSaved: (event) => console.log(event.revision) };",
			'const Host = defineComponent({',
			"	setup: () => () => [h(KilasFlowEditor, { baseUrl: 'https://flows.example', session, refreshSession: refresh }), h(KilasFlowExecutions, { baseUrl: 'https://flows.example', session }), h(KilasFlowDatastore, { baseUrl: 'https://flows.example', session })]",
			'});',
			"const gridCallbacks: DatastoreCallbacks = { onRowsChanged: (event) => console.log(event.change, event.count) };",
			'let exposed: KilasFlowEditorExposed | null = null;',
			'let gridExposed: KilasFlowDatastoreExposed | null = null;',
			'',
			'// @ts-expect-error the exports map must block deep imports',
			"import type {} from '@kilaslab/flow-vue/dist/vue.js';",
			'',
			'export { Host, callbacks, exposed, gridCallbacks, gridExposed };',
			''
		],
		runtimeNames: ['KilasFlowDatastore', 'KilasFlowEditor', 'KilasFlowExecutions']
	},
	svelte: {
		// svelte-check and its dependencies resolve from their real paths in the
		// wrapper's pnpm store, so the symlink is enough.
		borrow: ['svelte', 'svelte-check'],
		// `bundler` only. svelte-package's declarations import `./X.svelte`,
		// which TypeScript resolves to `X.svelte.d.ts` under `bundler` but not
		// under node16/nodenext (there a component would quietly type as any).
		// A Svelte host compiles through Vite or SvelteKit, whose tsconfig is
		// `bundler`, so that is the consumer this checks; svelte-check below
		// covers the `.svelte` side.
		typecheckVariants: [{ slug: 'bundler', module: 'ESNext', moduleResolution: 'bundler' }],
		consumer: [
			"import { KilasFlowDatastore, KilasFlowEditor, KilasFlowExecutions } from '@kilaslab/flow-svelte';",
			"import type { DatastoreCallbacks, EmbedCallbacks, KilasFlowDatastoreHandle, KilasFlowDatastoreProps, KilasFlowEditorHandle, KilasFlowEditorProps, KilasFlowExecutionsProps, SessionRefresher } from '@kilaslab/flow-svelte';",
			"import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';",
			"import type { ComponentProps } from 'svelte';",
			'',
			'declare const session: EmbedSessionHandle;',
			'const refresh: SessionRefresher = async () => session;',
			"const callbacks: EmbedCallbacks = { onWorkflowSaved: (event) => console.log(event.revision) };",
			"const editorProps: ComponentProps<typeof KilasFlowEditor> = { baseUrl: 'https://flows.example', session, refreshSession: refresh, ...callbacks };",
			"const runsProps: ComponentProps<typeof KilasFlowExecutions> = { baseUrl: 'https://flows.example', session, filters: { status: 'failed' } };",
			"const gridCallbacks: DatastoreCallbacks = { onRowsChanged: (event) => console.log(event.change, event.count) };",
			"const gridProps: ComponentProps<typeof KilasFlowDatastore> = { baseUrl: 'https://flows.example', session, refreshSession: refresh, ...gridCallbacks };",
			'const sameEditor: KilasFlowEditorProps = editorProps;',
			'const sameRuns: KilasFlowExecutionsProps = runsProps;',
			'const sameGrid: KilasFlowDatastoreProps = gridProps;',
			'let handle: KilasFlowEditorHandle | null = null;',
			'let gridHandle: KilasFlowDatastoreHandle | null = null;',
			'',
			'// @ts-expect-error the exports map must block deep imports',
			"import type {} from '@kilaslab/flow-svelte/dist/frame.svelte.js';",
			'',
			'export { editorProps, gridHandle, gridProps, handle, runsProps, sameEditor, sameGrid, sameRuns };',
			''
		],
		// A host component, checked by svelte-check under the consumer's tsconfig.
		component: [
			'<script lang="ts">',
			"	import { KilasFlowDatastore, KilasFlowEditor, KilasFlowExecutions, type EmbedSessionHandle, type SessionRefresher } from '@kilaslab/flow-svelte';",
			'',
			'	let { session, tableSession }: { session: EmbedSessionHandle; tableSession: EmbedSessionHandle } = $props();',
			'	let editor: KilasFlowEditor | undefined = $state();',
			'	let grid: KilasFlowDatastore | undefined = $state();',
			"	const refresh: SessionRefresher = () => fetch('/api/embed-session', { method: 'POST' }).then((r) => r.json());",
			'	const save = async () => {',
			'		const result = await editor?.save();',
			'		if (result?.ok) console.log(result.revision);',
			'	};',
			'</script>',
			'',
			'<button onclick={save}>Save</button>',
			'<KilasFlowEditor',
			'	bind:this={editor}',
			'	baseUrl="https://flows.example"',
			'	{session}',
			'	refreshSession={refresh}',
			'	onWorkflowSaved={(event) => console.log(event.revision)}',
			'	onError={(error) => console.error(error.message)}',
			'	style="height: 640px"',
			'/>',
			'<KilasFlowExecutions baseUrl="https://flows.example" {session} filters={{ status: \'failed\' }} onExecutionSelected={(event) => console.log(event.executionId)} />',
			'<button onclick={() => grid?.refresh()}>Reload table</button>',
			'<KilasFlowDatastore bind:this={grid} baseUrl="https://flows.example" session={tableSession} onRowsChanged={(event) => console.log(event.change, event.count)} />',
			''
		],
		runtimeNames: ['KilasFlowDatastore', 'KilasFlowEditor', 'KilasFlowExecutions']
	}
};

const typecheckVariants = [
	{ slug: 'bundler', module: 'ESNext', moduleResolution: 'bundler' },
	{ slug: 'node16', module: 'node16', moduleResolution: 'node16' },
	{ slug: 'nodenext', module: 'nodenext', moduleResolution: 'nodenext' }
];

async function unpack(tarball, into) {
	await mkdir(into, { recursive: true });
	await run('tar', ['-xzf', tarball, '-C', into, '--strip-components=1']);
}

/** Every file under `dir`, relative to it. */
async function walk(dir, prefix = '') {
	const out = [];
	for (const entry of await readdir(join(dir, prefix), { withFileTypes: true })) {
		const path = prefix ? `${prefix}/${entry.name}` : entry.name;
		if (entry.isDirectory()) out.push(...(await walk(dir, path)));
		else out.push(path);
	}
	return out;
}

/**
 * The Svelte package's consumer steps, in place of the Node runtime import: a
 * `.svelte` file is compiled by the host's bundler, so the check is that the
 * consumer's compiler takes every shipped component and rune module without
 * an error or a warning, and that svelte-check accepts a host component.
 */
async function svelteSteps(step, scratch, pkg, framework) {
	const installed = join(scratch, 'node_modules', ...pkg.name.split('/'));

	await step('svelte compile (client and server)', async () => {
		const manifest = JSON.parse(await readFile(join(installed, 'package.json'), 'utf8'));
		const entry = manifest.exports?.['.']?.svelte;
		if (typeof entry !== 'string') throw new Error('exports["."].svelte is missing');
		const source = [
			"import { readFile } from 'node:fs/promises';",
			"import { compile, compileModule } from 'svelte/compiler';",
			`const root = ${JSON.stringify(installed)};`,
			`const files = ${JSON.stringify((await walk(join(installed, 'dist'))).map((path) => `dist/${path}`))};`,
			'const problems = [];',
			'let compiled = 0;',
			'for (const file of files) {',
			"	const isComponent = file.endsWith('.svelte');",
			"	const isModule = /\\.svelte\\.js$/.test(file);",
			'	if (!isComponent && !isModule) continue;',
			"	const code = await readFile(root + '/' + file, 'utf8');",
			"	for (const generate of ['client', 'server']) {",
			'		try {',
			'			const result = isComponent',
			'				? compile(code, { filename: file, generate, runes: true })',
			'				: compileModule(code, { filename: file, generate });',
			"			for (const warning of result.warnings) problems.push(`${file} (${generate}): ${warning.code}: ${warning.message}`);",
			'			compiled += 1;',
			'		} catch (error) {',
			"			problems.push(`${file} (${generate}): ${error.message}`);",
			'		}',
			'	}',
			'}',
			"if (compiled === 0) problems.push('no .svelte component or .svelte.js module in dist/');",
			"if (problems.length > 0) { console.error(problems.join('\\n')); process.exit(1); }",
			"console.log(`compiled ${compiled / 2} file(s) for client and server`);",
			''
		].join('\n');
		const { stdout } = await run(process.execPath, ['--input-type=module', '-e', source], { cwd: scratch });
		console.log(String(stdout).trim());
		const index = await readFile(join(installed, entry), 'utf8');
		for (const name of framework.runtimeNames) {
			if (!new RegExp(`\\bas ${name}\\b`).test(index)) throw new Error(`${entry} does not export ${name}`);
		}
	});

	await step('svelte-check a host component', async () => {
		const config = {
			compilerOptions: {
				target: 'ES2022',
				module: 'ESNext',
				moduleResolution: 'bundler',
				lib: ['ES2022', 'DOM', 'DOM.Iterable'],
				strict: true,
				skipLibCheck: true,
				noEmit: true,
				verbatimModuleSyntax: true,
				types: []
			},
			files: ['App.svelte']
		};
		await writeFile(join(scratch, 'tsconfig.svelte.json'), `${JSON.stringify(config, null, 2)}\n`);
		const cli = join(scratch, 'node_modules', 'svelte-check', 'bin', 'svelte-check');
		const { stdout } = await run(
			process.execPath,
			[cli, '--tsconfig', './tsconfig.svelte.json', '--fail-on-warnings', '--output', 'human'],
			{ cwd: scratch }
		);
		console.log(String(stdout).trim().split('\n').at(-1));
	});
}

async function main() {
	const args = process.argv.slice(2);
	const keep = args.includes('--keep');
	const key = args.find((arg) => !arg.startsWith('--'));
	const pkg = RELEASE_PACKAGES[key];
	if (!pkg || pkg.framework === null) {
		console.error(usage);
		return 1;
	}
	const framework = FRAMEWORKS[pkg.framework];
	const wrapperDir = join(repoDir, pkg.dir);
	const wrapperModules = join(wrapperDir, 'node_modules');

	const tscPath = join(wrapperModules, 'typescript', 'lib', 'tsc.js');
	if (!existsSync(tscPath)) {
		console.error(`${pkg.dir}/node_modules/typescript is missing. Run \`pnpm install\` in ${pkg.dir}/ first.`);
		return 1;
	}
	if (!existsSync(join(sdkDir, 'dist', 'browser.js'))) {
		console.error('sdk/dist is missing. Run `make sdk-build` first: the wrapper is checked against the packed SDK.');
		return 1;
	}

	const [manifest, sdkManifest, coordinates] = await Promise.all([
		readFile(join(wrapperDir, 'package.json'), 'utf8').then(JSON.parse),
		readFile(join(sdkDir, 'package.json'), 'utf8').then(JSON.parse),
		readFile(join(repoDir, 'scripts', 'check-coordinates.sh'), 'utf8')
	]);

	const scratch = await mkdtemp(join(tmpdir(), `kilasflow-${pkg.key}-package-`));
	if (scratch.startsWith(repoDir + sep)) {
		await rm(scratch, { recursive: true, force: true });
		console.error(`the scratch project must live outside the repository, got ${scratch}`);
		return 1;
	}

	const failures = [];
	let blocker = null;
	const step = async (name, body) => {
		if (blocker !== null) {
			failures.push(`${name}: not run, ${blocker}`);
			console.error(`SKIP ${name}: ${blocker}`);
			return false;
		}
		try {
			await body();
			console.log(`ok   ${name}`);
			return true;
		} catch (error) {
			const detail = error instanceof Error ? error.message : String(error);
			failures.push(`${name}: ${detail}`);
			console.error(`FAIL ${name}\n${detail}`);
			return false;
		}
	};

	try {
		console.log(`scratch: ${scratch}`);

		await step('manifest', async () => {
			const problems = [
				...manifestProblems(manifest, readCanonicalSource(coordinates), pkg),
				// The release-moment rule about unreleased SDK work is `facts`'s
				// alone; see FRAMEWORKS above.
				...wrapperSdkProblems(manifest, pkg, sdkManifest.version, '')
			];
			if (problems.length > 0) throw new Error(problems.join('\n'));
		});

		let wrapperTarball = null;
		let sdkTarball = null;
		const packed = await step('pack', async () => {
			const wrapper = await packSdk({ sdkDir: wrapperDir, dest: join(scratch, 'pack') });
			const sdk = await packSdk({ sdkDir, dest: join(scratch, 'pack') });
			wrapperTarball = wrapper.tarball;
			sdkTarball = sdk.tarball;
			console.log(`packed ${wrapper.name}@${wrapper.version} and ${sdk.name}@${sdk.version}`);
			const sorted = wrapper.files.map((path) => path.replace(/^package\//, '')).sort();
			console.log(`files (${sorted.length}):\n${sorted.map((path) => `  ${path}`).join('\n')}`);
			const problems = packProblems(wrapper.files, manifest, pkg);
			if (problems.length > 0) throw new Error(problems.join('\n'));
		});
		if (!packed && wrapperTarball === null) blocker = 'nothing was packed';

		const unpacked = await step('unpack into the scratch project', async () => {
			const modules = join(scratch, 'node_modules');
			await unpack(wrapperTarball, join(modules, ...pkg.name.split('/')));
			await unpack(sdkTarball, join(modules, '@kilaslab', 'flow-sdk'));
			for (const name of framework.borrow) {
				const from = join(wrapperModules, ...name.split('/'));
				if (!existsSync(from)) throw new Error(`${pkg.dir}/node_modules/${name} is missing; run pnpm install in ${pkg.dir}/`);
				const to = join(modules, ...name.split('/'));
				await mkdir(dirname(to), { recursive: true });
				await symlink(from, to, 'dir');
			}
			await writeFile(
				join(scratch, 'package.json'),
				`${JSON.stringify({ name: `kilasflow-${pkg.key}-consumer`, version: '0.0.0', private: true, type: 'module' }, null, 2)}\n`
			);
			await writeFile(join(scratch, 'use.ts'), framework.consumer.join('\n'));
			if (framework.component) await writeFile(join(scratch, 'App.svelte'), framework.component.join('\n'));
		});
		if (!unpacked) blocker = 'the scratch project could not be assembled';

		for (const variant of framework.typecheckVariants ?? typecheckVariants) {
			await step(`typecheck (${variant.slug})`, async () => {
				const config = {
					compilerOptions: {
						target: 'ES2022',
						module: variant.module,
						moduleResolution: variant.moduleResolution,
						lib: ['ES2022', 'DOM', 'DOM.Iterable'],
						strict: true,
						// The framework's own declarations are not this package's to
						// fix; the wrapper's and the SDK's are still checked through
						// every type the consumer touches.
						skipLibCheck: true,
						noEmit: true,
						types: []
					},
					files: ['use.ts']
				};
				const configPath = join(scratch, `tsconfig.${variant.slug}.json`);
				await writeFile(configPath, `${JSON.stringify(config, null, 2)}\n`);
				await run(process.execPath, [tscPath, '-p', configPath], { cwd: scratch });
			});
		}

		if (framework.clientModules) {
			await step('client module directive', async () => {
				const installed = join(scratch, 'node_modules', ...pkg.name.split('/'));
				const missing = [];
				for (const file of framework.clientModules) {
					const source = await readFile(join(installed, file), 'utf8');
					if (!/^['"]use client['"];?\s*$/.test(source.split('\n')[0] ?? '')) missing.push(file);
				}
				if (missing.length > 0) {
					throw new Error(`${missing.join(', ')} must open with 'use client' so a React Server Component tree can import the components`);
				}
			});
		}

		if (pkg.framework === 'svelte') await svelteSteps(step, scratch, pkg, framework);
		else await step('runtime import', async () => {
			const source = [
				`const mod = await import(${JSON.stringify(pkg.name)});`,
				`for (const name of ${JSON.stringify(framework.runtimeNames)}) {`,
				`	if (!mod[name]) throw new Error(${JSON.stringify(pkg.name)} + ' does not export ' + name);`,
				'}',
				`console.log(${JSON.stringify(`${pkg.name} imports: `)} + Object.keys(mod).sort().join(', '));`,
				''
			].join('\n');
			const { stdout } = await run(process.execPath, ['--input-type=module', '-e', source], { cwd: scratch });
			console.log(String(stdout).trim());
		});
	} catch (error) {
		failures.push(`check-wrapper-package: ${error instanceof Error ? error.message : String(error)}`);
	} finally {
		if (keep) console.log(`kept ${scratch}`);
		else await rm(scratch, { recursive: true, force: true });
	}

	if (failures.length > 0) {
		console.error(`\n${failures.length} failure(s):\n${failures.map((failure) => `  ${failure}`).join('\n')}`);
		return 1;
	}
	return 0;
}

main()
	.then((code) => {
		process.exitCode = code;
	})
	.catch((error) => {
		console.error(error);
		process.exitCode = 1;
	});
