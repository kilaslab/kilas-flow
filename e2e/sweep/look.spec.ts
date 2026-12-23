import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { agentDoc, audit, doc, flow, node, main, Notes, open, perf, test, tile, chain } from './canvas-lib';

const STICKY = '## Setup\n![Overview](https://example.com/o.png)\n1. Add your **CRM credential** in Settings\n2. Send `email` and `company`\n3. Read the [field guide](https://example.com/fields)\n\n- one\n- two';
const LOOKS = [
	{ key: 'dark-1440', look: {} },
	{ key: 'light-1440', look: { theme: 'light' as const } },
	{ key: 'dark-1280-id', look: { width: 1280, height: 800, locale: 'id' as const } },
	{ key: 'phone', look: { width: 390, height: 844 } },
	{ key: 'phone-light-id', look: { width: 390, height: 844, theme: 'light' as const, locale: 'id' as const } }
];
for (const { key, look } of LOOKS) {
	test(`look ${key}`, async ({ page, server, model, slow }) => {
		const n = new Notes(page, `look-${key}`);
		const empty = await createWorkflow(server.baseURL, doc('Untitled workflow', []));
		const errors = await open(page, server, empty.id, look);
		await n.shot('empty');
		await n.step('empty audit', () => audit(page));
		const agent = await createWorkflow(server.baseURL, agentDoc('Customer support agent for the whole shop', model.baseURL));
		await open(page, server, agent.id, look);
		await n.shot('agent', true);
		await n.step('agent audit', () => audit(page));
		await n.step('agent selected', async () => { await tile(page, 'agent').click(); await page.waitForTimeout(500); await n.shot('agent-selected', true); return audit(page); });
		const mix = await createWorkflow(server.baseURL, doc('Mixed nodes', [
			node('s1', 'Sticky 1', 'stickyNote', -40, -260, { content: STICKY, color: 1, width: 300, height: 200 }),
			node('s2', 'Sticky 2', 'stickyNote', 300, -260, { content: '## How it works\nEach lead is scored.', color: 3, width: 300, height: 160 }),
			node('hook', 'New lead from the website contact form', 'webhook', 0, 60),
			node('switch', 'Which team handles it', 'switch', 280, 60, {}),
			node('merge', 'Merge everything back', 'merge', 640, 60),
			node('wait', 'Wait a while', 'wait', 860, 60, {}, { disabled: true }),
			node('store', 'Vector store', 'vectorStore', 1060, 60),
			node('agent', 'AI Agent', 'agent', 640, 300),
			node('bad', 'Old n8n node', 'unsupported', 900, 300, { originalType: '@n8n/n8n-nodes-langchain.toolSerpApi', originalTypeVersion: 1 }),
			node('note', 'With a note', 'set', 280, 320, {}, { notes: 'Remember to change the shop name before go live', notesInFlow: true })
		], [main('m1', 'hook', 'switch'), main('m3', 'merge', 'wait')]));
		await open(page, server, mix.id, look);
		await n.shot('mixed', true);
		await n.step('mixed audit', () => audit(page));
		const runs = await createWorkflow(server.baseURL, flow(slow.origin));
		await n.step('ran', async () => { await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, runs.id)); });
		await open(page, server, runs.id, look, '/executions');
		await n.shot('executions', true);
		await n.step('executions audit', () => audit(page));
		await open(page, server, runs.id, look);
		await n.step('perf', () => perf(page));
		n.save(errors);
	});
}

test('look big minimap', async ({ page, server }) => {
	const n = new Notes(page, 'look-big');
	const big = await createWorkflow(server.baseURL, chain('Large workflow', 100));
	const errors = await open(page, server, big.id);
	await n.shot('big');
	await page.setViewportSize({ width: 1280, height: 800 });
	await n.shot('big-1280');
	n.save(errors);
});
