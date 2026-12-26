// The demo workflows: a made-up coffee roaster.
export const API = 'http://api.kopikilas.example';

export const ORDERS = [
	{ order: 'KK2041', customer: 'Warung Sari', item: 'Toraja 1 kg', total: 420000 },
	{ order: 'KK2042', customer: 'Kopi Senja', item: 'Flores 250 g', total: 95000 },
	{ order: 'KK2043', customer: 'Batik Lestari', item: 'House blend 2 kg', total: 610000 },
	{ order: 'KK2044', customer: 'Toko Makmur', item: 'Bali Kintamani 250 g', total: 88000 },
	{ order: 'KK2045', customer: 'Laundry Bersih', item: 'Drip bags x10', total: 75000 },
	{ order: 'KK2046', customer: 'Bengkel Jaya', item: 'Gayo 500 g', total: 175000 }
];

export const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}) => ({
	id,
	name,
	type: `kilasflow.${type}`,
	typeVersion: 1,
	position: { x, y },
	parameters
});
export const wire = (source: string, port: string, target: string, into = 'main', kind = 'main') => ({
	id: `${source}-${port}-${target}`,
	kind,
	source: { nodeId: source, port },
	target: { nodeId: target, port: into }
});
export const expr = (value: string) => ({ mode: 'expression', value });


export function shopAssistant() {
	return {
		schemaVersion: 1,
		name: 'Kopi Kilas assistant',
		nodes: [
			node('chat', 'Customer message', 'chatTrigger', 0, 0),
			node('agent', 'Shop assistant', 'agent', 340, 0, {
				systemMessage: 'You answer questions for a small coffee roaster. Check the stock before you promise anything.',
				prompt: expr('{{ $json.chatInput }}')
			}),
			node('model', 'Chat model', 'chatModel', 130, 220, { model: 'house-model', baseUrl: API, stream: true }),
			node('memory', 'Conversation memory', 'memoryBuffer', 440, 220, { sessionIdType: 'fromInput', sessionKey: expr('{{ $json.sessionId }}') }),
			node('stock', 'Check stock', 'httpTool', 600, 220, { toolName: 'check_stock', toolDescription: 'Looks up what is in stock', method: 'GET', url: `${API}/stock` })
		],
		connections: [
			wire('chat', 'main', 'agent'),
			wire('model', 'model', 'agent', 'model', 'ai_languageModel'),
			wire('memory', 'memory', 'agent', 'memory', 'ai_memory'),
			wire('stock', 'tool', 'agent', 'tools', 'ai_tool')
		],
		settings: {}
	};
}

export function ordersFlow() {
	const call = (id: string, name: string, x: number, y: number, method: string, path: string) =>
		node(id, name, 'httpRequest', x, y, { method, url: `${API}${path}` });
	return {
		schemaVersion: 1,
		name: 'Morning orders',
		nodes: [
			node('start', 'Every morning at 7', 'schedule', 0, 110, { cron: '0 7 * * *' }),
			call('fetch', 'Fetch new orders', 190, 110, 'GET', '/orders'),
			node('price', 'Add tax', 'jsCode', 380, 110, {
				mode: 'runOnceForAllItems',
				jsCode:
					'return items.map(({ json }) => ({\n  json: {\n    order: json.order,\n    customer: json.customer,\n    total: Math.round(json.total * 1.11)\n  }\n}))'
			}),
			node('big', 'Big order?', 'if', 570, 110, {
				conditions: {
					combinator: 'and',
					options: { caseSensitive: true },
					conditions: [{ leftValue: expr('{{ $json.total }}'), operator: { type: 'number', operation: 'gte' }, rightValue: '150000' }]
				}
			}),
			call('vip', 'Book a courier', 790, 0, 'POST', '/couriers'),
			call('std', 'Send to post office', 790, 220, 'POST', '/parcels'),
			node('merge', 'Bring together', 'merge', 1000, 110, { mode: 'append' }),
			call('log', 'Tell the team', 1190, 110, 'POST', '/notify')
		],
		connections: [
			wire('start', 'main', 'fetch'),
			wire('fetch', 'main', 'price'),
			wire('price', 'main', 'big'),
			wire('big', 'true', 'vip'),
			wire('big', 'false', 'std'),
			wire('vip', 'main', 'merge', 'input1'),
			wire('std', 'main', 'merge', 'input2'),
			wire('merge', 'main', 'log')
		],
		settings: {}
	};
}

// main 02c3ef21, trial 2
