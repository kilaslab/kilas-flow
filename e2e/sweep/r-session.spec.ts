import { startServer } from '../helpers/server';
import { flow, Hunt, n, scene, wire } from './hunt';

const EMAIL = 'ayu@example.com';
const PASSWORD = 'correct horse battery';
const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 500);
const api = async (p: any, base: string, method: string, path: string, data?: unknown) => { const r = await p.request.fetch(`${base}/api/v1${path}`, { method, data }); return r.status() === 204 ? null : r.json(); };

/** Signs in on a server with accounts; expires by taking the cookie away. */
async function own(h: Hunt) {
	const server = await startServer({ signIn: 'auto' });
	const p = h.page;
	await p.goto(server.baseURL);
	await p.getByLabel('Email', { exact: true }).fill(EMAIL);
	await p.getByLabel('Password', { exact: true }).fill(PASSWORD);
	await p.getByRole('button', { name: 'Create account', exact: true }).click();
	await p.waitForURL(/\/app\/workflows$/);
	return server;
}

scene('session-ends', async (h) => {
	const server = await own(h);
	const p = h.page;
	const c = p.context();
	const signInElsewhere = async () => {
		const t = await c.newPage();
		await t.goto(`${server.baseURL}/login`);
		await t.getByLabel('Email', { exact: true }).fill(EMAIL);
		await t.getByLabel('Password', { exact: true }).fill(PASSWORD);
		await t.getByRole('button', { name: 'Sign in', exact: true }).click();
		await t.waitForURL(/\/app\/workflows$/);
		await t.close();
	};
	await h.step('node view, typing', async () => {
		const w = await api(p, server.baseURL, 'POST', '/workflows', flow('Orders', [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'HTTP Request', 'httpRequest', 240, 0, { url: 'https://example.com', method: 'GET' })], [wire('m', 'h')]));
		await p.goto(`${server.baseURL}/app/workflows/${w.id}`);
		await p.locator('.svelte-flow__node[data-id="h"]').dblclick();
		await p.waitForTimeout(500);
		const url = p.getByTestId('node-view').getByRole('textbox', { name: /url/i }).first();
		await url.click();
		await p.keyboard.press('End');
		await p.keyboard.type('/a');
		await c.clearCookies();
		await p.keyboard.type('/b');
		await p.keyboard.press('ControlOrMeta+s');
		await p.waitForTimeout(900);
		await h.shot('ended-in-node-view');
		h.log(`at ${p.url()} text ${await url.inputValue().catch(() => url.innerText())}`);
		await p.keyboard.press('Escape');
		await p.waitForTimeout(300);
		await h.shot('ended-on-canvas');
		h.log(text(await p.locator('body').innerText()));
		await signInElsewhere();
		await p.bringToFront();
		await p.keyboard.press('ControlOrMeta+s');
		await p.waitForTimeout(1000);
		await h.shot('signed-in-again-and-saved');
		h.log(`stored ${JSON.stringify((await api(p, server.baseURL, 'GET', `/workflows/${w.id}`)).latestVersion.document.nodes[1].parameters)}`);
		h.check('the notice about the ended session has gone', !(await p.locator('body').innerText()).match(/session (has )?ended|signed out/i));
	});
	await h.step('run without a session', async () => {
		await c.clearCookies();
		await p.getByTestId('canvas-execute').click();
		await p.waitForTimeout(900);
		await h.shot('run');
		h.log(`at ${p.url()} ${text(await p.locator('body').innerText())}`);
	});
	await signInElsewhere();
	await h.step('credential form', async () => {
		await p.goto(`${server.baseURL}/credentials`);
		await p.getByRole('button', { name: /new credential/i }).first().click();
		await p.locator('#credential-name').fill('Mine');
		await c.clearCookies();
		await p.getByRole('button', { name: /^save/i }).click();
		await p.waitForTimeout(700);
		await h.shot('credential');
		h.log(`at ${p.url()} name ${await p.locator('#credential-name').inputValue()}`);
	});
	await signInElsewhere();
	await h.step('list, then a data table being edited', async () => {
		const s = await api(p, server.baseURL, 'POST', '/datastores', { name: 'Kontak' });
		await api(p, server.baseURL, 'POST', `/datastores/${s.id}/columns`, { name: 'nama', type: 'string' });
		await api(p, server.baseURL, 'POST', `/datastores/${s.id}/rows`, { values: { nama: 'Rina' } });
		await p.goto(`${server.baseURL}/datastores/${s.id}`);
		await p.waitForTimeout(500);
		await p.getByRole('button', { name: /^Edit nama/ }).first().click();
		await c.clearCookies();
		await p.keyboard.type(' panjang');
		await p.keyboard.press('Enter');
		await p.waitForTimeout(700);
		await h.shot('cell');
		h.log(`at ${p.url()} ${text(await p.locator('main').innerText())}`);
	});
	await h.step('list page', async () => {
		await signInElsewhere();
		await p.goto(`${server.baseURL}/executions?status=failed`);
		await c.clearCookies();
		await p.getByRole('button', { name: /refresh/i }).first().click().catch(() => p.reload());
		await p.waitForURL(/\/login/, { timeout: 8000 }).catch(() => undefined);
		h.log(`at ${p.url()}`);
		await p.getByLabel('Email', { exact: true }).fill(EMAIL);
		await p.getByLabel('Password', { exact: true }).fill(PASSWORD);
		await p.getByRole('button', { name: 'Sign in', exact: true }).click();
		await p.waitForTimeout(1200);
		h.log(`back at ${p.url()}`);
	});
	await h.step('signed out in another tab', async () => {
		const t = await c.newPage();
		await t.goto(`${server.baseURL}/settings`);
		await t.getByRole('button', { name: 'Sign out' }).first().click();
		await t.waitForURL(/\/login/);
		await t.goto(`${server.baseURL}/login`);
		await p.getByRole('link', { name: 'Credentials' }).first().click();
		await p.waitForTimeout(1200);
		h.log(`the first tab after a sign out in the second: ${p.url()}`);
		await h.shot('first-tab');
		await t.close();
	});
	await server.close();
});

scene('connected-apps-and-keys', async (h) => {
	const server = await own(h);
	const p = h.page;
	for (const path of ['/settings', '/apis', '/credentials', '/schedules', '/overview', '/datastores']) {
		await p.goto(`${server.baseURL}${path}`);
		await p.waitForTimeout(700);
		await h.shot(path.slice(1));
	}
	await server.close();
});
