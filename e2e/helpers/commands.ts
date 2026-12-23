/**
 * Orders go into a command as a variable, which the shell does not read, and the
 * command packs them into a file that the next node takes.
 */
export function packOrdersDocument(name: string): Record<string, unknown> {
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
				parameters: { assignments: { orders: "Mug, 2\nApron, 1\nChef's knife $(touch pwned), 1" } }
			},
			{
				id: 'pack',
				name: 'Pack the orders',
				type: 'kilasflow.executeCommand',
				typeVersion: 1,
				position: { x: 520, y: 0 },
				parameters: {
					run: 'shell',
					command: 'printf \'%s\\n\' "$ORDERS" | sort > orders.csv\ngzip -kf orders.csv\nwc -l orders.csv\ncat orders.csv',
					variables: { values: [{ name: 'ORDERS', value: { mode: 'expression', value: '{{ $json.orders }}' } }] }
				}
			},
			{
				id: 'file',
				name: 'Read the archive',
				type: 'kilasflow.readWriteFile',
				typeVersion: 1,
				position: { x: 780, y: 0 },
				parameters: { operation: 'read', fileSelector: 'orders.csv.gz' }
			}
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'orders', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'orders', port: 'main' }, target: { nodeId: 'pack', port: 'main' } },
			{ id: 'c3', kind: 'main', source: { nodeId: 'pack', port: 'main' }, target: { nodeId: 'file', port: 'main' } }
		],
		settings: {}
	};
}
