// Fails when a page of the built site points at something the build did not
// produce: a page, a file or an anchor.
//
// starlight-links-validator covers the links in Markdown. The header, the
// footer and the home page are Astro components it never sees, and pictures,
// recordings and fonts are not links to it. This reads the HTML that ships.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const dist = fileURLToPath(new URL('../dist/', import.meta.url));
const base = (process.env.DOCS_BASE || '/kilas-flow').replace(/\/$/, '');

const pages = [];
(function walk(dir) {
	for (const name of readdirSync(dir)) {
		const path = join(dir, name);
		if (statSync(path).isDirectory()) walk(path);
		else if (name.endsWith('.html')) pages.push(path);
	}
})(dist);

const html = new Map(pages.map((path) => [path, readFileSync(path, 'utf8')]));
const ids = new Map();
const idsOf = (path) => {
	if (!ids.has(path)) ids.set(path, new Set([...html.get(path).matchAll(/\sid="?([^"\s>]+)/g)].map((match) => match[1])));
	return ids.get(path);
};

const broken = [];
let checked = 0;
for (const [path, source] of html) {
	const from = relative(dist, path);
	const targets = new Set();
	const body = source.replace(/<pre[\s\S]*?<\/pre>/g, '');
	for (const [, value] of body.matchAll(/\s(?:href|src|poster)="([^"]*)"/g)) targets.add(value);
	for (const [, value] of body.matchAll(/\ssrcset="([^"]*)"/g)) for (const one of value.split(',')) targets.add(one.trim().split(/\s+/)[0]);
	for (const raw of targets) {
		const target = raw.replaceAll('&amp;', '&');
		if (/^(?!\/)[a-z][a-z0-9+.-]*:|^\/\//i.test(target) || target === '') continue;
		checked += 1;
		const [address, hash] = target.split('#');
		let file = path;
		if (address) {
			if (!address.startsWith(`${base}/`) && address !== base) {
				broken.push(`${from}: ${target} is outside ${base || '/'}`);
				continue;
			}
			file = join(dist, decodeURIComponent(address.slice(base.length).split('?')[0]));
			if (existsSync(file) && statSync(file).isDirectory()) file = join(file, 'index.html');
			if (!existsSync(file)) {
				broken.push(`${from}: ${target} does not exist`);
				continue;
			}
		}
		if (hash && html.has(file) && !idsOf(file).has(decodeURIComponent(hash))) broken.push(`${from}: ${target} has no such anchor`);
	}
}

if (broken.length > 0) {
	console.error(`${broken.length} broken links in the built site:\n${[...new Set(broken)].slice(0, 50).join('\n')}`);
	process.exit(1);
}
console.log(`Checked ${checked} links in ${pages.length} built pages: all resolve.`);
