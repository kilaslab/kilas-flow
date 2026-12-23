import { createServer, type Server } from 'node:http';
import { once } from 'node:events';

export interface AgentTeamStub {
	port: number;
	close: () => Promise<void>;
}

const TASK = 'Find what we know about order 1042 and its kettle.';

/**
 * An OpenAI-compatible endpoint that plays two models: `lead`, which hands a
 * task to a researcher and answers with what it hears, and `researcher`, which
 * uses the calculator before it answers.
 */
export async function startAgentTeamStub(): Promise<AgentTeamStub> {
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}');
			const answered = (body.messages ?? []).filter((message: { role?: string }) => message.role === 'tool').at(-1);
			const call = (name: string, input: unknown) => ({
				message: { role: 'assistant', tool_calls: [{ id: `call_${name}`, type: 'function', function: { name, arguments: JSON.stringify(input) } }] },
				finish_reason: 'tool_calls'
			});
			const say = (content: string) => ({ message: { role: 'assistant', content }, finish_reason: 'stop' });
			const choice =
				body.model === 'researcher'
					? answered
						? say('Order 1042 is one kettle for Rp 250.000, bought 9 days ago. The return window is 14 days.')
						: call('calculator', { expression: '14 - 9' })
					: answered
						? say('Your kettle can still go back: there are 5 days left.')
						: call('researcher', { task: TASK });
			response.writeHead(200, { 'content-type': 'application/json' });
			response.end(JSON.stringify({ choices: [choice], usage: { prompt_tokens: 40, completion_tokens: 10, total_tokens: 50 } }));
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the agent team');
	return {
		port: address.port,
		close: async () => {
			server.close();
			server.closeAllConnections();
			await once(server, 'close');
		}
	};
}

/** An agent that hands work to a researcher, which has a model and a tool of its own. */
export function agentTeamDocument(name: string, port: number): Record<string, unknown> {
	const model = (id: string, label: string, model: string, x: number, y: number) => ({
		id,
		name: label,
		type: 'kilasflow.chatModel',
		typeVersion: 1,
		position: { x, y },
		parameters: { model, baseUrl: `http://127.0.0.1:${port}/v1`, stream: false }
	});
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
				parameters: { systemMessage: 'You talk to the customer. Ask the researcher for facts.', prompt: 'Can I still return the kettle from order 1042?' }
			},
			model('model', 'Lead model', 'lead', 200, 260),
			{
				id: 'researcher',
				name: 'Researcher',
				type: 'kilasflow.agentTool',
				typeVersion: 1,
				position: { x: 480, y: 260 },
				parameters: {
					toolName: 'researcher',
					toolDescription: 'Looks up orders and the rules that apply to them. Give it the order number.',
					prompt: { mode: 'expression', value: "{{ $fromAI('task', 'What to look up') }}" },
					systemMessage: 'You look facts up and answer in two sentences.'
				}
			},
			model('researcher-model', 'Researcher model', 'researcher', 380, 520),
			{ id: 'calc', name: 'Calculator', type: 'kilasflow.calculatorTool', typeVersion: 1, position: { x: 600, y: 520 }, parameters: { toolName: 'calculator', toolDescription: 'does arithmetic' } }
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
			{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
			{ id: 'c3', kind: 'ai_tool', source: { nodeId: 'researcher', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
			{ id: 'c4', kind: 'ai_languageModel', source: { nodeId: 'researcher-model', port: 'model' }, target: { nodeId: 'researcher', port: 'model' } },
			{ id: 'c5', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'researcher', port: 'tools' } }
		],
		settings: {}
	};
}
