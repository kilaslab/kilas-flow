import { createServer, type Server } from 'node:http';
import { once } from 'node:events';

export interface ReviewedAgentStub {
	port: number;
	/** How often the tool behind the review really ran. */
	refunds: () => number;
	close: () => Promise<void>;
}

/**
 * An OpenAI-compatible model that wants to refund an order, and the shop's
 * refund address in one server. The model reads the tool's answer, so a run
 * whose refund was refused ends with a different sentence than one whose
 * refund went through.
 */
export async function startReviewedAgentStub(): Promise<ReviewedAgentStub> {
	let refunds = 0;
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			response.writeHead(200, { 'content-type': 'application/json' });
			if (request.url?.startsWith('/refund')) {
				refunds += 1;
				response.end(JSON.stringify({ refunded: true }));
				return;
			}
			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}');
			const messages: Array<{ role?: string; content?: string }> = body.messages ?? [];
			const answer = messages.filter((message) => message.role === 'tool').at(-1);
			const say = (content: string) => ({ message: { role: 'assistant', content }, finish_reason: 'stop' });
			const choice = !answer
				? {
						message: {
							role: 'assistant',
							content: 'The kettle arrived broken, so this order can be refunded.',
							tool_calls: [{ id: 'call_1', type: 'function', function: { name: 'refund_order', arguments: '{"order":"1042","amount":250000}' } }]
						},
						finish_reason: 'tool_calls'
					}
				: answer.content?.includes('did not run')
					? say('I have not refunded order 1042. I passed your note on to the shop.')
					: say('Order 1042 is refunded: Rp 250.000 is on its way back to you.');
			response.end(JSON.stringify({ choices: [choice], usage: { prompt_tokens: 64, completion_tokens: 18, total_tokens: 82 } }));
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the reviewed agent');
	return {
		port: address.port,
		refunds: () => refunds,
		close: async () => {
			server.close();
			server.closeAllConnections();
			await once(server, 'close');
		}
	};
}

/** An agent whose refund tool sits behind a Human Review, and a calculator that does not. */
export function reviewedAgentDocument(name: string, port: number, review: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'agent',
				name: 'Shop assistant',
				type: 'kilasflow.agent',
				typeVersion: 1,
				position: { x: 320, y: 0 },
				parameters: { systemMessage: 'You help the customers of a small shop.', prompt: 'My kettle from order 1042 arrived broken. I want my money back.' }
			},
			{
				id: 'model',
				name: 'Scripted Model',
				type: 'kilasflow.chatModel',
				typeVersion: 1,
				position: { x: 160, y: 260 },
				parameters: { model: 'scripted', baseUrl: `http://127.0.0.1:${port}/v1`, stream: false }
			},
			{ id: 'calc', name: 'Calculator', type: 'kilasflow.calculatorTool', typeVersion: 1, position: { x: 340, y: 260 }, parameters: { toolName: 'calculator', toolDescription: 'does arithmetic' } },
			{ id: 'review', name: 'Ask the owner', type: 'kilasflow.humanReview', typeVersion: 1, position: { x: 520, y: 260 }, parameters: { channel: 'page', ...review } },
			{
				id: 'refund',
				name: 'Refund order',
				type: 'kilasflow.httpTool',
				typeVersion: 1,
				position: { x: 520, y: 480 },
				parameters: {
					toolName: 'refund_order',
					toolDescription: 'refunds an order',
					method: 'GET',
					url: { mode: 'expression', value: `http://127.0.0.1:${port}/refund?order={{ $fromAI('order') }}&amount={{ $fromAI('amount', 'how much', 'number') }}` }
				}
			}
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
			{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
			{ id: 'c3', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
			{ id: 'c4', kind: 'ai_tool', source: { nodeId: 'review', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
			{ id: 'c5', kind: 'ai_tool', source: { nodeId: 'refund', port: 'tool' }, target: { nodeId: 'review', port: 'tools' } }
		],
		settings: {}
	};
}
