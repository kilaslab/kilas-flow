import type { Frame, Page } from '@playwright/test';
import { installAxe, scan, scanHosted } from '../helpers/axe';
import { audit, prepare, shot, tabOrder, write, type Look } from './lib';
const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'];
export const who = (t: Page | Frame) => t.evaluate(() => { let e = document.activeElement as HTMLElement | null; while (e?.shadowRoot?.activeElement) e = e.shadowRoot.activeElement as HTMLElement; if (!e || e === document.body) return 'BODY'; return `${e.tagName.toLowerCase()}${e.getAttribute('role') ? `(${e.getAttribute('role')})` : ''}[${(e.getAttribute('aria-label') ?? (e as any).labels?.[0]?.textContent ?? e.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 60)}]`; });
export class Book {
	out: any = { scans: {}, notes: {}, fails: {} };
	constructor(public page: Page, public name: string) {}
	static async start(page: Page, name: string, look: Look): Promise<Book> { await installAxe(page); const b = new Book(page, name); b.out.errors = await prepare(page, { width: 1440, height: 900, ...look }); return b; }
	hosted = false;
	async scan(key: string, target: Page | Frame = this.page) {
		const v = await (this.hosted ? scanHosted(this.page, { tags: TAGS }) : scan(target, { tags: TAGS })).catch((e) => [{ rule: 'SCAN FAILED', impact: '', help: String(e).slice(0, 200), nodes: [] }]);
		const facts = await target.evaluate(() => ({ lang: document.documentElement.lang, title: document.title, h: [...document.querySelectorAll('h1,h2,h3,h4')].filter((h) => (h as HTMLElement).offsetParent).map((h) => `${h.tagName} ${h.textContent?.trim().slice(0, 40)}`), over: document.documentElement.scrollWidth - innerWidth })).catch(() => null);
		this.out.scans[key] = { v, ...facts };
		await shot(this.page, `${this.name}/${key}`).catch(() => undefined);
		this.save();
	}
	async step(key: string, act: () => Promise<unknown>, scanIt = true) {
		try { const r = await act(); await this.page.waitForTimeout(350); if (scanIt) await this.scan(key); if (r !== undefined) this.out.notes[key] = r; } catch (e) { this.out.fails[key] = String(e).slice(0, 300); await shot(this.page, `${this.name}/FAILED-${key}`).catch(() => undefined); this.save(); }
	}
	async note(key: string, act: () => Promise<unknown>) { return this.step(key, act, false).then(() => this.save()); }
	/** 320 px wide, text spacing of 1.4.12, both as extra looks on the same page. */
	async stress(key: string) {
		const size = this.page.viewportSize()!;
		await this.note(`${key} reflow320`, async () => { await this.page.setViewportSize({ width: 320, height: 640 }); await this.page.waitForTimeout(400); await shot(this.page, `${this.name}/${key}-320`); const a = await audit(this.page); return { pageOverflow: a.pageOverflow, outside: a.outside, cut: a.cut }; });
		await this.page.setViewportSize(size);
		if (this.hosted) return;
		await this.note(`${key} spacing`, async () => { const before = (await audit(this.page)).cut ?? []; const s = await this.page.addStyleTag({ content: '*{line-height:1.5!important;letter-spacing:.12em!important;word-spacing:.16em!important}p{margin-bottom:2em!important}' }).catch(() => null); await this.page.waitForTimeout(200); const a = await audit(this.page); await shot(this.page, `${this.name}/${key}-spacing`); await s?.evaluate((e) => (e as Element).remove()); return { newCut: (a.cut ?? []).filter((c) => !before.some((b) => b.split(']')[0] === c.split(']')[0])), outside: a.outside, covered: a.covered }; });
	}
	/** Targets under 24x24 with no 24 px circle free around them (2.5.8, roughly). */
	small(key: string) {
		return this.note(`${key} small`, () => this.page.evaluate(() => {
			const all = [...document.querySelectorAll<HTMLElement>('button,a[href],input:not([type=hidden]),select,textarea,[role=button],[role=tab],[role=switch],[role=checkbox],[role=menuitem],[role=option],[tabindex="0"]')].filter((e) => { const b = e.getBoundingClientRect(); const s = getComputedStyle(e); return b.width > 1 && b.height > 1 && s.visibility !== 'hidden' && Number(s.opacity) > 0 && !e.closest('[aria-hidden=true]'); });
			const boxes = all.map((e) => e.getBoundingClientRect());
			return all.flatMap((e, i) => { const b = boxes[i]; if (b.width >= 23.9 && b.height >= 23.9) return []; const cx = b.x + b.width / 2, cy = b.y + b.height / 2; const hit = all.find((o, j) => { if (j === i || o.contains(e) || e.contains(o)) return false; const q = boxes[j]; const dx = Math.max(q.x - cx, 0, cx - q.right), dy = Math.max(q.y - cy, 0, cy - q.bottom); return Math.hypot(dx, dy) < 12; }); return hit ? [`${e.tagName}[${(e.getAttribute('aria-label') ?? e.textContent ?? '').trim().slice(0, 40)}] ${Math.round(b.width)}x${Math.round(b.height)} near ${hit.tagName}[${(hit.getAttribute('aria-label') ?? hit.textContent ?? '').trim().slice(0, 30)}]`] : []; }).slice(0, 30);
		}));
	}
	tabs(key: string, n: number) { return this.note(`${key} tabs`, () => tabOrder(this.page, n)); }
	tree(key: string, sel = 'body') { return this.note(`${key} tree`, () => this.page.locator(sel).first().ariaSnapshot()); }
	save() { write(`${this.name}/book`, this.out); }
}
