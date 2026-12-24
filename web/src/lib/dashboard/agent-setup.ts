import { DOCS_URL } from '#lib/dashboard/help-links.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * How each AI agent is connected to /mcp with a key.
 *
 * No command holds the key itself: the agent saves the name KILASFLOW_KEY and
 * reads the key when it starts, so the key stays out of the shell history and
 * out of the agent's own configuration. The single quotes are what keeps the
 * shell from filling it in.
 */
export const AGENTS = ['claude-code', 'hermes', 'openclaw', 'codex', 'grok', 'other'] as const;
export type Agent = (typeof AGENTS)[number];

export interface AgentSetup {
	/** What to do with the text below it, and with the key. */
	step: string;
	text: string;
	/** What to do once that is in place. */
	then: string;
	/** The text is complete as it stands. For an agent we don't know, it has a gap to fill in. */
	ready: boolean;
}

export const AGENT_GUIDE_URL = `${DOCS_URL}/guides/connect-an-ai-agent/`;
export const APP_SIGN_IN_GUIDE_URL = `${AGENT_GUIDE_URL}#claude-chatgpt-and-openai-dots`;

const HEADER = "--header 'Authorization: Bearer ${KILASFLOW_KEY}'";

/** Where agents and apps connect to this server. */
export function agentAddress(): string {
	return `${window.location.origin}/mcp`;
}

export function agentName(agent: Agent): string {
	switch (agent) {
		case 'claude-code':
			return 'Claude Code';
		case 'hermes':
			return 'Hermes';
		case 'openclaw':
			return 'OpenClaw';
		case 'codex':
			return 'Codex';
		case 'grok':
			return 'Grok';
		case 'other':
			return m.settings_agent_other();
	}
}

export function agentSetup(agent: Agent, address: string): AgentSetup {
	const step = m.settings_agent_step_run({ agent: agentName(agent) });
	const then = m.settings_agent_then();
	switch (agent) {
		case 'claude-code':
			return { step, then, ready: true, text: `claude mcp add --scope user --transport http kilasflow ${address} \\\n  ${HEADER}` };
		case 'hermes':
			return {
				step: m.settings_agent_step_config({ file: '~/.hermes/.env', config: '~/.hermes/config.yaml' }),
				then,
				ready: true,
				text: `mcp_servers:\n  kilasflow:\n    url: ${address}\n    headers:\n      Authorization: "Bearer \${KILASFLOW_KEY}"`
			};
		case 'openclaw':
			return {
				step: m.settings_agent_step_file({ file: '~/.openclaw/.env' }),
				then: m.settings_agent_then_gateway(),
				ready: true,
				text: `openclaw mcp add kilasflow --url ${address} \\\n  --transport streamable-http --header 'Authorization=Bearer \${KILASFLOW_KEY}' --no-probe\nopenclaw mcp probe kilasflow`
			};
		case 'codex':
			return { step, then, ready: true, text: `codex mcp add kilasflow --url ${address} \\\n  --bearer-token-env-var KILASFLOW_KEY` };
		case 'grok':
			return { step, then, ready: true, text: `grok mcp add --transport http kilasflow ${address} \\\n  ${HEADER}\ngrok mcp doctor kilasflow` };
		case 'other':
			return { step: m.settings_agent_step_other(), then, ready: false, text: 'Authorization: Bearer <key>' };
	}
}
