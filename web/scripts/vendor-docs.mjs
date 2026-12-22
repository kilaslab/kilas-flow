/**
 * Copies the Scalar API reference bundle, and the licences of the UI fonts,
 * into static/vendor/.
 *
 * The /docs page is served by the Go binary and must work with no network:
 * kilasflow ships as a self-contained binary and gets embedded into other
 * companies' products, where a third-party CDN in the request path is both an
 * availability risk and a privacy one. Huma's built-in docs renderer loads
 * Scalar from unpkg, so kilasflow serves its own page instead.
 *
 * The fonts are under the SIL Open Font License 1.1, whose second condition is
 * that every copy carries the copyright notice and the licence. The font files
 * reach the binary through app.css, so their LICENSE files are copied beside
 * the bundle and served at /vendor/fonts/<package>-LICENSE.txt.
 *
 * All of it is generated, not committed - static/vendor/ is gitignored and
 * this script runs on install and before every build.
 */

import { copyFile, mkdir, readFile, rm, stat } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const webDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');

// @scalar/api-reference is a direct dependency, so pnpm links it here.
// The package does not export ./package.json, so resolve the file directly.
const source = resolve(
	webDir,
	'node_modules/@scalar/api-reference/dist/browser/standalone.js'
);

const target = resolve(webDir, 'static/vendor/scalar.js');

try {
	await stat(source);
} catch {
	console.error(
		`vendor-docs: ${source} not found.\n` +
			'Run `pnpm install` first, or check that @scalar/api-reference is still ' +
			'published with dist/browser/standalone.js.'
	);
	process.exit(1);
}

await mkdir(dirname(target), { recursive: true });
await copyFile(source, target);

const { size } = await stat(target);
console.log(`vendored scalar.js (${(size / 1024 / 1024).toFixed(1)} MB) -> static/vendor/`);

// Every @fontsource package in package.json, so a font added later cannot ship
// without its licence. The directory is rebuilt so a removed font's goes too.
const { devDependencies = {}, dependencies = {} } = JSON.parse(await readFile(resolve(webDir, 'package.json'), 'utf8'));
const fonts = Object.keys({ ...dependencies, ...devDependencies }).filter((name) => /^@fontsource(-variable)?\//.test(name));
const licences = resolve(webDir, 'static/vendor/fonts');

await rm(licences, { recursive: true, force: true });
await mkdir(licences, { recursive: true });
for (const font of fonts) {
	await copyFile(resolve(webDir, 'node_modules', font, 'LICENSE'), resolve(licences, `${font.split('/')[1]}-LICENSE.txt`));
}
console.log(`vendored ${fonts.length} font licences -> static/vendor/fonts/`);
