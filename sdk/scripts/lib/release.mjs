/**
 * The release rules, as pure functions.
 *
 * Everything here is a decision about whether a release may happen, written as
 * a function of its inputs rather than as shell: the tag parser, the publish
 * context check, the changelog vocabulary, the tarball allowlist and the
 * manifest checks. `scripts/release.mjs` (the CLI the release workflow runs)
 * and `test/release.test.mjs` both call these, so the rules that gate a publish
 * are the rules that are tested, with no second copy to drift.
 *
 * No I/O: no readFile, no execFile, no process.env. A caller reads the file and
 * hands over the text, which is what makes these testable without a registry,
 * a tag or a workflow run.
 */

/**
 * The packages this repository publishes to npm, keyed by the short name the
 * release CLI and the workflow use. Each has its own tag namespace, so a tag
 * names exactly one package and publishes exactly that one:
 *
 *   sdk-vX.Y.Z         @kilaslab/flow-sdk    (sdk/)
 *   flow-react-vX.Y.Z  @kilaslab/flow-react  (sdk-react/)
 *   flow-vue-vX.Y.Z    @kilaslab/flow-vue    (sdk-vue/)
 *   flow-svelte-vX.Y.Z @kilaslab/flow-svelte (sdk-svelte/)
 *
 * `entry` is the export condition that names a subpath's code. A Svelte
 * component library ships its `.svelte` sources for the host's compiler, so
 * its entry is the `svelte` condition (what vite-plugin-svelte and SvelteKit
 * resolve), not `import`; Node cannot load it raw.
 *
 * The wrappers are published from their own tags rather than from `sdk-v*`
 * because a tag that published three packages could leave the registry half
 * released (the SDK out, a wrapper's gate failed after it), and because a
 * wrapper-only fix should not need an SDK release. What ties a wrapper to the
 * SDK is checked instead: `wrapperSdkProblems` below, and the `sdk-published`
 * command of the CLI. No prefix is a prefix of another, and none starts with
 * `v`, so the image namespace (`v*`) stays disjoint from all four.
 */
export const RELEASE_PACKAGES = Object.freeze({
	'flow-sdk': Object.freeze({
		key: 'flow-sdk',
		name: '@kilaslab/flow-sdk',
		dir: 'sdk',
		tagPrefix: 'sdk-v',
		subpaths: Object.freeze(['.', './server', './browser']),
		framework: null,
		entry: 'import'
	}),
	'flow-react': Object.freeze({
		key: 'flow-react',
		name: '@kilaslab/flow-react',
		dir: 'sdk-react',
		tagPrefix: 'flow-react-v',
		subpaths: Object.freeze(['.']),
		framework: 'react',
		entry: 'import'
	}),
	'flow-vue': Object.freeze({
		key: 'flow-vue',
		name: '@kilaslab/flow-vue',
		dir: 'sdk-vue',
		tagPrefix: 'flow-vue-v',
		subpaths: Object.freeze(['.']),
		framework: 'vue',
		entry: 'import'
	}),
	'flow-svelte': Object.freeze({
		key: 'flow-svelte',
		name: '@kilaslab/flow-svelte',
		dir: 'sdk-svelte',
		tagPrefix: 'flow-svelte-v',
		subpaths: Object.freeze(['.']),
		framework: 'svelte',
		entry: 'svelte'
	})
});

const SDK_PACKAGE = RELEASE_PACKAGES['flow-sdk'];

/** The release-tag grammar for one prefix: `<prefix><major>.<minor>.<patch>[-prerelease]`. */
function tagPattern(prefix) {
	const escaped = prefix.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
	return new RegExp(`^${escaped}(0|[1-9]\\d*)\\.(0|[1-9]\\d*)\\.(0|[1-9]\\d*)(?:-([0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*))?$`);
}

/** A version the tag grammar accepts, without a prefix: `<major>.<minor>.<patch>[-prerelease]`. */
const VERSION_PATTERN = tagPattern('');

/** A `## x.y.z` changelog heading. `## Unreleased` and prose headings are not releases. */
const RELEASE_HEADING = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;

/** The files a tarball may carry besides the compiled `dist/` tree. */
const ROOT_FILES = ['package.json', 'README.md', 'CHANGELOG.md', 'LICENSE'];

/** Lifecycle hooks that would run on a consumer's machine. */
const INSTALL_SCRIPTS = ['install', 'preinstall', 'postinstall', 'prepare'];


/**
 * The canonical source URL, read out of `scripts/check-coordinates.sh` rather
 * than written a second time here: that script exists because the project's
 * coordinates were once wrong by one letter, and the manifest must not be able
 * to disagree with it.
 */
export function readCanonicalSource(shellText) {
	const match = typeof shellText === 'string' ? shellText.match(/^canonical_source='([^']+)'$/m) : null;
	if (!match) {
		throw new Error('no canonical_source= line found; cannot check the manifest against the canonical source URL');
	}
	return match[1];
}

/**
 * Parse a release tag. Throws — naming the offending ref, because this runs on
 * a tag pushed by hand and the error is the only explanation a maintainer gets.
 */
export function parseReleaseTag(ref, prefix = SDK_PACKAGE.tagPrefix) {
	const match = typeof ref === 'string' ? ref.match(tagPattern(prefix)) : null;
	if (!match) {
		throw new Error(`cannot parse release tag "${ref}": expected ${prefix}MAJOR.MINOR.PATCH[-prerelease]`);
	}
	const prerelease = match[4] ?? null;
	return {
		version: prerelease ? `${match[1]}.${match[2]}.${match[3]}-${prerelease}` : `${match[1]}.${match[2]}.${match[3]}`,
		prerelease
	};
}

/** The SDK's tag grammar, `sdk-vMAJOR.MINOR.PATCH[-prerelease]`. */
export function parseSdkTag(ref) {
	return parseReleaseTag(ref, SDK_PACKAGE.tagPrefix);
}

/**
 * Which package a tag releases, by its prefix, or null for a tag that is none
 * of theirs (an image tag, a typo). Only the prefix is read here; the version
 * after it is parsed by `parseReleaseTag`.
 */
export function releasePackageForTag(ref) {
	if (typeof ref !== 'string') return null;
	return Object.values(RELEASE_PACKAGES).find((pkg) => ref.startsWith(pkg.tagPrefix)) ?? null;
}

/**
 * npm refuses a prerelease publish without `--tag` ("You must specify a tag
 * using --tag when publishing a prerelease version"), so the tag the workflow
 * passes is derived from the version rather than left to npm's default.
 */
export function distTagFor(version) {
	return String(version).includes('-') ? 'next' : 'latest';
}

/**
 * Whether the npm CLI is new enough for trusted publishing, which the release
 * workflow relies on for provenance: `npm trust` and OIDC publishing arrive in
 * 11.5.1. Compared field by field rather than by string order, because "11.10.0"
 * is newer than "11.5.1" and sorts before it lexically.
 */
export function npmSupportsTrustedPublishing(version) {
	const [major = 0, minor = 0, patch = 0] = String(version)
		.trim()
		.replace(/^v/, '')
		.split('.')
		.map((part) => Number.parseInt(part, 10) || 0);
	if (major !== 11) return major > 11;
	if (minor !== 5) return minor > 5;
	return patch >= 1;
}

/**
 * The publish-context rules, as a list of reasons. An empty list means the
 * environment is exactly a push of the tag matching this manifest.
 */
export function publishContextProblems(env, manifest, pkg = SDK_PACKAGE) {
	const problems = [];
	const expected = `${pkg.tagPrefix}${manifest.version}`;
	const shown = (name) => (env[name] === undefined ? 'unset' : JSON.stringify(env[name]));

	if (env.GITHUB_ACTIONS !== 'true') {
		problems.push(`not running inside GitHub Actions (GITHUB_ACTIONS is ${shown('GITHUB_ACTIONS')})`);
	}
	if (env.GITHUB_EVENT_NAME !== 'push') {
		problems.push(`not a push event (GITHUB_EVENT_NAME is ${shown('GITHUB_EVENT_NAME')})`);
	}
	if (env.GITHUB_REF_TYPE !== 'tag') {
		problems.push(`not a tag build (GITHUB_REF_TYPE is ${shown('GITHUB_REF_TYPE')})`);
	}
	if (env.GITHUB_REF_NAME !== expected) {
		if (/^v\d/.test(env.GITHUB_REF_NAME ?? '')) {
			problems.push(`the ref ${shown('GITHUB_REF_NAME')} is an image tag; ${pkg.name} releases publish from ${expected}`);
		} else {
			problems.push(`the ref ${shown('GITHUB_REF_NAME')} is not the release tag ${expected}`);
		}
	}
	return problems;
}

/**
 * The changelog rules: exactly one section for the version being released, at
 * least one bullet in every release section, and every bullet labelled with the
 * vocabulary the API contract defines (additive, fix, breaking). The labels are
 * the ones that decide the next version number, so an unlabelled bullet makes
 * the entry unreadable to anyone deciding whether a bump is safe.
 */
export function changelogProblems(text, version) {
	const problems = [];
	const sections = [];
	let current = null;

	for (const line of String(text).split(/\r?\n/)) {
		const heading = line.match(/^##\s+(.+?)\s*$/);
		if (heading) {
			current = { title: heading[1], bullets: [] };
			sections.push(current);
			continue;
		}
		if (current && line.startsWith('- ')) {
			current.bullets.push(line);
		}
	}

	const named = sections.filter((section) => section.title === version);
	if (named.length !== 1) {
		problems.push(`expected exactly one ## ${version} heading, found ${named.length}`);
	}

	for (const section of sections.filter((entry) => RELEASE_HEADING.test(entry.title))) {
		if (section.bullets.length === 0) {
			problems.push(`changelog entry ${section.title} has no bullets`);
		}
		for (const bullet of section.bullets) {
			if (!/^- \*\*(Additive|Fix|Breaking)\*\*: /.test(bullet)) {
				problems.push(`changelog bullet is not labelled Additive, Fix or Breaking: ${bullet}`);
			}
		}
	}

	return problems;
}

/** Every `types`/`import`/`svelte` target the exports map points at, repo-relative. */
function exportsTargets(manifest) {
	const targets = new Set();
	for (const entry of Object.values(manifest.exports ?? {})) {
		if (typeof entry !== 'object' || entry === null) continue;
		for (const value of [entry.types, entry.import, entry.svelte]) {
			if (typeof value === 'string') targets.add(value.replace(/^\.\//, ''));
		}
	}
	return [...targets];
}

/** `npm pack` reports paths under `package/`; strip it, and any trailing slash. */
function normalisePackedPath(path) {
	return String(path).replace(/^package\//, '').replace(/\/+$/, '');
}

/**
 * Whether one path may appear in the tarball: the four root files, or a
 * compiled `.js`/`.d.ts` under `dist/` (and, for a Svelte package, the
 * `.svelte` components `svelte-package` writes there for the host's compiler).
 * Maps, tests, dot-segments (`.tmp`, `.tsbuildinfo`) and anything unbuilt are
 * all leaks.
 */
function isPackable(path, pkg) {
	if (ROOT_FILES.includes(path)) return true;
	if (!path.startsWith('dist/')) return false;
	if (path.endsWith('.map') || path.includes('.test.')) return false;
	if (path.split('/').some((segment) => segment.startsWith('.'))) return false;
	if (pkg.framework === 'svelte' && /^dist\/.+\.svelte$/.test(path)) return true;
	return /^dist\/.+\.(?:js|d\.ts)$/.test(path);
}

/**
 * The tarball rules: nothing unexpected, and nothing missing — in particular
 * every target the exports map names, because a missing `dist/server.d.ts`
 * fails only for consumers on `moduleResolution: node16`, which is not the
 * setting the author tests on.
 */
export function packProblems(paths, manifest, pkg = SDK_PACKAGE) {
	const present = new Set(paths.map(normalisePackedPath));
	const problems = [];

	for (const path of [...ROOT_FILES, ...exportsTargets(manifest)]) {
		if (!present.has(path)) problems.push(`missing from tarball: ${path}`);
	}
	for (const path of present) {
		if (!isPackable(path, pkg)) problems.push(`unexpected file in tarball: ${path}`);
	}

	return problems;
}

/**
 * The manifest rules a published package is judged by: the coordinates must
 * name this project (provenance requires `repository.url` to match the source
 * repository exactly), the licence must be the repository's, the entry points
 * must be the package's subpaths with declarations (the SDK's three, a
 * wrapper's one), and nothing may run on a consumer's machine at install time.
 */
export function manifestProblems(manifest, canonicalSource, pkg = SDK_PACKAGE) {
	const problems = [];
	const SUBPATHS = pkg.subpaths;
	const repository = manifest.repository;
	const shown = (value) => JSON.stringify(value ?? null);

	if (repository?.type !== 'git') {
		problems.push(`repository.type must be git, found ${shown(repository?.type)}`);
	}
	if (repository?.url !== `git+${canonicalSource}.git`) {
		problems.push(`repository.url must be git+${canonicalSource}.git, found ${shown(repository?.url)}`);
	}
	if (manifest.name !== pkg.name) {
		problems.push(`name must be ${pkg.name}, found ${shown(manifest.name)}`);
	}
	if (repository?.directory !== pkg.dir) {
		problems.push(`repository.directory must be ${pkg.dir}, found ${shown(repository?.directory)}`);
	}
	if (manifest.homepage !== `${canonicalSource}#readme`) {
		problems.push(`homepage must be ${canonicalSource}#readme, found ${shown(manifest.homepage)}`);
	}
	if (manifest.bugs !== `${canonicalSource}/issues`) {
		problems.push(`bugs must be ${canonicalSource}/issues, found ${shown(manifest.bugs)}`);
	}
	if (manifest.license !== 'Apache-2.0') {
		problems.push(`license must be Apache-2.0 to match the repository LICENSE, found ${shown(manifest.license)}`);
	}
	if (manifest.private === true) {
		problems.push('private must not be true: this package is published');
	}
	if (manifest.publishConfig?.access !== 'public') {
		problems.push(`publishConfig.access must be public, found ${shown(manifest.publishConfig?.access)}`);
	}

	const keys = Object.keys(manifest.exports ?? {});
	const missing = SUBPATHS.filter((subpath) => !keys.includes(subpath));
	const extra = keys.filter((key) => !SUBPATHS.includes(key));
	if (missing.length > 0) problems.push(`exports is missing ${missing.join(', ')}`);
	if (extra.length > 0) problems.push(`exports has unexpected subpaths: ${extra.join(', ')}`);
	for (const subpath of SUBPATHS) {
		const entry = manifest.exports?.[subpath];
		if (typeof entry?.types !== 'string' || !/^\.\/dist\/.+\.d\.ts$/.test(entry.types)) {
			problems.push(`exports["${subpath}"].types must name a declaration file under ./dist/, found ${shown(entry?.types)}`);
		}
		const code = entry?.[pkg.entry];
		if (typeof code !== 'string' || !/^\.\/dist\/.+\.js$/.test(code)) {
			problems.push(`exports["${subpath}"].${pkg.entry} must name a module under ./dist/, found ${shown(code)}`);
		}
	}

	for (const name of INSTALL_SCRIPTS) {
		if (typeof manifest.scripts?.[name] === 'string') {
			problems.push(`scripts.${name} runs on every install and must not ship: ${manifest.scripts[name]}`);
		}
	}

	return problems;
}

/** `[major, minor, patch, prerelease|null]`, or null for anything else. */
function parseVersion(version) {
	const match = typeof version === 'string' ? version.match(VERSION_PATTERN) : null;
	if (!match) return null;
	return [Number(match[1]), Number(match[2]), Number(match[3]), match[4] ?? null];
}

/**
 * Whether `version` satisfies the caret range `range`, for the one range form
 * the wrappers may declare: `^X.Y.Z[-pre]`. npm's caret rules, including the
 * `0.x` ones that make `^0.1.0` refuse `0.2.0`: the leftmost non-zero field is
 * fixed. A prerelease satisfies only a range that names that exact prerelease,
 * which is stricter than npm (npm also admits a later prerelease of the same
 * tuple) and is what a release wants. Returns null for a range of another form.
 */
export function caretSatisfies(range, version) {
	const floor = typeof range === 'string' && range.startsWith('^') ? parseVersion(range.slice(1)) : null;
	const actual = parseVersion(version);
	if (floor === null) return null;
	if (actual === null) return false;
	if (actual[3] !== null) return range === `^${version}`;
	const [major, minor, patch] = actual;
	const [floorMajor, floorMinor, floorPatch] = floor;
	const atLeast =
		major !== floorMajor ? major > floorMajor : minor !== floorMinor ? minor > floorMinor : patch >= floorPatch;
	if (!atLeast) return false;
	if (floorMajor > 0) return major === floorMajor;
	if (floorMinor > 0) return major === 0 && minor === floorMinor;
	return major === 0 && minor === 0 && patch === floorPatch;
}

/** Dependency specs that only resolve inside this checkout. */
const LOCAL_PROTOCOL = /^(?:link|file|workspace|portal):/;

/**
 * The rules that tie a wrapper to the SDK it was built and tested against.
 *
 * - The SDK and the framework are peers, never dependencies: a host has one copy
 *   of each, and a second SDK would run a second handshake against the frame.
 * - The SDK peer is one caret range that the SDK version in this tree satisfies.
 *   CI builds and tests the wrapper against `sdk/` of the same commit, so a
 *   range that excludes that version (`^0.1.0` once the SDK is 0.2.0) would
 *   promise a combination nothing ever ran.
 * - No `link:`/`file:`/`workspace:` spec in what a consumer's install reads
 *   (dependencies, peerDependencies, optionalDependencies). devDependencies
 *   keep `link:../sdk`; npm never installs them for a consumer.
 * - `sdk/CHANGELOG.md` has nothing under `## Unreleased`. The wrapper is built
 *   against the SDK in this tree; if that tree holds SDK changes no release
 *   carries, the wrapper may call one, and a host installing the published SDK
 *   would get a wrapper that fails at runtime. Release the SDK first, from the
 *   same commit or an earlier one.
 *
 * `sdk-published` in the CLI adds the registry half: the SDK version in this
 * tree must already be on npm.
 */
export function wrapperSdkProblems(manifest, pkg, sdkVersion, sdkChangelog) {
	const problems = [];
	const shown = (value) => JSON.stringify(value ?? null);
	const sdk = SDK_PACKAGE.name;
	const peers = manifest.peerDependencies ?? {};

	for (const field of ['dependencies', 'optionalDependencies']) {
		for (const name of [sdk, pkg.framework]) {
			if (manifest[field]?.[name] !== undefined) {
				problems.push(`${name} must be a peer dependency, not in ${field}`);
			}
		}
	}
	for (const field of ['dependencies', 'peerDependencies', 'optionalDependencies']) {
		for (const [name, spec] of Object.entries(manifest[field] ?? {})) {
			if (LOCAL_PROTOCOL.test(String(spec))) {
				problems.push(`${field}.${name} is ${shown(spec)}, which resolves only inside this repository`);
			}
		}
	}

	if (typeof peers[pkg.framework] !== 'string' || peers[pkg.framework].trim() === '') {
		problems.push(`peerDependencies must name ${pkg.framework}`);
	}

	const range = peers[sdk];
	const satisfied = caretSatisfies(range, sdkVersion);
	if (typeof range !== 'string') {
		problems.push(`peerDependencies must name ${sdk}`);
	} else if (satisfied === null) {
		problems.push(`peerDependencies.${sdk} must be a caret range ^X.Y.Z, found ${shown(range)}`);
	} else if (!satisfied) {
		problems.push(
			`peerDependencies.${sdk} is ${range}, which excludes the SDK in this tree (${sdkVersion}); the wrapper is built and tested against that SDK, so set the range to ^${sdkVersion}`
		);
	}

	const unreleased = unreleasedBullets(sdkChangelog);
	if (unreleased > 0) {
		problems.push(
			`sdk/CHANGELOG.md has ${unreleased} bullet(s) under ## Unreleased: the SDK in this tree is not the released one, so release ${sdk} first (move those entries under its version) and tag the wrapper from that commit or a later one`
		);
	}

	return problems;
}

/** How many bullets sit under a `## Unreleased` heading. */
function unreleasedBullets(text) {
	let inside = false;
	let count = 0;
	for (const line of String(text ?? '').split(/\r?\n/)) {
		const heading = line.match(/^##\s+(.+?)\s*$/);
		if (heading) {
			inside = /^\[?unreleased\]?$/i.test(heading[1]);
			continue;
		}
		if (inside && line.startsWith('- ')) count += 1;
	}
	return count;
}
