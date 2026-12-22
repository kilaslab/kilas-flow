import { mkdtemp, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { createCredential } from './seed';

// A stand-in for Claude Code: it prints what the real program prints for a run
// that reads a file, changes it and runs the tests, and writes that file. No
// model is called.
const LINES = [
	{ type: 'system', subtype: 'init', session_id: 's', model: 'claude-sonnet-5-6' },
	{ type: 'assistant', message: { content: [{ type: 'tool_use', name: 'Read', input: { file_path: 'src/cart.js' } }] } },
	{ type: 'assistant', message: { content: [{ type: 'tool_use', name: 'Edit', input: { file_path: 'src/cart.js' } }] } },
	{ type: 'assistant', message: { content: [{ type: 'tool_use', name: 'Bash', input: { command: 'npm test' } }] } },
	{
		type: 'result',
		subtype: 'success',
		is_error: false,
		result: 'The discount was taken off before the quantity was applied. I moved it to the line total, and the 14 cart tests pass.',
		num_turns: 4,
		session_id: 's',
		total_cost_usd: 0.0312,
		usage: { input_tokens: 5210, output_tokens: 640, cache_read_input_tokens: 18230 }
	}
];

/** Writes the stand-in and returns its path. */
export async function scriptedCodingAgent(): Promise<string> {
	const path = join(await mkdtemp(join(tmpdir(), 'kilasflow-agent-')), 'claude');
	const said = LINES.map((line) => `echo '${JSON.stringify(line)}'`).join('\n');
	await writeFile(
		path,
		`#!/bin/sh
case "$*" in
*--help*) echo "--restricted --safe-mode --permission-prompts --strict-mcp-config --max-budget-usd"; exit 0 ;;
esac
cat > /dev/null
mkdir -p src
echo 'export const total = (line) => line.price * line.quantity - line.discount;' > src/cart.js
${said}
`,
		{ mode: 0o755 }
	);
	return path;
}

/** Manual Trigger → Coding Agent, with a key for it. */
export async function codingAgentDocument(baseURL: string, name: string, parameters: Record<string, unknown> = {}): Promise<Record<string, unknown>> {
	const credential = await createCredential(baseURL, { name: 'Anthropic key', type: 'anthropicApi', fields: { apiKey: 'sk-ant-e2e' } });
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'agent',
				name: 'Fix the cart',
				type: 'kilasflow.codingAgent',
				typeVersion: 1,
				position: { x: 260, y: 0 },
				parameters: {
					agent: 'claudeCode',
					prompt: 'The cart total is wrong when a line has a discount. Find out why, fix it, and run the tests.',
					folder: 'shop',
					permission: 'edit',
					...parameters
				},
				credentials: { anthropicApi: credential.id }
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'agent', port: 'main' } }],
		settings: {}
	};
}
