import { existsSync, readFileSync } from 'node:fs';
import { defineHastPlugin } from 'satteri';

/**
 * One line of Markdown for a picture of the editor in both themes.
 *
 * `make docs-pictures` writes every picture twice, `<name>-light.webp` and
 * `<name>-dark.webp`, at two pixels to one. A page names the light one:
 *
 *   ![What the picture shows](../../../assets/guides/<name>-light.webp)
 *
 * The first plugin tells Astro about the dark file, so it is built and hashed
 * like the other. The second puts both on the page, at the size they have in
 * the editor. The stylesheet shows the one of the reader's theme, and a browser
 * doesn't download a lazy picture that has no box.
 *
 * A picture with numbers on it says in its text what they mean, and the reader
 * sees that below the picture:
 *
 *   ![The Credentials page: 1, Credentials in the menu. 2, New credential](…)
 */
const LIGHT = /^(?:.*\/)?assets\/(.+)-light\.webp$/;
const darkOf = (url) => url.replace(/-light\.webp$/, '-dark.webp');

const collect = {
	name: 'kilasflow-pictures-collect',
	image(node, ctx) {
		const name = LIGHT.exec(node.url)?.[1];
		if (!name) return;
		if (!existsSync(new URL(`../src/assets/${name}-dark.webp`, import.meta.url))) throw new Error(`The picture ${name} has no dark version. Take it again with \`make docs-pictures\`.`);
		ctx.data.astro?.localImagePaths.add(darkOf(node.url));
	},
};

const text = (value) => ({ type: 'text', value });
const element = (tagName, className, children) => ({ type: 'element', tagName, properties: className ? { className: [className] } : {}, children });

const both = defineHastPlugin({
	name: 'kilasflow-pictures',
	element: {
		filter: ['img'],
		visit(node, ctx) {
			const { src, alt, className, class: known } = node.properties ?? {};
			const name = typeof src === 'string' ? LIGHT.exec(src)?.[1] : undefined;
			if (!name || className || known) return;
			const [, shows = alt, numbers] = /^(.*?)[:.] (1, .+)$/.exec(alt) ?? [];
			const key = numbers ? [element('span', 'shot-key', numbers.split(/\.? (?=\d, )/).map((entry) => element('span', undefined, [element('b', undefined, [text(entry[0])]), text(` ${entry[3].toUpperCase()}${entry.slice(4)} `)])))] : [];
			const one = (theme, url) => ({
				type: 'element',
				tagName: 'img',
				properties: { src: url, alt: shows, class: `shot on-${theme}`, style: `--natural:${width(name, theme) / 2}px` },
				children: [],
			});
			ctx.replaceNode(node, [one('light', src), one('dark', darkOf(src)), ...key]);
		},
	},
});

/** The width in a WebP file's header. */
function width(name, theme) {
	const file = readFileSync(new URL(`../src/assets/${name}-${theme}.webp`, import.meta.url));
	const kind = file.toString('latin1', 12, 16);
	if (kind === 'VP8X') return file.readUIntLE(24, 3) + 1;
	if (kind === 'VP8L') return (file.readUInt16LE(21) & 0x3fff) + 1;
	return file.readUInt16LE(26) & 0x3fff;
}

export const pictures = { mdast: [collect], hast: [both] };
