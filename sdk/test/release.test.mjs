/**
 * Release rules, as tests.
 *
 * The rules that decide whether a tag may publish, which files may ship and
 * whether the manifest describes the right project are pure functions in
 * `scripts/lib/release.mjs`, so they can be exercised here without a registry
 * and without ceremony. JavaScript, not TypeScript, for the same reason as
 * version.test.mjs: the SDK typechecks under `moduleResolution: bundler` with
 * no node types, so a TypeScript test cannot read files.
 *
 * The canonical source URL is read out of scripts/check-coordinates.sh through
 * the same helper the release CLI uses, so there is one place to change it.
 */
import { execFile } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { chmod, mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';

import {
	RELEASE_PACKAGES,
	caretSatisfies,
	changelogProblems,
	distTagFor,
	manifestProblems,
	npmSupportsTrustedPublishing,
	packProblems,
	parseReleaseTag,
	parseSdkTag,
	publishContextProblems,
	readCanonicalSource,
	releasePackageForTag,
	wrapperSdkProblems
} from '../scripts/lib/release.mjs';

const sdkDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const repoDir = join(sdkDir, '..');

async function readJson(path) {
	return JSON.parse(await readFile(path, 'utf8'));
}

const manifest = await readJson(join(sdkDir, 'package.json'));
const canonicalSource = readCanonicalSource(
	await readFile(join(repoDir, 'scripts', 'check-coordinates.sh'), 'utf8')
);
// Read once at the top: a describe body is synchronous.
const realChangelog = await readFile(join(sdkDir, 'CHANGELOG.md'), 'utf8');

describe('sdk release tag', () => {
	it('parses sdk-v0.1.0 into version 0.1.0', () => {
		expect(parseSdkTag('sdk-v0.1.0')).toEqual({ version: '0.1.0', prerelease: null });
	});

	it('marks sdk-v0.2.0-rc.1 as a prerelease with dist-tag next', () => {
		expect(parseSdkTag('sdk-v0.2.0-rc.1')).toEqual({ version: '0.2.0-rc.1', prerelease: 'rc.1' });
		expect(distTagFor('0.2.0-rc.1')).toBe('next');
		expect(distTagFor('0.1.0')).toBe('latest');
	});

	it.each(['v0.1.0', 'sdk-v0.1', 'sdk-v01.2.3', 'sdk-v0.1.0+build', "sdk-v0.1.0'; rm -rf", 'sdk-v', ''])(
		'rejects everything that is not sdk-vMAJOR.MINOR.PATCH[-pre]: %s',
		(ref) => {
			expect(() => parseSdkTag(ref)).toThrow(`cannot parse release tag "${ref}"`);
		}
	);
});

describe('publish context', () => {
	const releaseRef = `sdk-v${manifest.version}`;
	const insideActions = {
		GITHUB_ACTIONS: 'true',
		GITHUB_EVENT_NAME: 'push',
		GITHUB_REF_TYPE: 'tag',
		GITHUB_REF_NAME: releaseRef
	};

	it('accepts exactly a push of the matching tag inside Actions', () => {
		expect(publishContextProblems(insideActions, manifest)).toEqual([]);
		// "Exactly": a longer ref that merely starts with the release tag is not it.
		expect(publishContextProblems({ ...insideActions, GITHUB_REF_NAME: `${releaseRef}-rc.1` }, manifest)).not.toEqual([]);
	});

	it('refuses a laptop (no GITHUB_ACTIONS)', () => {
		const problems = publishContextProblems({}, manifest).join('\n');
		expect(problems).toContain('GITHUB_ACTIONS');
	});

	it('refuses a branch build', () => {
		const problems = publishContextProblems(
			{ ...insideActions, GITHUB_REF_TYPE: 'branch', GITHUB_REF_NAME: 'main' },
			manifest
		).join('\n');
		expect(problems).toContain('not a tag build');
	});

	it('refuses a tag for another version', () => {
		const problems = publishContextProblems({ ...insideActions, GITHUB_REF_NAME: 'sdk-v0.1.1' }, manifest).join('\n');
		expect(problems).toContain(`is not the release tag ${releaseRef}`);
	});

	it('refuses the image tag namespace (v0.1.0)', () => {
		const problems = publishContextProblems({ ...insideActions, GITHUB_REF_NAME: 'v0.1.0' }, manifest).join('\n');
		expect(problems).toContain('is an image tag');
	});

	it.each(['pull_request', 'workflow_dispatch'])('refuses the %s event', (event) => {
		const problems = publishContextProblems({ ...insideActions, GITHUB_EVENT_NAME: event }, manifest).join('\n');
		expect(problems).toContain(`GITHUB_EVENT_NAME`);
		expect(problems).toContain(event);
	});
});

describe('changelog', () => {
	it('the real CHANGELOG has exactly one entry for the manifest version', () => {
		expect(changelogProblems(realChangelog, manifest.version)).toEqual([]);
	});

	it('every bullet of every entry states Additive, Fix or Breaking', () => {
		const twoEntries = [
			'## 2.0.0',
			'',
			'- **Breaking**: drops Node 18',
			'',
			'## 1.1.0',
			'',
			'- **Fix**: correct the retry count',
			'',
			'## Unreleased',
			'',
			'prose is not a bullet',
			''
		].join('\n');
		expect(changelogProblems(twoEntries, '2.0.0')).toEqual([]);
		// The rule is checked on every release section, not only the tagged one.
		const oldEntryUnlabelled = twoEntries.replace('- **Fix**: correct the retry count', '- correct the retry count');
		expect(changelogProblems(oldEntryUnlabelled, '2.0.0').join('\n')).toContain('is not labelled');
		expect(changelogProblems(realChangelog, manifest.version)).toEqual([]);
	});

	it.each([
		['missing heading', ['## 0.2.0', '', '- **Additive**: later work', ''].join('\n'), 'exactly one'],
		[
			'duplicate heading',
			['## 0.1.0', '', '- **Additive**: a', '', '## 0.1.0', '', '- **Additive**: b', ''].join('\n'),
			'found 2'
		],
		['empty entry', ['## 0.1.0', '', '## 0.2.0', '', '- **Additive**: later', ''].join('\n'), 'has no bullets'],
		['unlabeled bullet', ['## 0.1.0', '', '- the first release', ''].join('\n'), 'is not labelled'],
		['**Changed** label', ['## 0.1.0', '', '- **Changed**: everything', ''].join('\n'), '**Changed**']
	])('rejects a changelog with a %s', (name, text, reason) => {
		expect(changelogProblems(text, '0.1.0').join('\n')).toContain(reason);
	});
});

/**
 * README.md and CHANGELOG.md are baked into the immutable tarball, so they ship
 * forever: a sentence about whether the package is on the registry is wrong on
 * one side of the first publish either way. Publication status lives in the
 * repo-level files only (sdk/RELEASING.md lists them), never in the package.
 */
describe('shipped prose', () => {
	const publicationClaims = /not on npm|not (yet )?published|isn.t on npm|answers 404|no release has been cut/i;

	it.each(['README.md', 'CHANGELOG.md'])('%s makes no claim about publication state', async (file) => {
		const prose = await readFile(join(sdkDir, file), 'utf8');
		const match = prose.match(publicationClaims);
		expect(match?.[0], `${file} says ${JSON.stringify(match?.[0])} about the registry`).toBeUndefined();
	});
});

describe('packed file list', () => {
	// What `npm pack` reports, including the `package/` directory prefix.
	const intended = [
		'package.json',
		'README.md',
		'CHANGELOG.md',
		'LICENSE',
		'dist/index.js',
		'dist/index.d.ts',
		'dist/server.js',
		'dist/server.d.ts',
		'dist/browser.js',
		'dist/browser.d.ts',
		'dist/http.js',
		'dist/http.d.ts',
		'dist/version.js',
		'dist/version.d.ts',
		'dist/generated/models.js',
		'dist/generated/models.d.ts'
	].map((path) => `package/${path}`);

	const without = (path) => intended.filter((entry) => entry !== `package/${path}`);

	it('accepts the intended tarball', () => {
		expect(packProblems(intended, manifest)).toEqual([]);
	});

	it('names every leak', () => {
		const leaks = [
			'src/server.ts',
			'test/x.test.ts',
			'.tmp/openapi.json',
			'tsconfig.json',
			'pnpm-lock.yaml',
			'examples/host-page/server.mjs',
			'dist/server.js.map',
			'dist/x.ts',
			'dist/.tsbuildinfo'
		];
		const problems = packProblems(
			[...intended, ...leaks.map((path) => `package/${path}`)],
			manifest
		);
		for (const leak of leaks) {
			expect(problems).toContain(`unexpected file in tarball: ${leak}`);
		}
	});

	it('requires package.json, README.md, CHANGELOG.md, LICENSE and every exports target', () => {
		for (const path of ['package.json', 'README.md', 'CHANGELOG.md', 'LICENSE']) {
			expect(packProblems(without(path), manifest)).toContain(`missing from tarball: ${path}`);
		}
		for (const subpath of ['.', './server', './browser']) {
			for (const target of [manifest.exports[subpath].types, manifest.exports[subpath].import]) {
				const path = target.replace(/^\.\//, '');
				expect(packProblems(without(path), manifest)).toContain(`missing from tarball: ${path}`);
			}
		}
	});
});

describe('manifest', () => {
	it('repository, homepage and bugs sit under the canonical source', () => {
		expect(canonicalSource).toMatch(/^https:\/\/github\.com\/[^/]+\/[^/]+$/);
		expect(manifestProblems(manifest, canonicalSource)).toEqual([]);
		const wrong = (patch) => manifestProblems({ ...manifest, ...patch }, canonicalSource).join('\n');
		expect(wrong({ homepage: 'https://example.com/#readme' })).toContain('homepage');
		expect(wrong({ bugs: 'https://example.com/issues' })).toContain('bugs');
		expect(
			wrong({ repository: { type: 'git', url: 'git+https://example.com/x.git', directory: 'sdk' } })
		).toContain('repository');
		expect(wrong({ repository: { type: 'git', url: `git+${canonicalSource}.git`, directory: '.' } })).toContain(
			'directory'
		);
	});

	it('declares Apache-2.0 and is not private', () => {
		expect(manifest.license).toBe('Apache-2.0');
		expect(manifest.private).not.toBe(true);
		expect(manifestProblems({ ...manifest, license: 'MIT' }, canonicalSource).join('\n')).toContain('license');
		expect(manifestProblems({ ...manifest, private: true }, canonicalSource).join('\n')).toContain('private');
	});

	it('publishes as public', () => {
		expect(manifest.publishConfig?.access).toBe('public');
		expect(
			manifestProblems({ ...manifest, publishConfig: { provenance: true } }, canonicalSource).join('\n')
		).toContain('publishConfig');
	});

	it('exposes exactly the three subpaths, each with types and import under ./dist/', () => {
		expect(Object.keys(manifest.exports).sort()).toEqual(['.', './browser', './server']);
		for (const subpath of ['.', './server', './browser']) {
			expect(manifest.exports[subpath].types).toMatch(/^\.\/dist\/.+\.d\.ts$/);
			expect(manifest.exports[subpath].import).toMatch(/^\.\/dist\/.+\.js$/);
		}
		const withExports = (exports) => manifestProblems({ ...manifest, exports }, canonicalSource).join('\n');
		expect(
			withExports({ ...manifest.exports, './extra': { types: './dist/extra.d.ts', import: './dist/extra.js' } })
		).toContain('exports');
		expect(withExports({ ...manifest.exports, '.': { import: './dist/index.js' } })).toContain('types');
		expect(withExports({ ...manifest.exports, './server': { types: './dist/server.d.ts' } })).toContain('import');
	});

	it('runs no install-time script', () => {
		for (const name of ['install', 'preinstall', 'postinstall', 'prepare']) {
			expect(manifest.scripts?.[name]).toBeUndefined();
			expect(
				manifestProblems({ ...manifest, scripts: { ...manifest.scripts, [name]: 'echo nope' } }, canonicalSource).join('\n')
			).toContain(name);
		}
		// The two lifecycle hooks a release does need stay allowed.
		expect(
			manifestProblems(
				{ ...manifest, scripts: { ...manifest.scripts, prepack: 'npm run build', prepublishOnly: 'node scripts/release.mjs guard' } },
				canonicalSource
			)
		).toEqual([]);
	});

	it('ships a LICENSE byte-identical to the repository LICENSE', async () => {
		const [shipped, root] = await Promise.all([
			readFile(join(sdkDir, 'LICENSE'), 'utf8'),
			readFile(join(repoDir, 'LICENSE'), 'utf8')
		]);
		expect(shipped).toBe(root);
	});

	it('the host-page example pins exactly the version being released', async () => {
		const example = await readJson(join(sdkDir, 'examples', 'host-page', 'package.json'));
		expect(example.dependencies['@kilaslab/flow-sdk']).toBe(manifest.version);
	});
});

/**
 * `npm --version` is only trusted-publisher-capable from 11.5.1. The release
 * workflow runs the CLI's `npm-version` command before anything else, so this
 * pure predicate is what decides whether the runner can publish at all.
 */
describe('npmSupportsTrustedPublishing', () => {
	it.each([
		['11.5.1', true],
		['11.5.0', false],
		['10.9.2', false],
		['11.13.0', true],
		['12.0.0', true]
	])('npm %s -> %s', (version, supported) => {
		expect(npmSupportsTrustedPublishing(version)).toBe(supported);
	});
});

/**
 * The release CLI is what the workflow and the `prepublishOnly` hook run, so it
 * is exercised as a subprocess: the exit code and the stream the reasons land on
 * are the whole contract. `process.execPath` is spawned directly so the child's
 * environment can be set exactly — an "empty environment" test that inherited
 * PATH would not be empty.
 */
describe('release CLI', () => {
	const cli = join(sdkDir, 'scripts', 'release.mjs');

	function runCli(args, env) {
		return new Promise((resolve) => {
			execFile(process.execPath, [cli, ...args], { cwd: sdkDir, env }, (error, stdout, stderr) => {
				resolve({ code: error ? (error.code ?? 1) : 0, stdout, stderr });
			});
		});
	}

	const releaseEnv = {
		GITHUB_ACTIONS: 'true',
		GITHUB_EVENT_NAME: 'push',
		GITHUB_REF_TYPE: 'tag',
		GITHUB_REF_NAME: `sdk-v${manifest.version}`
	};

	it('guard passes for a push of the matching tag inside Actions', async () => {
		const result = await runCli(['guard'], releaseEnv);
		expect(result.code).toBe(0);
	});

	it('guard refuses an empty environment and names the workflow', async () => {
		const result = await runCli(['guard'], {});
		expect(result.code).toBe(1);
		expect(result.stderr).toContain('GITHUB_ACTIONS');
		expect(result.stderr).toContain('only from the release workflow');
	});

	it.each([
		['GITHUB_ACTIONS', { ...releaseEnv, GITHUB_ACTIONS: 'false' }, 'GITHUB_ACTIONS'],
		['GITHUB_EVENT_NAME', { ...releaseEnv, GITHUB_EVENT_NAME: 'workflow_dispatch' }, 'GITHUB_EVENT_NAME'],
		['GITHUB_REF_TYPE', { ...releaseEnv, GITHUB_REF_TYPE: 'branch' }, 'GITHUB_REF_TYPE'],
		['GITHUB_REF_NAME', { ...releaseEnv, GITHUB_REF_NAME: 'sdk-v9.9.9' }, 'sdk-v9.9.9']
	])('guard refuses %s alone being wrong', (name, env, fragment) => {
		return runCli(['guard'], env).then((result) => {
			expect(result.code).toBe(1);
			expect(result.stderr).toContain(fragment);
		});
	});

	it('guard waives the context for a dry run', async () => {
		const result = await runCli(['guard'], { npm_config_dry_run: 'true' });
		expect(result.code).toBe(0);
		expect(result.stdout).toContain('not enforced');
		expect(result.stdout).toMatch(/dry run/i);
	});

	it('facts prints version= and dist_tag= for the manifest version', async () => {
		const result = await runCli(['facts', `sdk-v${manifest.version}`], {});
		expect(result.code).toBe(0);
		expect(result.stdout).toBe(`version=${manifest.version}\ndist_tag=latest\n`);
	});

	it('facts exits 1 for a tag that is not this version', async () => {
		const result = await runCli(['facts', 'sdk-v9.9.9'], {});
		expect(result.code).toBe(1);
		expect(result.stderr).toContain('9.9.9');
	});

	it('the prepublishOnly hook is the guard', () => {
		expect(manifest.scripts.prepublishOnly).toBe('node scripts/release.mjs guard');
	});
});

/**
 * The component wrappers, `@kilaslab/flow-react`, `@kilaslab/flow-vue` and
 * `@kilaslab/flow-svelte`:
 * the same rules as the SDK, read through the same functions with the
 * package's own entry in RELEASE_PACKAGES, plus the rules that tie a wrapper
 * to the SDK it was built against.
 */
const wrappers = ['flow-react', 'flow-vue', 'flow-svelte'].map((key) => RELEASE_PACKAGES[key]);
const wrapperManifests = Object.fromEntries(
	await Promise.all(wrappers.map(async (pkg) => [pkg.key, await readJson(join(repoDir, pkg.dir, 'package.json'))]))
);

describe('release packages and tag namespaces', () => {
	it('names the four npm packages, each with its own directory, tag prefix and entry condition', () => {
		expect(Object.values(RELEASE_PACKAGES).map(({ name, dir, tagPrefix, entry }) => [name, dir, tagPrefix, entry])).toEqual([
			['@kilaslab/flow-sdk', 'sdk', 'sdk-v', 'import'],
			['@kilaslab/flow-react', 'sdk-react', 'flow-react-v', 'import'],
			['@kilaslab/flow-vue', 'sdk-vue', 'flow-vue-v', 'import'],
			['@kilaslab/flow-svelte', 'sdk-svelte', 'flow-svelte-v', 'svelte']
		]);
	});

	it('finds the package from the tag prefix, and nothing for an image tag', () => {
		expect(releasePackageForTag('sdk-v0.2.0')?.key).toBe('flow-sdk');
		expect(releasePackageForTag('flow-react-v0.2.0')?.key).toBe('flow-react');
		expect(releasePackageForTag('flow-vue-v0.2.0-rc.1')?.key).toBe('flow-vue');
		expect(releasePackageForTag('flow-svelte-v0.2.0')?.key).toBe('flow-svelte');
		expect(releasePackageForTag('v0.2.0')).toBeNull();
		expect(releasePackageForTag(undefined)).toBeNull();
	});

	it('parses a wrapper tag with its own prefix and refuses the other namespaces', () => {
		expect(parseReleaseTag('flow-react-v0.2.0', 'flow-react-v')).toEqual({ version: '0.2.0', prerelease: null });
		expect(parseReleaseTag('flow-vue-v0.2.0-rc.1', 'flow-vue-v')).toEqual({ version: '0.2.0-rc.1', prerelease: 'rc.1' });
		expect(parseReleaseTag('flow-svelte-v0.2.0', 'flow-svelte-v')).toEqual({ version: '0.2.0', prerelease: null });
		for (const ref of ['sdk-v0.2.0', 'flow-react-v0.2', 'flow-react-v0.2.0; true', 'flow-vue-v0.2.0', 'flow-svelte-v0.2.0']) {
			expect(() => parseReleaseTag(ref, 'flow-react-v')).toThrow(`cannot parse release tag "${ref}"`);
		}
	});
});

describe('caretSatisfies', () => {
	it.each([
		['^0.1.0', '0.1.0', true],
		['^0.1.0', '0.1.7', true],
		['^0.1.0', '0.2.0', false],
		['^0.2.1', '0.2.0', false],
		['^1.2.0', '1.9.3', true],
		['^1.2.0', '2.0.0', false],
		['^0.0.3', '0.0.4', false],
		['^0.2.0', '0.2.0-rc.1', false],
		['^0.2.0-rc.1', '0.2.0-rc.1', true]
	])('%s admits %s: %s', (range, version, expected) => {
		expect(caretSatisfies(range, version)).toBe(expected);
	});

	it.each(['>=0.1.0', '0.1.0', '~0.1.0', '^0.1', '*'])('returns null for the range form %s', (range) => {
		expect(caretSatisfies(range, '0.1.0')).toBeNull();
	});
});

describe.each(wrappers)('$name manifest', (pkg) => {
	const wrapper = wrapperManifests[pkg.key];

	it('passes the same manifest rules as the SDK, with its own directory and one subpath', () => {
		expect(manifestProblems(wrapper, canonicalSource, pkg)).toEqual([]);
		expect(wrapper.repository.directory).toBe(pkg.dir);
		expect(Object.keys(wrapper.exports)).toEqual(['.']);
		expect(manifestProblems({ ...wrapper, private: true }, canonicalSource, pkg).join('\n')).toContain('private');
		expect(manifestProblems({ ...wrapper, name: '@kilaslab/other' }, canonicalSource, pkg).join('\n')).toContain('name');
		expect(
			manifestProblems({ ...wrapper, repository: { ...wrapper.repository, directory: 'sdk' } }, canonicalSource, pkg).join('\n')
		).toContain('directory');
	});

	it('matches the SDK\'s coordinates, licence and publishConfig', () => {
		for (const field of ['license', 'homepage', 'bugs']) expect(wrapper[field]).toBe(manifest[field]);
		expect(wrapper.repository.url).toBe(manifest.repository.url);
		expect(wrapper.publishConfig).toEqual(manifest.publishConfig);
		expect(wrapper.keywords).toContain(pkg.framework);
	});

	it('ships the same root files as the SDK', () => {
		expect([...wrapper.files].sort()).toEqual([...manifest.files].sort());
	});

	it('the prepublishOnly hook is the release guard for this package, and prepack builds', () => {
		expect(wrapper.scripts.prepublishOnly).toBe(`node ../sdk/scripts/release.mjs guard ${pkg.key}`);
		expect(wrapper.scripts.prepack).toBe('npm run build');
	});

	it('peers on the SDK of this tree and the framework, with no local protocol a consumer would read', () => {
		expect(wrapperSdkProblems(wrapper, pkg, manifest.version, '')).toEqual([]);
		expect(wrapper.devDependencies['@kilaslab/flow-sdk']).toBe('link:../sdk');
	});

	it('ships a LICENSE byte-identical to the repository LICENSE', async () => {
		const [shipped, root] = await Promise.all([
			readFile(join(repoDir, pkg.dir, 'LICENSE'), 'utf8'),
			readFile(join(repoDir, 'LICENSE'), 'utf8')
		]);
		expect(shipped).toBe(root);
	});

	it('labels every bullet of its CHANGELOG', async () => {
		const text = await readFile(join(repoDir, pkg.dir, 'CHANGELOG.md'), 'utf8');
		// Only the missing-heading reason may remain until the owner names the version.
		const problems = changelogProblems(text, wrapper.version).filter((problem) => !problem.startsWith('expected exactly one'));
		expect(problems).toEqual([]);
		const unlabelled = text.split('\n').filter((line) => line.startsWith('- ') && !/^- \*\*(Additive|Fix|Breaking)\*\*: /.test(line));
		expect(unlabelled).toEqual([]);
	});

	it.each(['README.md', 'CHANGELOG.md'])('%s makes no claim about publication state and no relative link', async (file) => {
		const prose = await readFile(join(repoDir, pkg.dir, file), 'utf8');
		expect(prose).not.toMatch(/not on npm|not (yet )?published|isn.t on npm|answers 404|no release has been cut/i);
		// A relative link resolves on GitHub and 404s on npmjs.com, where this file is shown too.
		expect(prose).not.toMatch(/\]\(\.\.?\//);
	});

	it('the packed file list follows the SDK allowlist', () => {
		const intended = ['package.json', 'README.md', 'CHANGELOG.md', 'LICENSE', 'dist/index.js', 'dist/index.d.ts', 'dist/core.js', 'dist/core.d.ts'].map(
			(path) => `package/${path}`
		);
		expect(packProblems(intended, wrapper, pkg)).toEqual([]);
		expect(packProblems([...intended, 'package/src/core.ts'], wrapper, pkg)).toContain('unexpected file in tarball: src/core.ts');
		// Only a Svelte package ships components for the host's compiler.
		const component = packProblems([...intended, 'package/dist/KilasFlowEditor.svelte'], wrapper, pkg);
		if (pkg.framework === 'svelte') expect(component).toEqual([]);
		else expect(component).toContain('unexpected file in tarball: dist/KilasFlowEditor.svelte');
		expect(packProblems([...intended, 'package/src/KilasFlowEditor.svelte'], wrapper, pkg)).toContain(
			'unexpected file in tarball: src/KilasFlowEditor.svelte'
		);
		expect(packProblems(intended.filter((path) => path !== 'package/dist/index.d.ts'), wrapper)).toContain(
			'missing from tarball: dist/index.d.ts'
		);
	});
});

describe('the Svelte package entry condition', () => {
	const pkg = RELEASE_PACKAGES['flow-svelte'];
	const wrapper = wrapperManifests['flow-svelte'];

	it('names its code under the svelte condition, which the tarball must carry', () => {
		expect(wrapper.exports['.'].svelte).toBe('./dist/index.js');
		const withoutSvelte = { ...wrapper, exports: { '.': { types: './dist/index.d.ts', import: './dist/index.js' } } };
		expect(manifestProblems(withoutSvelte, canonicalSource, pkg).join('\n')).toContain('exports["."].svelte must name a module under ./dist/');
		// The other packages still need import, and are not satisfied by svelte alone.
		const react = RELEASE_PACKAGES['flow-react'];
		const svelteOnly = { ...wrapperManifests['flow-react'], exports: { '.': { types: './dist/index.d.ts', svelte: './dist/index.js' } } };
		expect(manifestProblems(svelteOnly, canonicalSource, react).join('\n')).toContain('exports["."].import must name a module under ./dist/');
		const files = ['package.json', 'README.md', 'CHANGELOG.md', 'LICENSE', 'dist/index.d.ts'].map((path) => `package/${path}`);
		expect(packProblems(files, wrapper, pkg)).toContain('missing from tarball: dist/index.js');
	});
});

describe('wrapperSdkProblems', () => {
	const pkg = RELEASE_PACKAGES['flow-react'];
	const base = {
		name: pkg.name,
		peerDependencies: { '@kilaslab/flow-sdk': '^0.2.0', react: '>=18' },
		devDependencies: { '@kilaslab/flow-sdk': 'link:../sdk' }
	};
	const released = ['## Unreleased', '', '## 0.2.0', '', '- **Additive**: x', ''].join('\n');

	it('accepts a peer range that admits the SDK in this tree, released', () => {
		expect(wrapperSdkProblems(base, pkg, '0.2.0', released)).toEqual([]);
		expect(wrapperSdkProblems(base, pkg, '0.2.3', released)).toEqual([]);
	});

	it('refuses a range that excludes the SDK in this tree and names the fix', () => {
		expect(wrapperSdkProblems(base, pkg, '0.3.0', released).join('\n')).toContain('set the range to ^0.3.0');
	});

	it('refuses an SDK with unreleased changelog entries', () => {
		const unreleased = ['## Unreleased', '', '- **Additive**: new method', '', '## 0.2.0', '', '- **Additive**: x'].join('\n');
		expect(wrapperSdkProblems(base, pkg, '0.2.0', unreleased).join('\n')).toContain('1 bullet(s) under ## Unreleased');
	});

	it.each([
		['the SDK as a dependency', { dependencies: { '@kilaslab/flow-sdk': '^0.2.0' } }, 'must be a peer dependency'],
		['the framework as a dependency', { dependencies: { react: '^19.0.0' } }, 'must be a peer dependency'],
		['a link: peer', { peerDependencies: { '@kilaslab/flow-sdk': 'link:../sdk', react: '>=18' } }, 'resolves only inside'],
		['a workspace: dependency', { dependencies: { other: 'workspace:*' } }, 'resolves only inside'],
		['no framework peer', { peerDependencies: { '@kilaslab/flow-sdk': '^0.2.0' } }, 'must name react'],
		['no SDK peer', { peerDependencies: { react: '>=18' } }, 'must name @kilaslab/flow-sdk'],
		['a non-caret SDK range', { peerDependencies: { '@kilaslab/flow-sdk': '>=0.2.0', react: '>=18' } }, 'caret range']
	])('refuses %s', (name, patch, reason) => {
		expect(wrapperSdkProblems({ ...base, ...patch }, pkg, '0.2.0', released).join('\n')).toContain(reason);
	});
});

describe('release CLI for the wrappers', () => {
	const cli = join(sdkDir, 'scripts', 'release.mjs');

	function runCli(args, env) {
		return new Promise((resolve) => {
			execFile(process.execPath, [cli, ...args], { cwd: sdkDir, env }, (error, stdout, stderr) => {
				resolve({ code: error ? (error.code ?? 1) : 0, stdout, stderr });
			});
		});
	}

	it.each(wrappers)('guard $key passes only for a push of its own tag', async (pkg) => {
		const version = wrapperManifests[pkg.key].version;
		const env = { GITHUB_ACTIONS: 'true', GITHUB_EVENT_NAME: 'push', GITHUB_REF_TYPE: 'tag', GITHUB_REF_NAME: `${pkg.tagPrefix}${version}` };
		expect((await runCli(['guard', pkg.key], env)).code).toBe(0);
		const sdkTag = await runCli(['guard', pkg.key], { ...env, GITHUB_REF_NAME: `sdk-v${version}` });
		expect(sdkTag.code).toBe(1);
		expect(sdkTag.stderr).toContain(`${pkg.tagPrefix}${version}`);
	});

	it('guard refuses an unknown package', async () => {
		const result = await runCli(['guard', 'flow-angular'], {});
		expect(result.code).toBe(1);
		expect(result.stderr).toContain('unknown package');
	});

	it('facts refuses a tag of another package than the one the job names', async () => {
		const result = await runCli(['facts', `flow-react-v${wrapperManifests['flow-react'].version}`, 'flow-vue'], {});
		expect(result.code).toBe(1);
		expect(result.stderr).toContain('releases @kilaslab/flow-react, not @kilaslab/flow-vue');
	});

	it('facts for a wrapper tag reads the wrapper, not the SDK', async () => {
		// Whether this tree is release-ready depends on the day (main gains
		// ## Unreleased bullets between releases), so the refusal asserted here is
		// one that holds on any day: a tag naming a version the wrapper is not.
		const result = await runCli(['facts', 'flow-vue-v0.0.0', 'flow-vue'], {});
		expect(result.code).toBe(1);
		expect(result.stdout).toBe('');
		expect(result.stderr).toContain('sdk-vue/package.json');
	});

	/** A stand-in `npm` on PATH that answers `npm view` with the given stdout and exit code. */
	async function withFakeNpm(stdout, code, body) {
		const bin = await mkdtemp(join(tmpdir(), 'kilasflow-fake-npm-'));
		try {
			await writeFile(join(bin, 'npm'), `#!/bin/sh\nprintf '%s' '${stdout}'\nexit ${code}\n`);
			await chmod(join(bin, 'npm'), 0o755);
			return await body({ PATH: `${bin}:/usr/bin:/bin` });
		} finally {
			await rm(bin, { recursive: true, force: true });
		}
	}

	it('sdk-published passes when npm view returns the SDK version of this tree', async () => {
		await withFakeNpm(JSON.stringify(manifest.version), 0, async (env) => {
			const result = await runCli(['sdk-published'], env);
			expect(result.code).toBe(0);
			expect(result.stdout).toContain(`@kilaslab/flow-sdk@${manifest.version} is on npm`);
		});
	});

	it('sdk-published refuses when that version is not on npm, and says to release the SDK first', async () => {
		await withFakeNpm('', 0, async (env) => {
			const result = await runCli(['sdk-published'], env);
			expect(result.code).toBe(1);
			expect(result.stderr).toContain(`push and finish the sdk-v${manifest.version} release first`);
		});
		await withFakeNpm('', 1, async (env) => {
			expect((await runCli(['sdk-published'], env)).code).toBe(1);
		});
	});
});

/**
 * `facts` for a wrapper tag on release day. In this tree it can only refuse
 * (the SDK has unreleased entries, the wrappers have no version heading), so
 * the path the wrapper jobs take when everything is in order is exercised on a
 * copy: the release CLI and the files it reads, staged the way the release
 * commit leaves them. Without this, the first time the success path ran would
 * be the first wrapper publish.
 */
describe('release CLI facts for a wrapper, on a release-ready tree', () => {
	const sdkVersion = manifest.version;

	/** A scratch tree with only what `facts` reads, and a wrapper at `version`. */
	async function stage(key, version, { sdkChangelog, wrapperChangelog, peer } = {}) {
		const pkg = RELEASE_PACKAGES[key];
		const root = await mkdtemp(join(tmpdir(), `kilasflow-facts-${key}-`));
		const write = async (path, text) => {
			await mkdir(dirname(join(root, path)), { recursive: true });
			await writeFile(join(root, path), text);
		};
		const copy = async (path) => write(path, await readFile(join(repoDir, path), 'utf8'));
		await Promise.all(
			[
				'LICENSE',
				'scripts/check-coordinates.sh',
				'sdk/scripts/release.mjs',
				'sdk/scripts/lib/release.mjs',
				'sdk/package.json',
				'sdk/src/version.ts',
				`${pkg.dir}/LICENSE`
			].map(copy)
		);
		await write('sdk/CHANGELOG.md', sdkChangelog ?? `# Changelog\n\n## Unreleased\n\n## ${sdkVersion}\n\n- **Additive**: the SDK.\n`);
		await write(
			`${pkg.dir}/CHANGELOG.md`,
			wrapperChangelog ?? `# Changelog\n\n## Unreleased\n\n## ${version}\n\n- **Additive**: the components.\n`
		);
		const wrapper = { ...wrapperManifests[key], version };
		wrapper.peerDependencies = { ...wrapper.peerDependencies, '@kilaslab/flow-sdk': peer ?? `^${sdkVersion}` };
		await write(`${pkg.dir}/package.json`, `${JSON.stringify(wrapper, null, 2)}\n`);
		return root;
	}

	async function facts(root, args) {
		return new Promise((resolve) => {
			execFile(process.execPath, [join(root, 'sdk', 'scripts', 'release.mjs'), 'facts', ...args], { cwd: root, env: {} }, (error, stdout, stderr) => {
				resolve({ code: error ? (error.code ?? 1) : 0, stdout, stderr });
			});
		});
	}

	it.each(wrappers)('$key: prints exactly version= and dist_tag=latest for a release', async (pkg) => {
		const root = await stage(pkg.key, '0.1.0');
		try {
			const result = await facts(root, [`${pkg.tagPrefix}0.1.0`, pkg.key]);
			expect(result.stderr).toBe('');
			expect(result.code).toBe(0);
			expect(result.stdout).toBe('version=0.1.0\ndist_tag=latest\n');
		} finally {
			await rm(root, { recursive: true, force: true });
		}
	});

	it.each(wrappers)('$key: a prerelease publishes under next', async (pkg) => {
		const root = await stage(pkg.key, '0.3.0-rc.1');
		try {
			const result = await facts(root, [`${pkg.tagPrefix}0.3.0-rc.1`, pkg.key]);
			expect(result.stderr).toBe('');
			expect(result.stdout).toBe('version=0.3.0-rc.1\ndist_tag=next\n');
		} finally {
			await rm(root, { recursive: true, force: true });
		}
	});

	it.each(wrappers)('$key: the same ready tree is refused for a tag of another namespace or version', async (pkg) => {
		const root = await stage(pkg.key, '0.1.0');
		try {
			for (const tag of [`sdk-v0.1.0`, `v0.1.0`, `${pkg.tagPrefix}0.1.1`, `${pkg.tagPrefix}0.1.0;id`]) {
				const result = await facts(root, [tag, pkg.key]);
				expect(result.code, tag).toBe(1);
				expect(result.stdout, tag).toBe('');
			}
		} finally {
			await rm(root, { recursive: true, force: true });
		}
	});

	it.each(wrappers)('$key: refused while the SDK has bullets under ## Unreleased', async (pkg) => {
		const sdkChangelog = `# Changelog\n\n## Unreleased\n\n- **Additive**: new method\n\n## ${sdkVersion}\n\n- **Additive**: the SDK.\n`;
		const root = await stage(pkg.key, '0.1.0', { sdkChangelog });
		try {
			const result = await facts(root, [`${pkg.tagPrefix}0.1.0`, pkg.key]);
			expect(result.code).toBe(1);
			expect(result.stdout).toBe('');
			expect(result.stderr).toContain('1 bullet(s) under ## Unreleased');
		} finally {
			await rm(root, { recursive: true, force: true });
		}
	});

	it('flow-react: a peer range that excludes the SDK of the tree is refused on release day', async () => {
		const root = await stage('flow-react', '0.1.0', { peer: '^0.0.1' });
		try {
			const result = await facts(root, ['flow-react-v0.1.0', 'flow-react']);
			expect(result.code).toBe(1);
			expect(result.stdout).toBe('');
			expect(result.stderr).toContain(`set the range to ^${sdkVersion}`);
		} finally {
			await rm(root, { recursive: true, force: true });
		}
	});
});
