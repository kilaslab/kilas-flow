import { createServer, type Server } from 'node:http';
import { once } from 'node:events';

export interface ScriptedModel {
	port: number;
	close: () => Promise<void>;
}

/**
 * An OpenAI-compatible chat endpoint that asks for the calculator once and
 * then answers. It reads the turn from the request, so every run — every
 * chat message — gets both turns.
 *
 * The workflow under test reaches it through the instance's outbound policy:
 * boot the server with `stubEndpoint: 127.0.0.1:<port>` and give the Chat
 * Model node `baseUrl: http://127.0.0.1:<port>`.
 */
export async function startScriptedModel(): Promise<ScriptedModel> {
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}');
			const answered = (body.messages ?? []).some((message: { role?: string }) => message.role === 'tool');
			response.writeHead(200, { 'content-type': 'application/json' });
			if (!answered) {
				response.end(
					JSON.stringify({
						choices: [
							{
								message: { role: 'assistant', tool_calls: [{ id: 'call_1', type: 'function', function: { name: 'calculator', arguments: '{"expression":"17 * 23"}' } }] },
								finish_reason: 'tool_calls'
							}
						],
						usage: { prompt_tokens: 20, completion_tokens: 7, total_tokens: 27 }
					})
				);
				return;
			}
			response.end(
				JSON.stringify({
					choices: [{ message: { role: 'assistant', content: '17 times 23 is 391.' }, finish_reason: 'stop' }],
					usage: { prompt_tokens: 31, completion_tokens: 9, total_tokens: 40 }
				})
			);
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the scripted model');
	return {
		port: address.port,
		close: async () => {
			server.close();
			await once(server, 'close');
		}
	};
}

/**
 * A chat-started agent with the scripted model and the calculator: the shape
 * the dock's chat and logs are built for. `prompt` reads the chat message.
 */
export function chatAgentWorkflowDocument(name: string, modelPort: number): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'chat', name: 'When chat message received', type: 'kilasflow.chatTrigger', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'agent',
				name: 'Shop assistant',
				type: 'kilasflow.agent',
				typeVersion: 1,
				position: { x: 320, y: 0 },
				parameters: { systemMessage: 'You answer questions for a small shop. Use the calculator for sums.', prompt: '{{ $json.chatInput }}' }
			},
			{
				id: 'model',
				name: 'Scripted Model',
				type: 'kilasflow.chatModel',
				typeVersion: 1,
				position: { x: 220, y: 240 },
				parameters: { model: 'scripted', baseUrl: `http://127.0.0.1:${modelPort}`, stream: false }
			},
			{ id: 'calc', name: 'Calculator', type: 'kilasflow.calculatorTool', typeVersion: 1, position: { x: 440, y: 240 }, parameters: { toolName: 'calculator', toolDescription: 'does arithmetic' } }
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
			{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
			{ id: 'c3', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } }
		],
		settings: {}
	};
}
