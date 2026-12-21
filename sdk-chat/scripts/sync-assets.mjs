/**
 * Copies the built widget into the directory the Go binary embeds.
 *
 * The binary serves the widget at /chat-widget/v1/<file> from a committed copy
 * of `dist/*.js` in internal/chatwidget/assets/v1, because a `go build` must
 * not need Node. This script writes that copy (`node scripts/sync-assets.mjs`)
 * or, with `--check`, fails when it differs from a fresh build in any file, so
 * a source change that was not synced cannot reach a release. Only the
 * JavaScript is copied: declarations and maps are of no use to a browser.
 *
 * Run it after `pnpm build`; `make chat-widget-build` and `make
 * chat-widget-check` do both.
 */
import { mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const distDir = resolve(here, '..', 'dist');
const assetsDir = resolve(here, '..', '..', 'internal', 'chatwidget', 'assets', 'v1');
const check = process.argv.includes('--check');

async function jsFiles(dir) {
	try {
		return (await readdir(dir, { withFileTypes: true }))
			.filter((entry) => entry.isFile() && entry.name.endsWith('.js'))
			.map((entry) => entry.name)
			.sort();
	} catch (error) {
		if (error.code === 'ENOENT') return [];
		throw error;
	}
}

const built = await jsFiles(distDir);
if (built.length === 0) {
	console.error(`sync-assets: no JavaScript in ${distDir}; run \`pnpm build\` first.`);
	process.exit(1);
}

if (check) {
	const committed = await jsFiles(assetsDir);
	const problems = [];
	for (const name of built) {
		if (!committed.includes(name)) {
			problems.push(`missing: ${name}`);
			continue;
		}
		const [fresh, copy] = await Promise.all([readFile(join(distDir, name)), readFile(join(assetsDir, name))]);
		if (!fresh.equals(copy)) problems.push(`differs: ${name}`);
	}
	for (const name of committed) if (!built.includes(name)) problems.push(`stale: ${name}`);
	if (problems.length > 0) {
		console.error('internal/chatwidget/assets/v1 does not match a fresh build of sdk-chat:');
		for (const problem of problems) console.error(`  ${problem}`);
		console.error('Run `make chat-widget-build` and commit the result.');
		process.exit(1);
	}
	console.log(`chat widget assets: ${built.length} files match the build`);
} else {
	await mkdir(assetsDir, { recursive: true });
	// Files the build no longer produces would otherwise stay embedded and
	// served under their old names.
	for (const name of await jsFiles(assetsDir)) if (!built.includes(name)) await rm(join(assetsDir, name));
	for (const name of built) await writeFile(join(assetsDir, name), await readFile(join(distDir, name)));
	console.log(`chat widget assets: synced ${built.length} files into internal/chatwidget/assets/v1`);
}
