import { createServer, type Server } from 'node:http';
import { once } from 'node:events';

export interface ModelChoiceStub {
	port: number;
	/** The models that were asked, in order. */
	asked: string[];
	close: () => Promise<void>;
}

/** An OpenAI-compatible endpoint whose answer names the model that was asked. */
export async function startModelChoiceStub(): Promise<ModelChoiceStub> {
	const asked: string[] = [];
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}');
			asked.push(body.model);
			response.writeHead(200, { 'content-type': 'application/json' });
			response.end(
				JSON.stringify({
					choices: [{ message: { role: 'assistant', content: `Answered by ${body.model}.` }, finish_reason: 'stop' }],
					usage: { prompt_tokens: 40, completion_tokens: 10, total_tokens: 50 }
				})
			);
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the models');
	return {
		port: address.port,
		asked,
		close: async () => {
			server.close();
			server.closeAllConnections();
			await once(server, 'close');
		}
	};
}

/** Two customers, and a selector that gives the paying one the strong model. */
export function modelChoiceDocument(name: string, port: number): Record<string, unknown> {
	const model = (id: string, label: string, x: number) => ({
		id,
		name: label,
		type: 'kilasflow.chatModel',
		typeVersion: 1,
		position: { x, y: 520 },
		parameters: { model: id, baseUrl: `http://127.0.0.1:${port}/v1`, stream: false }
	});
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: -320, y: 0 } },
			{
				id: 'customers',
				name: 'Customers',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: -120, y: 0 },
				parameters: {
					mode: 'raw',
					include: 'none',
					jsonOutput: JSON.stringify({ customers: [{ plan: 'free', chatInput: 'Where is my order?' }, { plan: 'business', chatInput: 'Compare our last three invoices.' }] })
				}
			},
			{ id: 'each', name: 'One by one', type: 'kilasflow.splitOut', typeVersion: 1, position: { x: 80, y: 0 }, parameters: { fieldToSplitOut: 'customers' } },
			{
				id: 'agent',
				name: 'Support agent',
				type: 'kilasflow.agent',
				typeVersion: 1,
				position: { x: 320, y: 0 },
				parameters: { prompt: { mode: 'expression', value: '{{ $json.chatInput }}' } }
			},
			{
				id: 'selector',
				name: 'Model Selector',
				type: 'kilasflow.modelSelector',
				typeVersion: 1,
				position: { x: 320, y: 260 },
				parameters: {
					numberInputs: 2,
					rules: {
						rule: [
							{
								modelIndex: '2',
								conditions: {
									combinator: 'and',
									options: { caseSensitive: true },
									conditions: [
										{ leftValue: { mode: 'expression', value: '{{ $json.plan }}' }, operator: { type: 'string', operation: 'equals' }, rightValue: 'business' }
									]
								}
							},
							{ modelIndex: '1' }
						]
					}
				}
			},
			model('small', 'Small model', 220),
			model('strong', 'Strong model', 440)
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'customers', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'customers', port: 'main' }, target: { nodeId: 'each', port: 'main' } },
			{ id: 'c3', kind: 'main', source: { nodeId: 'each', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
			{ id: 'c4', kind: 'ai_languageModel', source: { nodeId: 'selector', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
			{ id: 'c5', kind: 'ai_languageModel', source: { nodeId: 'small', port: 'model' }, target: { nodeId: 'selector', port: 'model1' } },
			{ id: 'c6', kind: 'ai_languageModel', source: { nodeId: 'strong', port: 'model' }, target: { nodeId: 'selector', port: 'model2' } }
		],
		settings: {}
	};
}
