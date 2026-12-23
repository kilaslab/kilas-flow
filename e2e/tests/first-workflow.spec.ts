import { mkdtemp, readFile, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { test, expect } from '@playwright/test';
import { loadDocPage, repoDir, sh, shBackground, type BackgroundShell } from '../helpers/doc-snippets';
import { freePort } from '../helpers/server';

// The "Your first workflow" page, followed the way its reader follows it.
//
// The spec reads docs/src/content/docs/start/first-workflow.md and runs each
// command block in the page's order, in bash, from a scratch checkout. A
// command the page gets wrong, or a product change that breaks the first ten
// minutes, fails here, and a block added to the page without a step here fails
// the last assertion.
//
// What differs from a reader's machine, and nothing else:
// - The port on the page (8080) is replaced with a free one.
// - The "checkout" is a scratch directory holding `bin/`, a link to the binary
//   global-setup built, so the page's files are not written into the repository.
// - Creating the owner account in step 1 and the API key in step 5 are clicks in
//   the browser. The spec sends the requests those clicks send.
// - Steps 2 to 4 are clicks in the editor. In their place the spec creates the
//   same workflow from the page's own JSON document (step 5), which is the
//   document those clicks save, activates it, and runs step 4's commands
//   against it.
// - A reader's shell keeps what one block exports for the next. Here each block
//   is its own bash process, so the variables a block leaves set are read back
//   after it and handed to the next one.
//
// No browser: nothing here uses the `page` fixture.

const firstWorkflowPage = 'docs/src/content/docs/start/first-workflow.md';

// The variables a block left set, as `env -0` printed them.
async function variables(path: string): Promise<Record<string, string>> {
	const values: Record<string, string> = {};
	for (const entry of (await readFile(path, 'utf8')).split('\0')) {
		const separator = entry.indexOf('=');
		if (separator > 0) values[entry.slice(0, separator)] = entry.slice(separator + 1);
	}
	return values;
}

test('the first-workflow page works as written: its commands build, activate and call the workflow', async () => {
	test.setTimeout(180_000);
	const doc = await loadDocPage(firstWorkflowPage);
	const checkout = await mkdtemp(join(tmpdir(), 'kilasflow-first-workflow-'));
	await symlink(join(repoDir, 'bin'), join(checkout, 'bin'));
	const port = await freePort();
	const baseURL = `http://127.0.0.1:${port}`;
	const block = (id: string): string => doc.block(id).replaceAll('8080', String(port));
	const statePath = join(checkout, '.shell-state');

	// The shell the blocks share: what each one exports or assigns carries on.
	let shell: Record<string, string> = {};
	const run = async (id: string, code = block(id)): Promise<string> => {
		const stdout = await sh(`set -a\n${code}\nenv -0 > ${JSON.stringify(statePath)}`, { cwd: checkout, env: shell }).catch(
			(error) => {
				throw new Error(`first-workflow block "${id}": ${(error as Error).message}`);
			}
		);
		shell = { ...shell, ...(await variables(statePath)) };
		return stdout;
	};

	let server: BackgroundShell | undefined;
	try {
		// 1. The server, and the account its page asks for on the first visit.
		server = await shBackground(block('server'), { cwd: checkout, ready: /http server listening/ });
		expect((await fetch(`${baseURL}/api/v1/workflows`)).status).toBe(401);
		const owner = await fetch(`${baseURL}/api/v1/setup/owner`, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ email: 'you@example.com', password: 'correct horse battery' })
		});
		expect(owner.status).toBe(200);
		const session = owner.headers.getSetCookie()[0].split(';')[0];

		// 5, the key first: the stand-in for the editor needs it. The page has the
		// reader make it in the settings, which is this request.
		const minted = await fetch(`${baseURL}/api/v1/api-keys`, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json', Cookie: session },
			body: JSON.stringify({ label: 'first workflow' })
		});
		expect(minted.status).toBe(201);
		await run('api-key', block('api-key').replace('kfa1_…', (await minted.json()).token));
		expect(shell.KILASFLOW_URL).toBe(baseURL);
		expect(shell.KILASFLOW_TOKEN).toMatch(/^kfa1_[0-9a-f]+_.+/);
		await run('workflow-file');
		const document = JSON.parse(await readFile(join(checkout, 'order-triage.json'), 'utf8'));
		expect(document.nodes.map((node: { name: string }) => node.name)).toEqual(['Webhook', 'Price order', 'Respond']);

		// 2 to 4: the workflow the editor saves, activated, called with step 4's commands.
		const headers = { Authorization: `Bearer ${shell.KILASFLOW_TOKEN}`, 'Content-Type': 'application/json' };
		const created = await fetch(`${baseURL}/api/v1/workflows`, { method: 'POST', headers, body: JSON.stringify(document) });
		expect(created.status).toBe(201);
		const editorWorkflow = (await created.json()).id as string;
		// A manual run with step 3's sample request: Price order's output is the one the page prints.
		const manual = await fetch(`${baseURL}/api/v1/workflows/${editorWorkflow}/run`, {
			method: 'POST',
			headers,
			body: JSON.stringify({
				triggerNodeId: 'webhook',
				input: { headers: {}, query: {}, body: { customer: 'Ada', quantity: 3, unitPrice: 45 } }
			})
		});
		expect(manual.status).toBe(202);
		const executionId = (await manual.json()).id as string;
		await expect
			.poll(async () => (await (await fetch(`${baseURL}/api/v1/executions/${executionId}`, { headers })).json()).status)
			.toBe('succeeded');
		const execution = await (await fetch(`${baseURL}/api/v1/executions/${executionId}`, { headers })).json();
		const price = execution.nodeRuns.find((nodeRun: { nodeId: string }) => nodeRun.nodeId === 'price');
		expect(price.output[0][0].json).toEqual({ customer: 'Ada', total: 135, status: 'review' });

		expect((await fetch(`${baseURL}/api/v1/workflows/${editorWorkflow}/activate`, { method: 'POST', headers })).status).toBe(200);
		// "Put it in a variable": the address the Webhook node shows.
		const [address] = await (await fetch(`${baseURL}/api/v1/workflows/${editorWorkflow}/webhooks`, { headers })).json();
		shell.WEBHOOK_URL = `${baseURL}${address.url}`;
		const callOutput = doc.block('call-output').trim();
		expect((await run('call')).trim()).toBe(callOutput);

		// 5. Over the API.
		const createdOutput = await run('create');
		const [activation, webhookURL] = createdOutput.trim().split('\n');
		expect(JSON.parse(activation)).toEqual({ active: true, notices: [] });
		expect(webhookURL).toMatch(new RegExp(`^${baseURL.replaceAll('.', '\\.')}/webhook/[0-9a-f]{32}$`));
		expect(shell.WEBHOOK_URL).toBe(webhookURL);
		expect(shell.WORKFLOW_ID).toMatch(/^wf_/);
		// "Run the two curl commands from step 4 again, and you get the same two answers."
		expect((await run('call')).trim()).toBe(callOutput);
		const runs = (await run('executions'))
			.trim()
			.split('\n')
			.map((line) => JSON.parse(line));
		expect(runs).toEqual([
			{ status: 'succeeded', trigger: 'webhook' },
			{ status: 'succeeded', trigger: 'webhook' }
		]);

		// 6. With the CLI.
		const cli = (await run('cli')).trim().split('\n');
		expect(cli).toHaveLength(3);
		expect(cli[0]).toMatch(/^wf_/);
		expect(cli[0]).toBe(shell.CLI_WORKFLOW_ID);
		expect(cli[1]).toMatch(/^\/webhook\/[0-9a-f]{32}$/);
		expect(JSON.parse(cli[2])).toEqual({ status: 'succeeded', answer: { customer: 'Ada', status: 'review', total: 135 } });

		// Clean up removes what the page created.
		await server.stop();
		server = undefined;
		await run('cleanup');
		await expect(readFile(join(checkout, '.env.first-workflow'))).rejects.toThrow();

		// Every command and document block on the page was used above.
		expect(doc.unused()).toEqual([]);
	} finally {
		await server?.stop();
		await rm(checkout, { recursive: true, force: true });
	}
});
