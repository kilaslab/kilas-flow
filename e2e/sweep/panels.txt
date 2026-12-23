import type { Page } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { audit, expect, prepare, settle, shot, test, write } from './lib';
import { createWorkflow } from '../helpers/seed';

// types.txt: one "type@version" per line, taken from GET /api/v1/node-types.
const TYPES = readFileSync(join(dirname(fileURLToPath(import.meta.url)), 'types.txt'), 'utf8').trim().split('\n');
const BATCH = 7;

const node = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
export const panelOf = (page: Page, name: string) => page.getByRole('region', { name: `${name} properties` });

async function saved(baseURL: string, id: string): Promise<any> {
	return (await (await fetch(`${baseURL}/api/v1/workflows/${id}`)).json()).latestVersion.document;
}

/** The panel at its full height: a tall window, a picture, the window back. */
async function tall(page: Page, name: string, file: string): Promise<{ scroll: number; client: number }> {
	const body = panelOf(page, name).locator('#node-tabpanel');
	const size = await body.evaluate((e) => ({ scroll: e.scrollHeight, client: e.clientHeight }));
	const grow = Math.max(0, size.scroll - size.client);
	if (grow > 0) {
		await page.setViewportSize({ width: 1440, height: Math.min(6000, 900 + grow + 20) });
		await page.waitForTimeout(150);
	}
	await shot(panelOf(page, name), file);
	if (grow > 0) await page.setViewportSize({ width: 1440, height: 900 });
	return size;
}

for (let start = 0; start < TYPES.length; start += BATCH) {
	const slice = TYPES.slice(start, start + BATCH);
	test(`panels ${start}`, async ({ page, server }) => {
		const errors = await prepare(page, { width: 1440, height: 900 });
		for (const entry of slice) {
			const [type, version] = entry.split('@');
			const file = entry.replace(/[^a-zA-Z0-9@]+/g, '_');
			const out: Record<string, unknown> = { entry };
			errors.length = 0;
			try {
				const NAME = 'Probe';
				const workflow = await createWorkflow(server.baseURL, {
					schemaVersion: 1, name: `Panel ${entry}`, settings: {}, connections: [],
					nodes: [{ id: 'probe', name: NAME, type, typeVersion: Number(version), position: { x: 0, y: 0 }, parameters: {} }]
				});
				await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
				await expect(node(page, 'probe')).toBeVisible();
				await node(page, 'probe').click({ position: { x: 12, y: 12 } });
				const panel = panelOf(page, NAME);
				await expect(panel).toBeVisible();
				await settle(page);
				out.width = (await panel.boundingBox())?.width;
				out.params = await tall(page, NAME, `rail/${file}`);
				out.audit = await audit(page, `section[aria-label="${NAME} properties"]`);
				out.selected = await panel.locator('[role="tab"][aria-selected="true"]').innerText();
				await panel.getByRole('tab', { name: 'Settings' }).click();
				await page.waitForTimeout(100);
				out.settings = await tall(page, NAME, `settings/${file}`);
				out.settingsText = (await panel.locator('#node-tabpanel').innerText()).slice(0, 1500);
				await panel.getByRole('tab', { name: 'Parameters' }).click();
				await page.waitForTimeout(50);
				out.text = (await panel.innerText()).slice(0, 4000);
				// An edit saves and survives a reload.
				const box = panel.locator('#node-tabpanel').locator('input[type="text"], input:not([type]), textarea').first();
				if (await box.count()) {
					const label = await box.evaluate((e: any) => e.labels?.[0]?.textContent ?? e.getAttribute('aria-label') ?? '');
					const number = (await box.getAttribute('inputmode')) === 'decimal';
					await box.fill(number ? '7' : 'kept text');
					await box.blur();
					const save = page.getByRole('button', { name: 'Save', exact: true });
					out.edit = { label, enabled: await save.isEnabled() };
					await save.click();
					await expect(save).toBeDisabled();
					await page.reload();
					await expect(node(page, 'probe')).toBeVisible();
					await node(page, 'probe').click({ position: { x: 12, y: 12 } });
					await expect(panel).toBeVisible();
					const again = panel.locator('#node-tabpanel').locator('input[type="text"], input:not([type]), textarea').first();
					out.edit = { label, back: await again.inputValue(), stored: JSON.stringify((await saved(server.baseURL, workflow.id)).nodes[0].parameters).slice(0, 300) };
				}
				// Full node view.
				await node(page, 'probe').dblclick({ position: { x: 12, y: 12 } });
				const view = page.getByTestId('node-view');
				await expect(view).toBeVisible({ timeout: 4000 });
				await page.waitForTimeout(250);
				await shot(page, `view/${file}`);
				out.viewAudit = await audit(page, '[data-testid="node-view"]');
				await page.keyboard.press('Escape');
				await expect(view).toHaveCount(0, { timeout: 3000 });
			} catch (error) {
				out.failed = String(error).slice(0, 600);
				await shot(page, `failed/${file}`).catch(() => undefined);
			}
			out.errors = [...errors];
			write(`data/${file}`, out);
		}
	});
}
