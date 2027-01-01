import { cp, mkdtemp, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';

import { loadDocPage, repoDir, sh, shBackground, type BackgroundShell } from '../helpers/doc-snippets';
import { expect, shoot, test } from './kit';

// guides/embed-quickstart, with the page's own commands in a copy of sdk/.

test('embed quickstart', async ({ page }) => {
	test.setTimeout(240_000);
	const doc = await loadDocPage('docs/src/content/docs/guides/embed-quickstart.md');
	const checkout = await mkdtemp(join(tmpdir(), 'kilasflow-pictures-'));
	const running: BackgroundShell[] = [];
	try {
		await symlink(join(repoDir, 'bin'), join(checkout, 'bin'));
		await cp(join(repoDir, 'sdk'), join(checkout, 'sdk'), { recursive: true, filter: (source) => !['node_modules', 'dist'].includes(basename(source)) });
		await sh(doc.block('settings'), { cwd: checkout });
		running.push(await shBackground(doc.block('server'), { cwd: checkout, ready: /http server listening/ }));
		await sh(doc.block('provision'), { cwd: checkout });
		running.push(await shBackground(doc.block('host'), { cwd: checkout, ready: /Reference host on/ }));
		await page.setViewportSize({ width: 1040, height: 800 });
		await page.goto('http://localhost:4174/t/acme');
		const frame = page.frameLocator('#editor iframe');
		const trigger = frame.locator('.svelte-flow__node').filter({ hasText: 'Signup webhook' });
		await expect(trigger).toBeVisible({ timeout: 30_000 });
		await trigger.hover();
		const plus = frame.getByRole('button', { name: 'Add a step after Signup webhook', exact: true });
		await shoot(page, 'embed-host', { marks: [plus, page.getByRole('button', { name: 'Fire signup webhook' })], settle: 900 });
	} finally {
		for (const one of running.reverse()) await one.stop();
		await rm(checkout, { recursive: true, force: true });
	}
});
