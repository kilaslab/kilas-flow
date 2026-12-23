import { cp, mkdtemp, readFile, rm, stat, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';

import { test, expect } from '../fixtures';
import { loadDocPage, repoDir, sh, shBackground, type BackgroundShell } from '../helpers/doc-snippets';
import { freePort } from '../helpers/server';

// FEAT-6qzza1. The embed quickstart, followed the way its reader follows it.
//
// The spec does not restate the page: it reads
// docs/src/content/docs/guides/embed-quickstart.md, runs each command block in
// the page's order, and does step 5 in a browser. So a command the page gets
// wrong, a setting it forgets, or a product change that breaks the first
// fifteen minutes fails here, and a block added to the page without a step here
// fails the last assertion.
//
// Closest existing test: smoke.spec.ts "the embedded editor saves and runs from
// a host page on another origin". It cannot be extended to cover this, because
// it runs with authentication off against the harness's raw postMessage page,
// while this needs the page's own server settings (authentication on, an
// operator key, two tenants) and the real reference host with the built SDK.
//
// What differs from a reader's machine, and nothing else:
// - The two port numbers on the page (8080 and 4174) are replaced with free
//   ones, so parallel workers and a developer's own server do not collide.
// - The "checkout" is a scratch directory holding `bin/` (a link to the binary
//   global-setup built with `make build-all`, the page's own prerequisite) and a
//   copy of `sdk/`. The page's `pnpm install`, `pnpm build` and `npm install`
//   then run for real without writing into the repository, and without racing
//   the specs that pack the repository's own `sdk/dist`.

const quickstartPage = 'docs/src/content/docs/guides/embed-quickstart.md';

async function scratchCheckout(): Promise<string> {
	const checkout = await mkdtemp(join(tmpdir(), 'kilasflow-quickstart-'));
	await symlink(join(repoDir, 'bin'), join(checkout, 'bin'));
	const skipped = new Set(['node_modules', 'dist', '.tmp', '.reference-state.json', 'package-lock.json']);
	await cp(join(repoDir, 'sdk'), join(checkout, 'sdk'), {
		recursive: true,
		filter: (source) => !skipped.has(basename(source))
	});
	return checkout;
}

// The settings file the page writes, as the values a later step needs.
async function settings(checkout: string): Promise<Record<string, string>> {
	const values: Record<string, string> = {};
	for (const line of (await readFile(join(checkout, '.env.quickstart'), 'utf8')).split('\n')) {
		const separator = line.indexOf('=');
		if (separator > 0) values[line.slice(0, separator)] = line.slice(separator + 1);
	}
	return values;
}

interface Answer {
	status: number;
	headers: Headers;
	body: any;
}

async function call(url: string, init: RequestInit = {}): Promise<Answer> {
	const response = await fetch(url, init);
	const text = await response.text();
	let body: unknown = text;
	try {
		body = JSON.parse(text);
	} catch {
		// Not JSON: an HTML page, or an empty body.
	}
	return { status: response.status, headers: response.headers, body };
}

test('the embed quickstart works as written: a workflow is saved and run in the editor a host on another origin embeds', async ({
	page,
	context,
	stub
}, testInfo) => {
	test.setTimeout(240_000);
	const doc = await loadDocPage(quickstartPage);
	const checkout = await scratchCheckout();
	const serverPort = await freePort();
	const hostPort = await freePort();
	const kilasflow = `http://127.0.0.1:${serverPort}`;
	const host = `http://localhost:${hostPort}`;
	// The one edit made to the page's commands.
	const block = (id: string): string =>
		doc.block(id).replaceAll('8080', String(serverPort)).replaceAll('4174', String(hostPort));

	let server: BackgroundShell | undefined;
	let hostProcess: BackgroundShell | undefined;
	try {
		// Steps 1 to 4, from the page.
		await sh(block('settings'), { cwd: checkout });
		server = await shBackground(block('server'), { cwd: checkout, ready: /http server listening/ });
		expect(server.output()).toContain('registered the operator API key');

		const provisioned = await sh(block('provision'), { cwd: checkout });
		expect(provisioned).toContain('"id":"acme"');
		expect(provisioned).toContain('"id":"birch"');
		const env = await settings(checkout);
		expect(env.TENANT_A_API_KEY).toMatch(/^kfa1_[0-9a-f]+_.+/);
		expect(env.TENANT_B_API_KEY).toMatch(/^kfa1_[0-9a-f]+_.+/);

		hostProcess = await shBackground(block('host'), {
			cwd: checkout,
			ready: new RegExp(`Reference host on ${host.replaceAll('.', '\\.')}\\b`)
		});
		// Two origins, as the page says: the cross-origin shape is the point.
		expect(new URL(host).origin).not.toBe(new URL(kilasflow).origin);

		// Step 5: the page's clicks, in the editor the host embeds.
		await page.goto(`${host}/t/acme`);
		const activity = page.locator('#log li');
		const frame = page.frameLocator('#editor iframe');
		const trigger = frame.locator('[data-testid="workflow-canvas"] .svelte-flow__node').filter({ hasText: 'Signup webhook' });
		await expect(trigger).toBeVisible({ timeout: 30_000 });
		// The host's branding reached the frame through the session.
		await expect(frame.getByText('Acme Flows')).toBeVisible();

		await trigger.hover();
		await frame.getByRole('button', { name: 'Add a step after Signup webhook', exact: true }).click();
		await frame.locator('#node-picker-search').fill('No Operation');
		await frame.getByRole('dialog').locator('[id="node-option-kilasflow.noOp@1"]').click();
		await frame.getByRole('button', { name: 'Save', exact: true }).click();
		await expect(activity.filter({ hasText: 'editor: workflow-saved' })).toHaveCount(1);

		await frame.getByRole('button', { name: 'Execute workflow', exact: true }).click();
		// A webhook trigger asks for the request to run with (FEAT-bfrkyk); the
		// page says to keep the sample it offers.
		await frame.getByTestId('sample-input-run').click();
		await expect(activity.filter({ hasText: 'editor: execution-finished' })).toHaveCount(1, { timeout: 60_000 });
		// The run's own events reached the page too: a ticket minted by the
		// host's backend, spent on KilasFlow's event stream from the host's origin.
		await expect(activity.filter({ hasText: 'stream closed' })).toHaveCount(1);

		// The Activity list the page prints. Every line it shows is in the host's
		// log (`…` stands for text that varies), and the three editor events are
		// in the order the page gives: saved, then started, then finished.
		const logged = (await activity.allTextContents()).map((line) => line.trim());
		const promised = doc
			.block('activity')
			.split('\n')
			.map((line) => line.trim())
			.filter((line) => line !== '' && line !== '…');
		for (const line of promised) {
			const pattern = new RegExp(`^${line.split('…').map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('.*')}$`);
			expect(logged.some((entry) => pattern.test(entry)), `the host's Activity list shows "${line}"`).toBe(true);
		}
		const position = (entry: string): number => logged.indexOf(entry);
		// Newest first, so a later event has the smaller index.
		expect(position('editor: execution-finished')).toBeLessThan(position('editor: execution-started'));
		expect(position('editor: execution-started')).toBeLessThan(position('editor: workflow-saved'));

		// The run succeeded and executed the saved edit: two nodes ran, the
		// trigger and the step added in the embedded editor.
		const acmeKey = { Authorization: `Bearer ${env.TENANT_A_API_KEY}` };
		const session = (await call(`${host}/api/acme/embed-session`, { method: 'POST' })).body;
		const workflowId = String(session.embedUrl).split('/').pop() ?? '';
		const newest = (await call(`${kilasflow}/api/v1/executions?workflowId=${workflowId}&limit=1`, { headers: acmeKey })).body
			.items[0];
		const execution = (await call(`${kilasflow}/api/v1/executions/${newest.id}`, { headers: acmeKey })).body;
		expect(execution.status).toBe('succeeded');
		expect(execution.nodeRuns).toHaveLength(2);

		// The rest of step 5: the webhook the host fires, and the row it writes.
		await page.getByRole('button', { name: 'Fire signup webhook' }).click();
		await expect(activity.filter({ hasText: /webhook: execution exec_\S+ succeeded/ })).toHaveCount(1, { timeout: 60_000 });
		await expect(page.locator('#signups li')).toHaveText(/@example\.com — trial/);

		// "What the browser may and may not do", row by row.
		const token = { 'X-KilasFlow-Embed': String(session.token) };
		expect(session.token).toMatch(/^kfe1\./);
		expect(session.origin).toBe(host);

		// Framing. The block prints the policy, and the comment under its command
		// is the output the page promises.
		const [framingCommand, framingPromise] = block('framing').split('\n');
		expect((await sh(framingCommand, { cwd: checkout })).trim()).toBe(framingPromise.replace(/^# /, ''));
		const dashboard = await call(`${kilasflow}/app/workflows`);
		expect(dashboard.headers.get('content-security-policy')).toBe("frame-ancestors 'self'");
		expect(dashboard.headers.get('x-frame-options')).toBe('SAMEORIGIN');

		// A page on an origin the allowlist does not name gets a blocked frame,
		// even holding a valid token. The harness's stub page is such an origin.
		const outsider = await context.newPage();
		const refused = outsider.waitForEvent('console', (message) => message.text().includes('frame-ancestors'));
		await outsider.goto(
			`${stub.url('/host')}?server=${encodeURIComponent(kilasflow)}&workflow=${encodeURIComponent(workflowId)}` +
				`&token=${encodeURIComponent(session.token)}&scopes=${encodeURIComponent(session.scopes.join(','))}`
		);
		expect((await refused).text()).toContain(`frame-ancestors 'self' ${host}`);
		expect(await outsider.evaluate(() => (window as unknown as { __e2eEvents: unknown[] }).__e2eEvents.length)).toBe(0);
		await outsider.close();

		// Minting is for a listed origin only.
		const offList = await call(`${kilasflow}/api/v1/embed-sessions`, {
			method: 'POST',
			headers: { ...acmeKey, 'content-type': 'application/json' },
			body: JSON.stringify({ workflowId, scopes: ['workflow:read'], origin: stub.origin })
		});
		expect(offList.status).toBe(422);
		expect(offList.body.detail).toBe(`origin "${stub.origin}" is not in this deployment's embed allowlist`);

		// The session works from its own origin only, and reaches one workflow.
		expect((await call(`${kilasflow}/api/v1/workflows/${workflowId}`, { headers: token })).status).toBe(200);
		for (const header of ['Origin', 'X-KilasFlow-Embed-Parent']) {
			const elsewhere = await call(`${kilasflow}/api/v1/workflows/${workflowId}`, {
				headers: { ...token, [header]: stub.origin }
			});
			expect(elsewhere.status, header).toBe(403);
			expect(elsewhere.body.detail).toBe('This embed session is not allowed from that origin.');
		}
		const listing = await call(`${kilasflow}/api/v1/workflows`, { headers: token });
		expect(listing.status).toBe(403);
		expect(listing.body.detail).toBe('This embed session cannot list workflows.');

		const birch = (await call(`${host}/api/birch/embed-session`, { method: 'POST' })).body;
		const birchWorkflowId = String(birch.embedUrl).split('/').pop() ?? '';
		expect(birchWorkflowId).not.toBe(workflowId);
		const other = await call(`${kilasflow}/api/v1/workflows/${birchWorkflowId}`, { headers: token });
		expect(other.status).toBe(403);
		expect(other.body.detail).toBe('This embed session is scoped to a different workflow.');

		const activation = await call(`${kilasflow}/api/v1/workflows/${workflowId}/deactivate`, { method: 'POST', headers: token });
		expect(activation.status).toBe(403);
		expect(activation.body.detail).toBe('This embed session cannot change activation.');

		// A tenant's key reaches that tenant only, and the host mints for the
		// tenants it knows only.
		expect((await call(`${kilasflow}/api/v1/workflows/${birchWorkflowId}`, { headers: acmeKey })).status).toBe(404);
		expect((await call(`${host}/api/nobody/embed-session`, { method: 'POST' })).status).toBe(404);

		// Clean up, from the page.
		await hostProcess.stop();
		await server.stop();
		const state = join(checkout, 'sdk', 'examples', 'reference-host', '.reference-state.json');
		expect((await stat(state)).isFile()).toBe(true);
		await sh(block('cleanup'), { cwd: checkout });
		for (const leftover of [join(checkout, '.env.quickstart'), join(checkout, 'quickstart-data'), state]) {
			await expect(stat(leftover)).rejects.toThrow(/ENOENT/);
		}

		// Every command block on the page was run above, but for the Docker way
		// to start the server: scripts/smoke-quickstart-docker.mjs runs that one,
		// in the CI job that has the image.
		expect(doc.unused()).toEqual(['server-docker']);
	} finally {
		if (testInfo.status !== testInfo.expectedStatus) {
			await testInfo.attach('kilasflow-output', { body: server?.output() ?? '', contentType: 'text/plain' });
			await testInfo.attach('reference-host-output', { body: hostProcess?.output() ?? '', contentType: 'text/plain' });
		}
		await hostProcess?.stop();
		await server?.stop();
		await rm(checkout, { recursive: true, force: true });
	}
});
