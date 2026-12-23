import type { Page } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { audit, expect, prepare, shot, test, write } from './lib';
import { createWorkflow } from '../helpers/seed';

const COMBOS = JSON.parse(readFileSync(join(dirname(fileURLToPath(import.meta.url)), 'combos.json'), 'utf8')) as [string, number, Record<string, string>][];
const node = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
const BATCH = 44;
for (let start = 0; start < COMBOS.length; start += BATCH) {
	test(`ops ${start}`, async ({ page, server }) => {
		const errors = await prepare(page, { width: 1440, height: 1900 });
		const out: unknown[] = [];
		for (let i = start; i < Math.min(COMBOS.length, start + BATCH); i += 1) {
			const [type, version, parameters] = COMBOS[i];
			const name = `${type.replace(/^kilasflow\./, '')}@${version}--${Object.values(parameters).join('-').replace(/[^a-zA-Z0-9-]+/g, '_')}`.slice(0, 120);
			errors.length = 0;
			try {
				const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name, settings: {}, connections: [], nodes: [{ id: 'probe', name: 'Probe', type, typeVersion: version, position: { x: 0, y: 0 }, parameters }] });
				await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
				await expect(node(page, 'probe')).toBeVisible();
				await node(page, 'probe').click({ position: { x: 12, y: 12 } });
				const panel = page.getByRole('region', { name: 'Probe properties' });
				await expect(panel).toBeVisible();
				await page.waitForTimeout(200);
				await shot(panel, `ops/${name}`);
				out.push({ type, version, parameters, text: (await panel.locator('#node-tabpanel').innerText()).replace(/\nFixed\nExpression/g, '').slice(0, 1800), audit: await audit(page, 'section[aria-label="Probe properties"]'), errors: errors.filter((e) => !e.includes('502')) });
			} catch (error) {
				out.push({ type, version, parameters, failed: String(error).slice(0, 400) });
			}
		}
		write(`opsdata/${start}`, out);
	});
}
