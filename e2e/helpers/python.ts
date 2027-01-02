import { api } from './seed';

/** Orders, and the Python node that sums them up by customer. */
export function orderTotalsDocument(name: string): Record<string, unknown> {
	const code = [
		'from collections import defaultdict',
		'from statistics import mean',
		'',
		'totals = defaultdict(list)',
		'for item in _items:',
		'    for line in item["json"]["orders"].splitlines():',
		'        customer, amount = line.split(",")',
		'        totals[customer.strip()].append(float(amount))',
		'',
		'print(len(totals), "customers")',
		'return [',
		'    {"json": {"customer": name, "orders": len(paid), "average": round(mean(paid), 2)}}',
		'    for name, paid in sorted(totals.items())',
		']'
	].join('\n');
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'orders',
				name: "Today's orders",
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 260, y: 0 },
				parameters: { assignments: { orders: 'Sari, 42000\nBudi, 18500\nSari, 27000' } }
			},
			{
				id: 'python',
				name: 'Total by customer',
				type: 'kilasflow.pyCode',
				typeVersion: 1,
				position: { x: 520, y: 0 },
				parameters: { mode: 'runOnceForAllItems', pythonCode: code }
			}
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'orders', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'orders', port: 'main' }, target: { nodeId: 'python', port: 'main' } }
		],
		settings: {}
	};
}

/** Why a server does not run Python, or nothing where it does. */
export async function pythonIsOff(baseURL: string): Promise<string | undefined> {
	const types: { type: string; unavailable?: string }[] = await api(baseURL, 'GET', '/node-types');
	const python = types.find((entry) => entry.type === 'kilasflow.pyCode');
	return python ? python.unavailable : 'the server has no such node';
}
