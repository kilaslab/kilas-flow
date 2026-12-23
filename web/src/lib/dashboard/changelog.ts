/**
 * Reads the repository's CHANGELOG.md for the Help menu's "What's new"
 * (FEAT-p01rcw).
 *
 * vite.config.ts runs `parseLatestRelease` over the file when the web app is
 * built and inlines the result as `__KF_CHANGELOG__`, so the dialog shows the
 * entries the build was made from and no copy of them is kept in web/. This
 * module is imported by that config, so it must stay free of `#lib` imports.
 */

/** One changelog entry: its paragraph, and the nested bullets under it. */
export interface ChangelogItem {
	text: string;
	details: string[];
}

export interface ChangelogSection {
	/** The Keep a Changelog heading: Added, Changed, Fixed and so on. */
	title: string;
	items: ChangelogItem[];
	/** Entries of this section left out of `items`, which holds the newest. */
	earlier: number;
}

export interface ChangelogRelease {
	/** The release heading as written: `Unreleased` or a version number. */
	version: string;
	date: string | null;
	sections: ChangelogSection[];
}

/** How many entries of each section the dialog shows; the rest stay in the file. */
export const ENTRIES_PER_SECTION = 3;

const RELEASE_HEADING = /^## \[([^\]]+)\](?:\s+-\s+(\S+))?\s*$/;
const SECTION_HEADING = /^### (.+?)\s*$/;

/**
 * The newest release in the file that has entries, each section cut to its
 * first `perSection` entries (the file is kept newest first). Null when no
 * release has an entry.
 *
 * `[Unreleased]` counts as a release: until a tag is cut it is what the build
 * contains, and once it is empty the newest tagged release is read instead.
 */
export function parseLatestRelease(markdown: string, perSection = ENTRIES_PER_SECTION): ChangelogRelease | null {
	let release: ChangelogRelease | null = null;
	let section: ChangelogSection | null = null;
	let item: ChangelogItem | null = null;
	// True while the text being read belongs to a nested bullet.
	let nested = false;

	const hasEntries = () => release !== null && release.sections.some((entry) => entry.items.length > 0);

	for (const line of markdown.split(/\r?\n/)) {
		const releaseHeading = RELEASE_HEADING.exec(line);
		if (releaseHeading || /^## /.test(line)) {
			if (hasEntries()) break;
			release = releaseHeading ? { version: releaseHeading[1], date: releaseHeading[2] ?? null, sections: [] } : null;
			section = null;
			item = null;
			continue;
		}
		if (!release) continue;

		const sectionHeading = SECTION_HEADING.exec(line);
		if (sectionHeading) {
			// The file may repeat a heading; its entries belong to one section.
			const title = sectionHeading[1];
			section = release.sections.find((entry) => entry.title === title) ?? null;
			if (!section) {
				section = { title, items: [], earlier: 0 };
				release.sections.push(section);
			}
			item = null;
			continue;
		}
		if (!section) continue;

		if (line.startsWith('- ')) {
			item = { text: line.slice(2).trim(), details: [] };
			section.items.push(item);
			nested = false;
		} else if (item && /^\s+- /.test(line)) {
			item.details.push(line.replace(/^\s+- /, '').trim());
			nested = true;
		} else if (item && line.trim() !== '') {
			// A wrapped line continues whatever was being written.
			if (nested) item.details[item.details.length - 1] += ` ${line.trim()}`;
			else item.text += ` ${line.trim()}`;
		}
	}

	if (!release || !hasEntries()) return null;
	release.sections = release.sections
		.filter((entry) => entry.items.length > 0)
		.map((entry) => ({
			title: entry.title,
			items: entry.items.slice(0, perSection),
			earlier: Math.max(0, entry.items.length - perSection)
		}));
	return release;
}

/** A run of an entry's text, as the changelog's inline Markdown marks it. */
export type InlinePart =
	| { kind: 'text' | 'code' | 'strong' | 'em'; text: string }
	| { kind: 'link'; text: string; href: string };

const INLINE = /`([^`]+)`|\*\*([^*]+)\*\*|\[([^\]]+)\]\(([^)\s]+)\)|(?<![\w*])\*([^*\s](?:[^*]*[^*\s])?)\*(?![\w*])/g;

/**
 * Splits an entry into plain text, `code`, **strong**, *emphasis* and [links](…), the only
 * inline Markdown the changelog uses, so the dialog renders them as elements
 * and never as HTML. A link that is not an absolute http(s) address (the file
 * links to repository paths) keeps its text and loses its target.
 */
export function inlineParts(text: string): InlinePart[] {
	const parts: InlinePart[] = [];
	let last = 0;
	for (const match of text.matchAll(INLINE)) {
		if (match.index > last) parts.push({ kind: 'text', text: text.slice(last, match.index) });
		if (match[1] !== undefined) parts.push({ kind: 'code', text: match[1] });
		else if (match[2] !== undefined) parts.push({ kind: 'strong', text: match[2] });
		else if (match[5] !== undefined) parts.push({ kind: 'em', text: match[5] });
		else if (/^https?:\/\//.test(match[4])) parts.push({ kind: 'link', text: match[3], href: match[4] });
		else parts.push({ kind: 'text', text: match[3] });
		last = match.index + match[0].length;
	}
	if (last < text.length) parts.push({ kind: 'text', text: text.slice(last) });
	return parts;
}
