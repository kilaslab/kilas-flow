import { existsSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { AGENT_GUIDE_URL, AGENTS, agentSetup, APP_SIGN_IN_GUIDE_URL } from './agent-setup';
import { DOCS_URL } from './help-links';

const ADDRESS = 'https://flows.example.com/mcp';
const text = (agent: (typeof AGENTS)[number]) => agentSetup(agent, ADDRESS).text;

describe('connecting an agent', () => {
	it('gives each agent its own command, with this address', () => {
		expect(text('claude-code')).toBe(
			"claude mcp add --scope user --transport http kilasflow https://flows.example.com/mcp \\\n  --header 'Authorization: Bearer ${KILASFLOW_KEY}'"
		);
		expect(text('hermes')).toBe(
			'mcp_servers:\n  kilasflow:\n    url: https://flows.example.com/mcp\n    headers:\n      Authorization: "Bearer ${KILASFLOW_KEY}"'
		);
		expect(text('openclaw')).toBe(
			"openclaw mcp add kilasflow --url https://flows.example.com/mcp \\\n  --transport streamable-http --header 'Authorization=Bearer ${KILASFLOW_KEY}' --no-probe\nopenclaw mcp probe kilasflow"
		);
		expect(text('codex')).toBe('codex mcp add kilasflow --url https://flows.example.com/mcp \\\n  --bearer-token-env-var KILASFLOW_KEY');
		expect(text('grok')).toBe(
			"grok mcp add --transport http kilasflow https://flows.example.com/mcp \\\n  --header 'Authorization: Bearer ${KILASFLOW_KEY}'\ngrok mcp doctor kilasflow"
		);
	});

	// In double quotes the shell would fill the key in, and the agent would save it.
	it('keeps the shell from reading the key in every command', () => {
		for (const agent of AGENTS.filter((name) => name !== 'hermes' && name !== 'other')) {
			expect(text(agent).replace(/'[^']*'/g, ''), agent).not.toContain('$');
		}
	});

	it('says where the key goes', () => {
		for (const agent of AGENTS.filter((name) => name !== 'other')) expect(agentSetup(agent, ADDRESS).step, agent).toContain('KILASFLOW_KEY');
	});

	it('links to a page and a heading that exist', () => {
		const page = fileURLToPath(new URL(`../../../../docs/src/content/docs${AGENT_GUIDE_URL.slice(DOCS_URL.length, -1)}.md`, import.meta.url));
		expect(existsSync(page)).toBe(true);
		const anchors = [...readFileSync(page, 'utf8').matchAll(/^## (.+)$/gm)].map(([, heading]) =>
			heading.toLowerCase().replace(/[^\w\s-]/g, '').replaceAll(' ', '-')
		);
		expect(anchors).toContain(APP_SIGN_IN_GUIDE_URL.split('#')[1]);
	});
});
