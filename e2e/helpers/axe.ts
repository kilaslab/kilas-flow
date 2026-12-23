import type { Frame, Page } from '@playwright/test';
import axe from 'axe-core';

// Runs axe-core on what a page shows. The rules are the ones axe files under
// WCAG 2.0, 2.1 and 2.2, levels A and AA. A clean run says that these rules
// found nothing, not that the page conforms: axe sees about a third of what
// the guidelines ask (docs: guides/accessibility).

const WCAG = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

export interface Violation {
	rule: string;
	impact: string;
	help: string;
	/** Which elements, as "selector: why", cut to a readable length. */
	nodes: string[];
}

/**
 * Makes axe available on every page and frame this page opens from now on.
 * An init script, because the hosted pages' Content-Security-Policy refuses
 * a script tag.
 */
export async function installAxe(page: Page): Promise<void> {
	await page.addInitScript({ content: axe.source });
}

/**
 * What axe finds on a hosted page. Those are sandboxed: no script runs on them,
 * axe included, and an `evaluate` that waits for anything never returns. So
 * their markup, as it stands, is read into a page of its own and scanned there.
 */
export async function scanHosted(page: Page, options: { tags?: string[] } = {}): Promise<Violation[]> {
	const scheme = await page.evaluate(() => (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'));
	const copy = await page.context().newPage();
	try {
		await installAxe(copy);
		await copy.emulateMedia({ colorScheme: scheme });
		await copy.setViewportSize(page.viewportSize() ?? { width: 1280, height: 720 });
		await copy.goto('about:blank');
		await copy.setContent(await page.content());
		return await scan(copy, options);
	} finally {
		await copy.close();
	}
}

/** What axe finds in `target`; frames inside it are scanned by passing them. */
export async function scan(target: Page | Frame, options: { tags?: string[]; include?: string } = {}): Promise<Violation[]> {
	// Colours are read as painted, so a menu halfway through its fade counts
	// as low contrast: wait for the animations that end.
	await target.evaluate(async () => {
		const ending = document.getAnimations().filter((animation) => animation.effect?.getComputedTiming().iterations !== Infinity);
		await Promise.race([Promise.allSettled(ending.map((animation) => animation.finished)), new Promise((resolve) => setTimeout(resolve, 1000))]);
	});
	return target.evaluate(
		async ({ tags, include }) => {
			const { axe } = window as unknown as { axe: typeof import('axe-core') };
			const result = await axe.run(include ? { include: [include] } : document, { runOnly: { type: 'tag', values: tags }, iframes: false, resultTypes: ['violations'] });
			return result.violations.map((violation) => ({
				rule: violation.id,
				impact: violation.impact ?? 'unknown',
				help: violation.help,
				nodes: violation.nodes.map((node) => {
					const why = [...node.any, ...node.all, ...node.none].map((check) => check.message).join('; ');
					return `${node.target.flat().join(' > ')}: ${why}`.slice(0, 260);
				})
			}));
		},
		{ tags: options.tags ?? WCAG, include: options.include }
	);
}
