/**
 * Renders the node reference and the credential-type reference into the docs
 * site from a real binary.
 *
 * The pages describe what a default install serves: `GET /api/v1/node-types`
 * and `GET /api/v1/credential-types` of a KilasFlow server built and booted
 * right here (the same arrangement as scripts/generate-api-reference.mjs),
 * plus one thing the API does not serve: the n8n mapping table, which
 * scripts/n8n-mappings prints from the importer.
 *
 * Usage:
 *
 *   node scripts/generate-node-catalogue.mjs          # regenerate the pages
 *   node scripts/generate-node-catalogue.mjs --check  # fail if any is stale
 *
 * It writes reference/node-catalogue.md (the index), one page per node type
 * under reference/nodes/, and reference/credential-types.md. It owns the
 * reference/nodes/ folder: a page there that no node type produces is removed,
 * and --check fails on one. The index and the credential page carry their
 * counts, which scripts/docs-facts compares with the Go packages.
 */

import { execFile } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import { withServerURL } from './openapi-spec.mjs';

const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const referenceDir = join(repoDir, 'docs', 'src', 'content', 'docs', 'reference');
const cataloguePath = join(referenceDir, 'node-catalogue.md');
const nodesDir = join(referenceDir, 'nodes');
const credentialTypesPath = join(referenceDir, 'credential-types.md');

// The n8n node types each KilasFlow type imports from. The node-types response
// cannot carry it: N8NSource is importer plumbing and deliberately absent from
// the API. scripts/n8n-mappings asks the importer itself.
async function n8nMappings() {
	const { stdout } = await promisify(execFile)('go', ['run', './scripts/n8n-mappings'], { cwd: repoDir, maxBuffer: 1 << 24 });
	const mappings = new Map(Object.entries(JSON.parse(stdout)));
	if (mappings.size === 0) throw new Error('node-catalogue: the importer reports no n8n mappings');
	return mappings;
}

// The index is grouped the way a reader looks for a node: by the category the
// editor's picker shows it under, in this order. A category that is not listed
// comes after these, so a new one cannot go missing.
const categoryOrder = ['Triggers', 'Core', 'Flow', 'Transform', 'Datastore', 'Database', 'AI', 'Files', 'Communication', 'Messaging', 'Productivity', 'Data', 'Development', 'Analytics', 'Marketing'];
const lastCategories = ['Annotation', 'Imported'];

// AI is the one category too large for a single table. What a node plugs into
// says what it is for: its first output's kind.
const aiGroups = [
	['Agents and chains', (output) => output === undefined || output === 'main'],
	['Models', (output) => output === 'ai_languageModel'],
	['Memory', (output) => output === 'ai_memory'],
	['Tools', (output) => output === 'ai_tool'],
	['Vector stores and what they take', () => true]
];

function indexGroups(types, newestOf) {
	const byCategory = new Map();
	for (const type of types) {
		const category = newestOf(type).category || 'Other';
		if (!byCategory.has(category)) byCategory.set(category, []);
		byCategory.get(category).push(type);
	}
	const rest = [...byCategory.keys()].filter((name) => !categoryOrder.includes(name) && !lastCategories.includes(name)).sort();
	const groups = [];
	for (const category of [...categoryOrder, ...rest, ...lastCategories]) {
		let members = byCategory.get(category);
		if (!members) continue;
		if (category !== 'AI') {
			groups.push([category, members]);
			continue;
		}
		for (const [name, belongs] of aiGroups) {
			const taken = members.filter((type) => belongs(newestOf(type).outputs?.[0]?.kind));
			members = members.filter((type) => !taken.includes(type));
			if (taken.length > 0) groups.push([`AI: ${name.toLowerCase()}`, taken]);
		}
	}
	return groups;
}

// The first sentence of a description says what the node is for; the rest is on
// its own page.
function firstSentence(text) {
	const line = oneLine(text);
	const end = line.search(/\.(\s|$)/);
	return end < 0 ? line : line.slice(0, end + 1);
}

function oneLine(text) {
	return String(text ?? '').replace(/\s+/g, ' ').trim();
}

function sentence(text) {
	return /[.?!…]$/.test(text) ? text : `${text}.`;
}

// markdown escapes what a catalogue's plain text would turn into markup: a
// table's pipe everywhere, and emphasis, tags and links outside code spans.
function markdown(text) {
	return withCode(oneLine(text))
		.split(/(`[^`]*`)/)
		.map((piece, index) => {
			const escaped = index % 2 ? piece : piece.replace(/\\/g, '\\\\').replace(/[*<[\]]/g, '\\$&').replace(/(^|\W)_|_(?=\W|$)/g, (match) => match.replace('_', '\\_'));
			return escaped.replace(/\|/g, '\\|');
		})
		.join('');
}

// github-slugger's rule, reimplemented for the links to a heading: lowercase,
// drop anything that is not a word character, hyphen or space, spaces to
// hyphens. The link validator checks anchors at build time, so a mismatch
// here fails `make docs-build` rather than shipping a dead link.
function slug(text) {
	return text.toLowerCase().replace(/[^\w\- ]/g, '').replace(/ /g, '-');
}

// withCode puts JSON and expressions of a description in code spans. As prose
// their quotes would turn into curly ones, which nobody can paste.
function withCode(text) {
	return text
		.split(/(`[^`]*`)/)
		.map((piece, index) => {
			if (index % 2) return piece;
			let out = '';
			for (let at = 0; at < piece.length; at += 1) {
				if (/^(?:\{\s?"|\{\{|\[\{\s?"|\[")/.test(piece.slice(at))) {
					let depth = 0;
					let end = at;
					do {
						if ('{['.includes(piece[end])) depth += 1;
						if ('}]'.includes(piece[end])) depth -= 1;
						end += 1;
					} while (depth > 0 && end < piece.length);
					if (depth === 0) {
						out += `\`${piece.slice(at, end)}\``;
						at = end - 1;
						continue;
					}
				}
				out += piece[at];
			}
			return out;
		})
		.join('');
}

function kebab(text) {
	return text
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, '-')
		.replace(/^-+|-+$/g, '');
}

const code = (value) => (String(value).includes('`') ? `\`\` ${value} \`\`` : `\`${value}\``);

function listed(items, last = 'and') {
	return items.length < 2 ? items.join('') : `${items.slice(0, -1).join(', ')} ${last} ${items.at(-1)}`;
}

// The value a default stands for. An expression and a resource locator are
// objects in the catalogue; a reader wants what is in them.
function defaultValue(value) {
	if (value && typeof value === 'object' && !Array.isArray(value)) {
		if (value.mode === 'expression' || value.__rl) return value.value;
		if (Object.keys(value).length === 0) return undefined;
	}
	if (Array.isArray(value) && value.length === 0) return undefined;
	return value === null || value === '' ? undefined : value;
}

// A long or many-line default does not fit a table cell; it is shown as a
// block under the table.
const isLong = (value) => typeof value === 'string' && (value.includes('\n') || value.length > 90);

function renderDefault(value) {
	const shown = defaultValue(value);
	if (shown === undefined) return '';
	if (isLong(shown)) return 'below';
	return code((typeof shown === 'object' ? JSON.stringify(shown) : String(shown)).replace(/\|/g, '\\|'));
}

// table drops every column that no row fills.
function table(headings, rows) {
	const kept = headings.map((_, index) => index === 0 || rows.some((row) => row[index]));
	const line = (cells) => `| ${cells.filter((_, index) => kept[index]).join(' | ')} |`;
	return [line(headings), line(headings.map(() => '---')), ...rows.map(line), ''];
}

const maxOptions = 30;

function renderDescription(field) {
	const parts = [];
	if (field.description) parts.push(sentence(markdown(field.description)));
	const { minValue, maxValue } = field.typeOptions ?? {};
	if (minValue !== undefined && maxValue !== undefined) parts.push(`${minValue} to ${maxValue}.`);
	else if (minValue !== undefined) parts.push(`At least ${minValue}.`);
	else if (maxValue !== undefined) parts.push(`At most ${maxValue}.`);
	const options = (field.options ?? []).map((option) => option.value ?? option.label).filter((value) => value !== '');
	if (options.length > 0) {
		const shown = options.slice(0, maxOptions).map((value) => code(value));
		const more = options.length - shown.length;
		parts.push(`${field.kind === 'multiOptions' ? 'Any of' : 'One of'} ${more > 0 ? `${shown.join(', ')} and ${more} more` : listed(shown, 'or')}.`);
	}
	const modes = (field.modes ?? []).map((mode) => code(mode.name));
	if (modes.length > 0) parts.push(`${modes.length > 1 ? 'Modes' : 'Mode'}: ${listed(modes)}.`);
	return parts.join(' ');
}

function renderKind(field) {
	const kind = field.typeOptions?.multipleValues && field.kind !== 'fixedCollection' ? `list of ${field.kind}` : field.kind;
	return [kind, field.required && 'required', field.secret && 'secret'].filter(Boolean).join(', ');
}

// flatten lists a field and what a collection holds, with dotted keys.
function flatten(fields, prefix = '') {
	return fields.flatMap((field) => [{ ...field, path: `${prefix}${field.key}` }, ...flatten(field.fields ?? [], `${prefix}${field.key}.`)]);
}

// renderValue is a line with the kind and the default, and the description
// under it. Two columns fit the page; five pushed the description off it.
function renderValue(field) {
	const fallback = renderDefault(field.default);
	const first = [renderKind(field), fallback && `default ${fallback}`].filter(Boolean).join(', ');
	return [first, renderDescription(field)].filter(Boolean).join('<br />');
}

function renderFields(fields) {
	const flat = flatten(fields);
	const lines = table(
		['Field', 'What it takes'],
		flat.map((field) => [`${markdown(field.label || field.key)}<br />${code(field.path)}`, renderValue(field)])
	);
	for (const field of flat) {
		const value = defaultValue(field.default);
		if (!isLong(value)) continue;
		lines.push(`The default of \`${field.path}\`:`, '', '```text', ...value.trimEnd().split('\n'), '```', '');
	}
	return lines;
}

// The hand-written page that teaches a node, by type. A link to a page that
// moved fails the docs build.
const guides = {
	agents: ['AI agents', '/guides/ai-agents/'],
	vectors: ['Vector search', '/guides/vector-search/'],
	files: ['Work with files', '/guides/files/'],
	pages: ['Lists that come in pages', '/guides/lists-in-pages/'],
	tables: ['Data tables', '/guides/data-tables/'],
	javascript: ['JavaScript code', '/guides/code-javascript/'],
	python: ['Python code', '/guides/code-python/'],
	codingAgent: ['Coding Agent', '/guides/coding-agent/'],
	command: ['Execute Command', '/guides/execute-command/'],
	person: ['Ask a person and wait', '/guides/ask-a-person/'],
	chat: ['Chat Trigger', '/concepts/chat-trigger/'],
	respondToChat: ['Respond to Chat', '/concepts/chat-trigger/#respond-to-chat'],
	endpoints: ['API endpoints', '/concepts/api-endpoints/'],
	triggers: ['Triggers and webhooks', '/concepts/webhooks/'],
	answers: ['Four ways to answer', '/concepts/webhooks/#four-ways-to-answer'],
	forms: ['Forms', '/concepts/webhooks/#form'],
	formPages: ['Multi-page forms', '/concepts/webhooks/#multi-page-forms'],
	services: ['Triggers a service calls', '/concepts/webhooks/#triggers-a-service-calls'],
	polling: ['Triggers that look for something new', '/concepts/webhooks/#triggers-that-look-for-something-new'],
	schedule: ['Scheduling', '/concepts/webhooks/#scheduling'],
	mcp: ['MCP Server Trigger', '/concepts/webhooks/#mcp-server-trigger'],
	events: ['Events from your app', '/guides/app-events/'],
	tools: ['Workflows as tools of your AI agent', '/guides/agent-tools/'],
	subworkflows: ['Sub-workflows', '/concepts/execution-model/#sub-workflows'],
	loops: ['Loops', '/concepts/execution-model/#loops'],
	customData: ['Custom execution data', '/concepts/execution-model/#custom-execution-data'],
	failures: ['Hear about failures', '/guides/test-and-debug/#hear-about-failures'],
	login: ['Sign up and log in', '/guides/sign-up-and-log-in/'],
	n8n: ['Replace a placeholder', '/guides/n8n-migration/#replace-a-placeholder']
};

const guideOfType = {
	'kilasflow.agent': 'agents',
	'kilasflow.agentSkill': 'codingAgent',
	'kilasflow.apiEndpoint': 'endpoints',
	'kilasflow.chatTrigger': 'chat',
	'kilasflow.code': 'javascript',
	'kilasflow.codeTool': 'javascript',
	'kilasflow.codingAgent': 'codingAgent',
	'kilasflow.compression': 'files',
	'kilasflow.convertToFile': 'files',
	'kilasflow.datastore': 'tables',
	'kilasflow.datastoreTool': 'tables',
	'kilasflow.editImage': 'files',
	'kilasflow.emailReadImap': 'polling',
	'kilasflow.errorTrigger': 'failures',
	'kilasflow.executeCommand': 'command',
	'kilasflow.executeWorkflow': 'subworkflows',
	'kilasflow.executeWorkflowTrigger': 'subworkflows',
	'kilasflow.executionData': 'customData',
	'kilasflow.extractFromFile': 'files',
	'kilasflow.foreignCode': 'javascript',
	'kilasflow.pyCode': 'python',
	'kilasflow.form': 'formPages',
	'kilasflow.formTrigger': 'forms',
	'kilasflow.gmailTrigger': 'polling',
	'kilasflow.googleCalendarTrigger': 'polling',
	'kilasflow.googleDriveTrigger': 'polling',
	'kilasflow.googleSheetsTrigger': 'polling',
	'kilasflow.hostEvent': 'events',
	'kilasflow.httpRequest': 'pages',
	'kilasflow.humanReview': 'person',
	'kilasflow.jsCode': 'javascript',
	'kilasflow.jwt': 'login',
	'kilasflow.loop': 'loops',
	'kilasflow.mcpTrigger': 'mcp',
	'kilasflow.readWriteFile': 'files',
	'kilasflow.respondToChat': 'respondToChat',
	'kilasflow.respondToWebhook': 'answers',
	'kilasflow.rssFeedReadTrigger': 'polling',
	'kilasflow.schedule': 'schedule',
	'kilasflow.slackTrigger': 'services',
	'kilasflow.telegramTrigger': 'services',
	'kilasflow.toolTrigger': 'tools',
	'kilasflow.unsupported': 'n8n',
	'kilasflow.vectorStoreTool': 'vectors',
	'kilasflow.wait': 'person',
	'kilasflow.webhook': 'triggers',
	'kilasflow.whatsAppTrigger': 'services',
	'pack.wahaTrigger': 'services'
};

// A node that only plugs into an AI node is taught where that node is.
const guideOfOutput = {
	ai_languageModel: 'agents',
	ai_memory: 'agents',
	ai_tool: 'agents',
	ai_outputParser: 'agents',
	ai_embedding: 'vectors',
	ai_vectorStore: 'vectors',
	ai_retriever: 'vectors',
	ai_reranker: 'vectors',
	ai_document: 'vectors',
	ai_textSplitter: 'vectors'
};

function guideFor(definition) {
	const key = guideOfType[definition.type] ?? (definition.outputs ?? []).map((port) => guideOfOutput[port.kind]).find(Boolean) ?? (definition.type.startsWith('kilasflow.vectorStore') ? 'vectors' : undefined);
	return key && guides[key];
}

// Ports are worth a line only where they are more than one plain `main`.
const isPlain = (ports) => ports.length === 1 && ports[0].kind === 'main';

function renderPorts(ports) {
	if (ports.length === 0) return 'none';
	return ports
		.map((port) => {
			const name = port.displayName ? markdown(port.displayName) : code(port.name);
			const notes = [port.kind !== 'main' && code(port.kind), port.required && 'required'].filter(Boolean);
			return notes.length > 0 ? `${name} (${notes.join(', ')})` : name;
		})
		.join(', ');
}

function group(nodeTypes) {
	const byType = new Map();
	for (const definition of nodeTypes) {
		if (!byType.has(definition.type)) byType.set(definition.type, []);
		byType.get(definition.type).push(definition);
	}
	return byType;
}

// The page of each type is named after what the editor calls the node. Two
// nodes with one name get the last part of their type behind it.
function pageNames(byType) {
	const taken = new Map();
	for (const [type, definitions] of byType) {
		const name = kebab(definitions.at(-1).displayName);
		taken.set(name, [...(taken.get(name) ?? []), type]);
	}
	const names = new Map();
	for (const [name, types] of taken) {
		for (const type of types) names.set(type, types.length === 1 ? name : `${name}-${kebab(type.split('.').at(-1))}`);
	}
	if (new Set(names.values()).size !== byType.size) throw new Error('node-catalogue: two node types share one page name');
	return names;
}

const generatedBy = (details = '') => `<!-- Generated by scripts/generate-node-catalogue.mjs. Do not edit by hand.${details} -->`;

function renderIndex(byType, names, counts) {
	const newestOf = (type) => byType.get(type).at(-1);
	const trials = [...byType.keys()].filter((type) => newestOf(type).trial);
	const lines = [
		'---',
		'title: Nodes',
		'description: Every node that comes with KilasFlow, by category.',
		'---',
		'',
		generatedBy(` ${counts}`),
		'',
		`A new server has these **${byType.size - trials.length} nodes**${trials.length > 0 ? `, and ${listed(trials.map((type) => newestOf(type).displayName), 'and')} as an experiment that is off` : ''}. [Node packs](/guides/build-nodes-for-your-api/) add more. [\`GET /api/v1/node-types\`](/reference/api/nodes/) lists the nodes of your own server.`,
		''
	];
	for (const [heading, members] of indexGroups([...byType.keys()].sort(), newestOf)) {
		members.sort((left, right) => newestOf(left).displayName.localeCompare(newestOf(right).displayName, 'en'));
		lines.push(`## ${heading}`, '');
		lines.push(
			...table(
				['Node', 'What it does'],
				// The id is the heading this node had when all nodes were one page.
				members.map((type) => [`<a id="${slug(type)}"></a>[${markdown(newestOf(type).displayName)}](/reference/nodes/${names.get(type)}/)`, markdown(firstSentence(newestOf(type).description))])
			)
		);
	}
	return lines.join('\n');
}

// What the numbers on a node's picture point at.
const numbersOn = {
	'api-endpoint': ': 1, copy the address. 2, Method. 3, Path',
	'data-table': ': 1, Operation. 2, the table. 3, a value for each column',
	'when-chat-message-received': ': 1, Make chat public. 2, copy the address'
};

function renderNode(definitions, credentialTypes, mappings, page) {
	const newest = definitions.at(-1);
	const isImported = newest.category === 'Imported';
	const description = oneLine(newest.description) || newest.displayName;
	const lede = firstSentence(description);
	const rest = description.slice(lede.length).trim();
	const lines = ['---', `title: ${JSON.stringify(newest.displayName)}`, `description: ${JSON.stringify(sentence(withCode(lede)))}`, '---', '', generatedBy(), ''];
	if (rest) lines.push(sentence(markdown(rest)), '');
	const guide = guideFor(newest);
	if (guide) lines.push(`Guide: [${guide[0]}](${guide[1]}).`, '');

	const facts = [['Version', listed(definitions.map((definition) => String(definition.version)))]];
	const credentials = newest.credentials ?? [];
	if (credentials.length > 0) {
		const link = (credential) => {
			const known = credentialTypes.find((type) => type.id === credential.type);
			if (!known) throw new Error(`node-catalogue: ${newest.type} names the unknown credential type ${credential.type}`);
			return `[${markdown(known.displayName)}](/reference/credential-types/#${slug(known.displayName)})${credential.required ? ' (required)' : ''}`;
		};
		facts.push([credentials.length > 1 ? 'Credentials' : 'Credential', credentials.map(link).join(', ')]);
	}
	// A placeholder has every port there is, since it stands for any node.
	const inputs = isImported ? [] : (newest.inputs ?? []);
	const outputs = isImported ? [] : (newest.outputs ?? []);
	if (inputs.length > 0 && !isPlain(inputs)) facts.push(['Inputs', renderPorts(inputs)]);
	if ((outputs.length > 0 || inputs.length > 0) && !isPlain(outputs)) facts.push(['Outputs', renderPorts(outputs)]);
	const n8n = mappings.get(newest.type) ?? [];
	if (n8n.length > 0) facts.push([`[n8n ${n8n.length > 1 ? 'nodes' : 'node'}](/reference/n8n-nodes/) it replaces`, n8n.map((entry) => code(entry)).join(', ')]);
	if (newest.documentationUrl) facts.push(["The service's own documentation", `[${new URL(newest.documentationUrl).host}](${newest.documentationUrl})`]);
	lines.push(...table(['Type', code(newest.type)], facts));

	// A notice is text in the node's panel, not a value; an imported node's
	// notices are values the importer writes.
	const isText = (field) => field.kind === 'notice' && !isImported;
	const parameters = newest.parameters ?? [];
	for (const notice of parameters.filter(isText)) {
		lines.push(`**${markdown(notice.label).replace(/\.$/, '')}.** ${sentence(markdown(notice.description))}`, '');
	}
	// e2e/docs-pictures/nodes.spec.ts takes these, for the nodes people use most.
	const picture = `node-${page}-light.webp`;
	if (existsSync(new URL(`../docs/src/assets/guides/${picture}`, import.meta.url))) {
		lines.push(`![The settings of the ${markdown(newest.displayName)} node in the editor${numbersOn[page] ?? ''}](../../../../assets/guides/${picture})`, '');
	}
	const fields = parameters.filter((field) => !isText(field));
	if (fields.length === 0) return lines.join('\n');
	lines.push('## Parameters', '');
	const notes = [];
	if (definitions.length > 1) notes.push(`These are the parameters of version ${newest.version}.`);
	if (flatten(fields).some((field) => field.required && field.visibleWhen)) {
		notes.push('The editor shows a field when it applies, and a field is required only then.');
	}
	if (fields.some((field) => (field.fields ?? []).some((nested) => renderDefault(nested.default)))) {
		notes.push('A key with a dot is an option you add. Its default is the value it has when you add it.');
	}
	if (notes.length > 0) lines.push(notes.join(' '), '');
	lines.push(...renderFields(fields));
	return lines.join('\n');
}

// The types whose secret goes wherever the request goes until its owner names
// hosts, and those whose secret never leaves the server. Every other type
// without hosts of its own is a server the credential names.
const checksOnly = new Set(['hmacAuth', 'jwtAuth', 'sqlite', 'whatsAppTriggerApi']);
const isServer = (type) => type.fields?.some((field) => field.key === 'host');

function renderHosts(type) {
	const label = (key) => type.fields.find((field) => field.key === key)?.label ?? key;
	if (type.defaultDomains?.length) return `Sent only to ${listed(type.defaultDomains.map(code))}.`;
	if (type.defaultDomainPatterns?.length) {
		return `Sent only to ${listed(type.defaultDomainPatterns.map(code))}, with the credential's own **${label(type.defaultDomainsFrom)}**.`;
	}
	if (type.defaultDomainsFrom) return `Sent only to the host in **${label(type.defaultDomainsFrom)}**.`;
	if (checksOnly.has(type.id)) return '';
	if (isServer(type)) return `Sent only to the server in **${label('host')}**.`;
	return '**Can go to any host** until you fill in **Allowed hosts**.';
}

function renderCredentialTypes(credentialTypes) {
	const types = [...credentialTypes].sort((left, right) => left.displayName.localeCompare(right.displayName, 'en'));
	const headings = new Set(types.map((type) => slug(type.displayName)));
	if (headings.size !== types.length) throw new Error('node-catalogue: two credential types share one name');
	const lines = [
		'---',
		'title: Credential types',
		'description: The fields of every credential type, and the hosts each one is sent to.',
		'---',
		'',
		generatedBy(),
		'',
		`KilasFlow has **${types.length} credential types**, and a [node pack](/reference/node-packs/#credential-types) can add its own. KilasFlow can test a testable type against the service, before and after you save it.`,
		'',
		'Under each type you see where its secret may go. **Allowed hosts** on a credential replaces that. [Credentials](/concepts/credentials/) has the rules.',
		'',
		...table(
			['Name', 'Type', 'Testable'],
			types.map((type) => [`[${markdown(type.displayName)}](#${slug(type.displayName)})`, code(type.id), type.testable ? 'yes' : 'no'])
		)
	];
	for (const type of types) {
		// The heading was the type's id before; its anchor stays.
		if (!headings.has(slug(type.id))) lines.push(`<a id="${slug(type.id)}"></a>`, '');
		lines.push(`## ${markdown(type.displayName)}`, '');
		const hosts = renderHosts(type);
		lines.push(sentence(markdown(type.description || type.displayName)), '');
		if (hosts) lines.push(hosts, '');
		lines.push(...renderFields(type.fields ?? []));
	}
	return lines.join('\n');
}

async function main() {
	const check = process.argv.includes('--check');
	const mappings = await n8nMappings();
	const { nodeTypes, credentialTypes } = await withServerURL(async (baseURL) => {
		const [nodesResponse, credentialsResponse] = await Promise.all([fetch(`${baseURL}/api/v1/node-types`), fetch(`${baseURL}/api/v1/credential-types`)]);
		if (!nodesResponse.ok || !credentialsResponse.ok) {
			throw new Error(`node-catalogue: catalogue endpoints answered ${nodesResponse.status}/${credentialsResponse.status}`);
		}
		return { nodeTypes: await nodesResponse.json(), credentialTypes: await credentialsResponse.json() };
	});

	const byType = group(nodeTypes);
	const unknown = Object.keys(guideOfType).filter((type) => !byType.has(type));
	if (unknown.length > 0) throw new Error(`node-catalogue: guideOfType names types the server does not have: ${unknown.join(', ')}`);
	const names = pageNames(byType);
	const packs = nodeTypes.filter((definition) => definition.source === 'pack');
	const shipped = nodeTypes.filter((definition) => !definition.trial);
	const counts = `${group(shipped).size} node types in ${shipped.length} versions, ${new Set(packs.map((definition) => definition.type)).size} types in ${packs.length} versions from packs.`;
	const outputs = new Map();
	outputs.set(cataloguePath, renderIndex(byType, names, counts));
	outputs.set(credentialTypesPath, renderCredentialTypes(credentialTypes));
	for (const [type, definitions] of byType) {
		outputs.set(join(nodesDir, `${names.get(type)}.md`), renderNode(definitions, credentialTypes, mappings, names.get(type)));
	}
	await mkdir(nodesDir, { recursive: true });
	const extra = (await readdir(nodesDir)).map((name) => join(nodesDir, name)).filter((path) => !outputs.has(path));

	if (!check) {
		for (const path of extra) await rm(path);
		for (const [path, content] of outputs) await writeFile(path, content);
		console.log(`node-catalogue: wrote ${outputs.size} pages (${counts} ${credentialTypes.length} credential types)`);
		return;
	}
	const stale = extra.map((path) => `${path} belongs to no node type`);
	for (const [path, content] of outputs) {
		const committed = await readFile(path, 'utf8').catch(() => undefined);
		if (committed === undefined) stale.push(`${path} is missing`);
		else if (committed !== content) stale.push(`${path} is stale`);
	}
	if (stale.length > 0) {
		throw new Error(`node-catalogue: ${stale.join('\nnode-catalogue: ')}\nRun \`make generate-node-catalogue\` and commit the result.`);
	}
	console.log(`node-catalogue: ${outputs.size} pages fresh (${counts} ${credentialTypes.length} credential types)`);
}

try {
	await main();
} catch (error) {
	console.error(error.message);
	process.exit(1);
}
