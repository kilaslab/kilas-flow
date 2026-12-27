import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

import type { Locator, Page } from '@playwright/test';

import { test } from '../fixtures';
import { apiJson } from '../fixtures/datastore';
import { createWorkflow } from '../helpers/seed';
import type { E2EServer } from '../helpers/server';
import type { StubServer } from '../helpers/stub';
import { OUT } from './lib';

export { test };
export { apiJson, createWorkflow };

/** One scenario: a log, checks that never stop it, pictures, and every console error, page error and failed request. */
export class Hunt {
	n = 0;
	errors: string[] = [];
	last = '';
	constructor(public page: Page, public name: string, public server: E2EServer, public stub: StubServer) {
		mkdirSync(join(OUT, name), { recursive: true });
		this.watch(page);
	}
	watch(page: Page, who = '') {
		page.on('console', (m) => (m.type() === 'error' || m.type() === 'warning') && this.err(`${who}${m.type()}: ${m.text().slice(0, 300)}`));
		page.on('pageerror', (e) => this.err(`${who}pageerror: ${String(e.stack ?? e).slice(0, 500)}`));
		page.on('response', (r) => r.status() >= 400 && this.err(`${who}HTTP ${r.status()} ${r.request().method()} ${r.url().replace(/^https?:\/\/[^/]+/, '')}`));
	}
	err(line: string) {
		this.errors.push(line);
		this.log(`   ERR ${line}`);
	}
	log(line: string) {
		appendFileSync(join(OUT, this.name, 'log.txt'), `${line}\n`);
	}
	check(what: string, ok: boolean, detail: unknown = '') {
		const text = typeof detail === 'string' ? detail : JSON.stringify(detail);
		this.log(`${ok ? 'ok  ' : 'BAD '} ${what}${text ? `: ${text.slice(0, 900)}` : ''}`);
	}
	/** Runs a step; what it throws is written down and the next step goes on. */
	async step<T>(what: string, action: () => Promise<T>): Promise<T | undefined> {
		try {
			const value = await action();
			this.log(`--- ${what}`);
			return value;
		} catch (error) {
			this.log(`FAIL ${what}: ${String(error).replace(/\u001b\[\d+m/g, '').split('\n').slice(0, 5).join(' / ').slice(0, 500)}`);
			await this.shot(`fail-${what.replace(/\W+/g, '-').slice(0, 40)}`);
			return undefined;
		}
	}
	async shot(name: string, target: Page | Locator = this.page) {
		this.n += 1;
		name = name.replace(/[^\w.-]+/g, '-');
		await target.screenshot({ path: join(OUT, this.name, `${String(this.n).padStart(2, '0')}-${name}.jpg`), type: 'jpeg', quality: 72, animations: 'disabled', timeout: 5000 }).catch((e) => this.log(`   no picture ${name}: ${String(e).slice(0, 80)}`));
	}
	write(name: string, value: unknown) {
		name = name.replace(/[^\w.-]+/g, '-');
		writeFileSync(join(OUT, this.name, name), typeof value === 'string' ? value : JSON.stringify(value, null, 1));
	}
	get base() {
		return this.server.baseURL;
	}
	api(method: string, path: string, body?: unknown, want = 200) {
		return apiJson(this.base, method, path, body, want);
	}
	async make(document: any): Promise<string> {
		return (await createWorkflow(this.base, document)).id;
	}
	async stored(id: string): Promise<any> {
		return (await this.api('GET', `/workflows/${id}`)).latestVersion.document;
	}
	canvas(page = this.page) {
		return page.getByTestId('workflow-canvas');
	}
	node(id: string, page = this.page) {
		return this.canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
	}
	async open(id: string, page = this.page) {
		await page.goto(`${this.base}/app/workflows/${id}`);
		await page.getByTestId('toolbar-save').waitFor();
		await page.waitForTimeout(400);
	}
	/** Saves what is on the canvas when there is something to save, and reads back what the server holds. */
	async save(id: string, page = this.page): Promise<any> {
		const button = page.getByTestId('toolbar-save');
		if (await button.isEnabled()) {
			const done = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes(`/workflows/${id}`), { timeout: 8000 }).catch(() => null);
			await page.keyboard.press('ControlOrMeta+s');
			const response = await done;
			if (!response) this.log('   (no save request seen)');
			await page.waitForTimeout(150);
		}
		return this.stored(id);
	}
	/** Focus on the canvas with nothing selected. */
	async clear(page = this.page) {
		const box = (await this.canvas(page).boundingBox())!;
		await page.mouse.click(box.x + 24, box.y + box.height * 0.45);
		await page.waitForTimeout(80);
	}
	async drag(from: { x: number; y: number }, to: { x: number; y: number }, page = this.page) {
		await page.mouse.move(from.x, from.y);
		await page.mouse.down();
		await page.mouse.move((from.x + to.x) / 2, (from.y + to.y) / 2, { steps: 5 });
		await page.mouse.move(to.x, to.y, { steps: 5 });
		await page.mouse.up();
	}
	async centre(l: Locator) {
		const b = (await l.boundingBox())!;
		return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
	}
	/**
	 * Does `action`, saves, takes it back with Undo until the server holds what
	 * it held before, then redoes: the three documents must be the same two.
	 */
	async undoable(id: string, what: string, action: () => Promise<unknown>, most = 6) {
		await this.step(`undoable ${what}`, async () => {
			const before = norm(await this.save(id));
			await action();
			await this.page.waitForTimeout(850);
			const after = norm(await this.save(id));
			if (after === before) {
				this.check(`${what} changes the document`, false, 'nothing changed');
				await this.shot(`nochange-${what.replace(/\W+/g, '-')}`);
				return;
			}
			await this.clear();
			let steps = 0;
			let now = after;
			while (now !== before && steps < most) {
				if (!(await this.page.getByTestId('undo-toolbar').isEnabled())) break;
				await this.page.getByTestId('undo-toolbar').click();
				steps += 1;
				await this.page.waitForTimeout(150);
				now = norm(await this.save(id));
			}
			this.check(`undo ${what}`, now === before, now === before ? `${steps} step(s)` : diff(before, now));
			for (let i = 0; i < steps; i += 1) {
				if (await this.page.getByTestId('redo-toolbar').isEnabled()) await this.page.getByTestId('redo-toolbar').click();
				await this.page.waitForTimeout(120);
			}
			now = norm(await this.save(id));
			this.check(`redo ${what}`, now === after, now === after ? '' : diff(after, now));
		});
	}
}

export function norm(document: any): string {
	const sorted = (value: any): any => (Array.isArray(value) ? value.map(sorted) : value && typeof value === 'object' ? Object.fromEntries(Object.keys(value).sort().map((k) => [k, sorted(value[k])])) : value);
	return JSON.stringify(sorted(document), null, 1);
}
export function diff(a: string, b: string): string {
	const [x, y] = [a.split('\n'), b.split('\n')];
	const inX = x.filter((l) => !y.includes(l)).slice(0, 8).map((l) => l.trim());
	const inY = y.filter((l) => !x.includes(l)).slice(0, 8).map((l) => l.trim());
	return `missing ${JSON.stringify(inX)} extra ${JSON.stringify(inY)}`;
}

export function scene(name: string, action: (h: Hunt) => Promise<void>) {
	test(name, async ({ page, server, stub, browserName }) => {
		const h = new Hunt(page, browserName === 'chromium' ? name : `${name}-${browserName}`, server, stub);
		await page.addInitScript(() => {
			try {
				localStorage.setItem('kilasflow.whatsnew', 'x');
			} catch {
				/* frame */
			}
		});
		try {
			await action(h);
		} catch (error) {
			h.log(`STOPPED ${String((error as Error).stack ?? error).replace(/\u001b\[\d+m/g, '').slice(0, 900)}`);
			await h.shot('stopped');
		}
		h.log(`errors: ${h.errors.length}`);
	});
}

export const n = (id: string, name: string, type: string, x: number, y: number, parameters: any = {}, typeVersion = 1) => ({ id, name, type: `kilasflow.${type}`, typeVersion, position: { x, y }, parameters });
export const wire = (from: string, to: string, port = 'main', target = 'main', kind = 'main') => ({ id: `${from}-${port}-${to}-${target}`, kind, source: { nodeId: from, port }, target: { nodeId: to, port: target } });
export const flow = (name: string, nodes: any[], connections: any[] = [], settings = {}) => ({ schemaVersion: 1, name, nodes, connections, settings });
