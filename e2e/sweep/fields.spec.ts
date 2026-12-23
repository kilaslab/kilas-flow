import { createWorkflow } from '../helpers/seed';
import { audit, prepare, settle, shot, test, write } from './lib';

const at = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown>, typeVersion = 1) => ({ id, name, type, typeVersion, position: { x, y: 0 }, parameters });
const schema = { type: 'object', required: ['mood', 'topic'], properties: {
	topic: { type: 'string', description: 'What the customer asks about' },
	mood: { type: 'string', description: 'good or bad', enum: ['good', 'bad'] },
	tags: { type: 'array', items: { type: 'string' } },
	order: { type: 'object', properties: { id: { type: 'string' }, total: { type: 'number' } } }
} };
const nodes = [
	at('docs', 'Google Docs', 'kilasflow.googleDocs', 0, { resource: 'document', operation: 'update', documentURL: '1AbC', actionsUi: { actionFields: [
		{ action: 'insert', object: 'text', locationChoice: 'location', index: 1, text: '={{ $json.summary }}' },
		{ action: 'replaceAll', object: 'text', text: '{{name}}', replaceText: 'Ayu' },
		{ action: 'delete', object: 'contentRange', startIndex: 5, endIndex: 20 } ] },
		updateFields: { writeControlObject: { control: 'requiredRevisionId', value: 'rev7' } } }),
	at('chat', 'Discord', 'kilasflow.discord', 260, { resource: 'message', operation: 'send', channelId: { __rl: true, mode: 'id', value: '1168516240332034067' }, content: 'New order', embeds: { values: [
		{ title: 'Order 1042', description: 'Two coffees', color: '#5865f2', url: 'https://example.com/orders/1042' },
		{ inputMethod: 'json', json: '{"title":"Raw","footer":{"text":"Sent by a workflow"}}' } ] } }, 2),
	at('odd', 'Odd Discord', 'kilasflow.discord', 520, { content: 'New order', embeds: { values: 'not a list' } }, 2),
	at('shape', 'Answer Shape', 'kilasflow.outputParser', 780, { schemaType: 'jsonSchema', jsonSchema: JSON.stringify(schema, null, 2) }),
	at('empty', 'Empty Shape', 'kilasflow.outputParser', 1040, {}),
	at('list', 'List Shape', 'kilasflow.outputParser', 1300, { schemaType: 'itemList', jsonSchema: '{"type":"string"}', maxRetries: 0 })
];
const shows: Record<string, string> = { docs: 'actionsUi', chat: 'embeds', odd: 'embeds', shape: 'schemaType', empty: 'schemaType', list: 'schemaType' };
for (const [name, look] of Object.entries({ 'desktop-en': { width: 1440, height: 1400, theme: 'light', locale: 'en' }, 'desktop-id': { width: 1440, height: 1400, theme: 'dark', locale: 'id' }, 'phone-en': { width: 390, height: 844, theme: 'dark', locale: 'en' }, 'phone-id': { width: 390, height: 844, theme: 'light', locale: 'id' } } as const)) {
	test(name, async ({ page, server }) => {
		test.setTimeout(180_000);
		const errors = await prepare(page, look);
		const found: Record<string, unknown> = {};
		for (const one of nodes) {
			const flow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Fields', settings: {}, connections: [], nodes: [{ ...one, position: { x: 0, y: 0 } }] } as any);
			await page.goto(`${server.baseURL}/app/workflows/${flow.id}`);
			await settle(page);
			await page.locator(`.svelte-flow__node[data-id="${one.id}"]`).click();
			const field = page.locator(`[data-field="${shows[one.id]}"]`).first();
			await field.scrollIntoViewIfNeeded();
			if (name.startsWith('phone')) await field.evaluate((element) => element.scrollIntoView({ block: 'start' }));
			await page.waitForTimeout(500);
			await shot(page, `${name}/${one.id}`, { png: true });
			found[one.id] = await audit(page);
		}
		write(`${name}/audit.json`, { errors, found });
	});
}
