/**
 * The release CLI: the one entry point the workflow and the `prepublishOnly`
 * hook run.
 *
 *   node scripts/release.mjs guard [package]        # refuse a publish outside a tag push
 *   node scripts/release.mjs facts <tag> [package]  # print version= and dist_tag= for $GITHUB_OUTPUT
 *   node scripts/release.mjs npm-version            # refuse an npm too old for trusted publishing
 *   node scripts/release.mjs sdk-published          # refuse a wrapper release before its SDK is on npm
 *
 * `package` is a key of RELEASE_PACKAGES (`flow-sdk`, `flow-react`,
 * `flow-vue`, `flow-svelte`); it defaults to the SDK, so the SDK's own hook and workflow step
 * read as they always have. `facts` finds the package from the tag's prefix;
 * passing the key as well makes it refuse a tag of any other package, which is
 * how a wrapper job states which package it publishes.
 *
 * `guard` exists to catch the foot-gun — a maintainer running `npm publish`
 * from a laptop — not to be a security boundary: `npm publish <tarball>` runs no
 * lifecycle scripts, so it never reaches this. The real controls are the
 * registry-side trusted publisher plus "disallow tokens", and a tag ruleset;
 * both are owner-only and are described in RELEASING.md. What this does give is
 * a second, earlier refusal in the workflow itself, before the publish step.
 *
 * The rules themselves are pure functions in `lib/release.mjs`, so they are the
 * ones the tests exercise; this file only does the reading and the exiting.
 */
import { execFile } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import {
	RELEASE_PACKAGES,
	changelogProblems,
	distTagFor,
	manifestProblems,
	npmSupportsTrustedPublishing,
	parseReleaseTag,
	publishContextProblems,
	readCanonicalSource,
	releasePackageForTag,
	wrapperSdkProblems
} from './lib/release.mjs';

const execFileAsync = promisify(execFile);

const sdkDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const repoDir = join(sdkDir, '..');

// Importing the module would execute it; the version source must stay a read,
// exactly as the Makefile's sdk-version-check reads it.
const SDK_VERSION_PATTERN = /export const SDK_VERSION\s*=\s*["']([^"']+)/;

const workflowSentence = (pkg) =>
	`publishing happens only from the release workflow on a push of the matching ${pkg.tagPrefix} tag`;

function packageNamed(key) {
	const pkg = RELEASE_PACKAGES[key ?? 'flow-sdk'];
	if (!pkg) fail([`unknown package ${JSON.stringify(key)}; expected one of ${Object.keys(RELEASE_PACKAGES).join(', ')}`]);
	return pkg;
}

async function readJson(path) {
	return JSON.parse(await readFile(path, 'utf8'));
}

function fail(problems) {
	for (const problem of problems) process.stderr.write(`${problem}\n`);
	process.exit(1);
}

/**
 * `guard`: a laptop publish is refused, a dry run is allowed (npm exports
 * `npm_config_dry_run=true` to the hook during `npm publish --dry-run`, and a
 * dry run touches no registry).
 */
async function guard(key) {
	const pkg = packageNamed(key);
	if (process.env.npm_config_dry_run === 'true') {
		process.stdout.write('release guard: dry run; the publish context is not enforced for a dry run\n');
		return;
	}
	const manifest = await readJson(join(repoDir, pkg.dir, 'package.json'));
	const problems = publishContextProblems(process.env, manifest, pkg);
	if (problems.length > 0) fail([...problems, workflowSentence(pkg)]);
	process.stdout.write(`release guard: publish context is a push of ${pkg.tagPrefix}${manifest.version}\n`);
}

/**
 * `facts <tag>`: every release rule that can be checked without a registry, in
 * one place, so the workflow fails before it builds or publishes. On success it
 * prints ONLY the two `key=value` lines, because its stdout is appended to
 * $GITHUB_OUTPUT.
 */
async function facts(tag, key) {
	const pkg = releasePackageForTag(tag) ?? packageNamed(key);
	if (key !== undefined && packageNamed(key) !== pkg) {
		fail([`tag ${tag} releases ${pkg.name}, not ${packageNamed(key).name}; this job publishes ${packageNamed(key).name} only from ${packageNamed(key).tagPrefix} tags`]);
	}
	const packageDir = join(repoDir, pkg.dir);
	const [manifest, changelog, shippedLicence, rootLicence, coordinates, sdkManifest, sdkChangelog] = await Promise.all([
		readJson(join(packageDir, 'package.json')),
		readFile(join(packageDir, 'CHANGELOG.md'), 'utf8').catch(() => ''),
		readFile(join(packageDir, 'LICENSE'), 'utf8').catch(() => null),
		readFile(join(repoDir, 'LICENSE'), 'utf8'),
		readFile(join(repoDir, 'scripts', 'check-coordinates.sh'), 'utf8'),
		readJson(join(sdkDir, 'package.json')),
		readFile(join(sdkDir, 'CHANGELOG.md'), 'utf8')
	]);

	const problems = [];
	let version;
	try {
		({ version } = parseReleaseTag(tag, pkg.tagPrefix));
	} catch (error) {
		problems.push(error.message);
	}

	if (pkg.framework === null) {
		const versionSource = await readFile(join(sdkDir, 'src', 'version.ts'), 'utf8');
		const sourceVersion = (versionSource.match(SDK_VERSION_PATTERN) ?? [])[1];
		if (!sourceVersion) {
			problems.push('no `export const SDK_VERSION = "..."` line in sdk/src/version.ts');
		} else if (sourceVersion !== manifest.version) {
			problems.push(`sdk/src/version.ts SDK_VERSION (${sourceVersion}) != sdk/package.json version (${manifest.version}); bump both together`);
		}
	} else {
		problems.push(...wrapperSdkProblems(manifest, pkg, sdkManifest.version, sdkChangelog));
	}
	if (version !== undefined && version !== manifest.version) {
		problems.push(`tag ${tag} names version ${version} but ${pkg.dir}/package.json is ${manifest.version}; bump both together`);
	}
	if (shippedLicence !== rootLicence) {
		problems.push(`${pkg.dir}/LICENSE is not byte-identical to the repository LICENSE`);
	}
	problems.push(...changelogProblems(changelog, manifest.version).map((problem) => `${pkg.dir}/CHANGELOG.md: ${problem}`));
	problems.push(...manifestProblems(manifest, readCanonicalSource(coordinates), pkg));

	if (problems.length > 0) fail(problems);
	process.stdout.write(`version=${manifest.version}\ndist_tag=${distTagFor(manifest.version)}\n`);
}

/**
 * `sdk-published`: the registry half of what ties a wrapper to the SDK. The
 * wrapper was built and tested against the SDK in this tree, and its peer range
 * admits that version (`facts` checks both), so that exact version must be
 * installable before the wrapper is: otherwise a host following the wrapper's
 * README gets a peer that does not exist yet. A read of the public registry
 * with no credential; it changes nothing. When the tags are pushed together,
 * this fails until the sdk-v job has published, and re-running the wrapper's
 * job afterwards is the fix.
 */
async function sdkPublished() {
	const sdkManifest = await readJson(join(sdkDir, 'package.json'));
	const spec = `${sdkManifest.name}@${sdkManifest.version}`;
	let stdout;
	try {
		({ stdout } = await execFileAsync('npm', ['view', spec, 'version', '--json']));
	} catch (error) {
		fail([`npm view ${spec} failed, so the SDK this wrapper was built against is not known to be on npm: ${(error.stderr || error.message || '').trim()}`]);
	}
	let published = [];
	try {
		const parsed = JSON.parse(String(stdout).trim() || '[]');
		published = Array.isArray(parsed) ? parsed : [parsed];
	} catch {
		fail([`npm view ${spec} printed something other than JSON: ${String(stdout).trim()}`]);
	}
	if (!published.includes(sdkManifest.version)) {
		fail([
			`${spec} is not on npm yet. The wrapper is built and tested against that SDK; push and finish the sdk-v${sdkManifest.version} release first, then re-run this job.`
		]);
	}
	process.stdout.write(`${spec} is on npm\n`);
}

/**
 * `npm-version`: OIDC publishing and `npm trust` need npm 11.5.1; a runner on
 * an older npm would fail late, after every gate, so this fails first.
 */
async function npmVersion() {
	let current;
	try {
		current = (await execFileAsync('npm', ['--version'])).stdout.trim();
	} catch (error) {
		fail([`cannot run npm --version: ${error.message}`]);
	}
	if (!npmSupportsTrustedPublishing(current)) {
		fail([
			`npm ${current} does not support trusted publishing; npm 11.5.1 or later is required for OIDC provenance and \`npm trust\``
		]);
	}
	process.stdout.write(`npm ${current} supports trusted publishing\n`);
}

const [command, argument, extra] = process.argv.slice(2);

switch (command) {
	case 'guard':
		await guard(argument);
		break;
	case 'facts':
		if (!argument) fail(['usage: node scripts/release.mjs facts <tag> [package]']);
		await facts(argument, extra);
		break;
	case 'npm-version':
		await npmVersion();
		break;
	case 'sdk-published':
		await sdkPublished();
		break;
	default:
		fail([
			`usage: node scripts/release.mjs <guard [package]|facts <tag> [package]|npm-version|sdk-published> (got ${JSON.stringify(command ?? null)})`
		]);
}
