/**
 * Renders the node catalogue and the credential-type reference into the docs
 * site from a real binary.
 *
 * Both pages describe the catalogue a default install serves, which is a
 * product fact: the parameters, ports and credential types a workflow author
 * can pick. Neither page is hand-written, for the same reason the API
 * reference is not — a hand-written copy drifts the first time a node gains a
 * parameter. The data comes from `GET /api/v1/node-types` and
 * `GET /api/v1/credential-types` of a KilasFlow server built and booted right
 * here (the same arrangement as scripts/generate-api-reference.mjs), plus
 * one thing the API does not serve: the n8n mapping table, which
 * scripts/n8n-mappings prints from the importer.
 *
 * Usage:
 *
 *   node scripts/generate-node-catalogue.mjs          # regenerate the pages
 *   node scripts/generate-node-catalogue.mjs --check  # fail if either is stale
 *
 * One structured page per reference rather than one page per node type:
 * 69 types would be 69 pages a reader has to search between, while one page
 * with an index table and deep links is one Ctrl-F. The page's counts are
 * part of the committed output, so the check below is the drift gate: a node
 * added or removed changes the byte-compare, exactly like the catalogue-size
 * facts scripts/docs-facts writes.
 */

import { execFile } from 'node:child_process';
import { readFile, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import { withServerURL } from './openapi-spec.mjs';

const repoDir = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const referenceDir = join(repoDir, 'docs', 'src', 'content', 'docs', 'reference');
const cataloguePath = join(referenceDir, 'node-catalogue.md');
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

// The first sentence of a description says what the node is for; the rest is in
// its own section.
function firstSentence(text) {
	const line = oneLine(text);
	const end = line.search(/\.(\s|$)/);
	return end < 0 ? line : line.slice(0, end + 1);
}

function oneLine(text) {
	return String(text ?? '').replace(/\s+/g, ' ').replace(/\|/g, '\\|').trim();
}

// github-slugger's rule, reimplemented for the index's deep links: lowercase,
// drop anything that is not a word character, hyphen or space, spaces to
// hyphens. The link validator checks anchors at build time, so a mismatch
// here fails `make docs-build` rather than shipping a dead link.
function slug(text) {
	return text.toLowerCase().replace(/[^\w\- ]/g, '').replace(/ /g, '-');
}

function renderPorts(ports) {
	if (!ports || ports.length === 0) return '—';
	return ports.map((port) => `\`${port.name}\` (${port.kind}${port.displayName ? `, ${port.displayName}` : ''})`).join(', ');
}

function renderDefault(value) {
	if (value === undefined || value === null || value === '') return '—';
	if (typeof value === 'object') return `\`${JSON.stringify(value)}\``;
	return `\`${String(value)}\``;
}

// renderParameters flattens one node's parameter list into table rows, one
// level of nesting included (dotted keys), with an option parameter's values
// inline — capped, because a picker with twenty options is what the editor
// is for; the page says which values exist, not all of them at any width.
function renderParameters(lines, definition) {
	const parameters = definition.parameters ?? [];
	if (parameters.length === 0) return;
	lines.push('Parameters:');
	lines.push('');
	lines.push('| Parameter | Kind | Required | Default | Description |');
	lines.push('| --- | --- | --- | --- | --- |');
	for (const parameter of parameters) {
		const description = oneLine(parameter.description);
		const options = (parameter.options ?? []).map((option) => option.value ?? option.label);
		const optionNote = options.length > 0 ? ` Options: ${options.slice(0, 12).map((value) => `\`${value}\``).join(', ')}${options.length > 12 ? ', …' : ''}.` : '';
		const modes = (parameter.modes ?? []).map((mode) => mode.name);
		const modeNote = modes.length > 0 ? ` Modes: ${modes.map((mode) => `\`${mode}\``).join(', ')}.` : '';
		lines.push(`| \`${parameter.key}\` | ${parameter.kind} | ${parameter.required ? 'yes' : 'no'} | ${renderDefault(parameter.default)} | ${description}${optionNote}${modeNote} |`);
		for (const field of parameter.fields ?? []) {
			const fieldOptions = (field.options ?? []).map((option) => option.value ?? option.label);
			const fieldOptionNote = fieldOptions.length > 0 ? ` Options: ${fieldOptions.slice(0, 12).map((value) => `\`${value}\``).join(', ')}${fieldOptions.length > 12 ? ', …' : ''}.` : '';
			lines.push(`| \`${parameter.key}.${field.key}\` | ${field.kind} | ${field.required ? 'yes' : 'no'} | ${renderDefault(field.default)} | ${oneLine(field.description)}${fieldOptionNote} |`);
		}
	}
	lines.push('');
}

function renderCatalogue(nodeTypes, credentialTypes, mappings, version) {
	const byType = new Map();
	for (const definition of nodeTypes) {
		if (!byType.has(definition.type)) byType.set(definition.type, []);
		byType.get(definition.type).push(definition);
	}
	const types = [...byType.keys()].sort();
	const pairs = nodeTypes.length;
	const builtinPairs = nodeTypes.filter((definition) => definition.source === 'builtin').length;
	const packPairs = pairs - builtinPairs;
	const builtinTypes = types.filter((type) => byType.get(type)[0].source === 'builtin').length;

	const lines = [];
	lines.push('---');
	lines.push('title: Node catalogue');
	lines.push('description: Every node type a default install serves — what it does, its parameters, ports and credentials, and the n8n nodes that import onto it. Generated from the live catalogue.');
	lines.push('sidebar:');
	lines.push('  order: 7');
	lines.push('---');
	lines.push('');
	lines.push('<!-- Generated from GET /api/v1/node-types of a real binary by scripts/generate-node-catalogue.mjs — do not edit by hand. -->');
	lines.push('');
	lines.push(`> **Generated reference — KilasFlow \`${version}\`.** Produced from the node catalogue a real binary serves at \`GET /api/v1/node-types\`, not hand-written. The per-type counts and every table below are the committed output, and \`make generate-node-catalogue-check\` fails when the catalogue changes without a regeneration.`);
	lines.push('');
	lines.push(`A default install serves **${types.length} distinct node types** across **${pairs} type-and-version pairs**: ${builtinTypes} types (${builtinPairs} pairs) compiled into the binary and ${types.length - builtinTypes} types (${packPairs} pairs) from the declarative packs it ships with. This page lists every one: the index first, by category, then a section per type with its parameters, ports, credential requirements and the n8n nodes that import onto it. What a version *resolves to* is in [the node registry](/concepts/node-registry/); what a parameter *does* at run time is in each node\'s own documentation, where it carries one.`);
	lines.push('');
	lines.push("The catalogue a particular install serves can be smaller: a type scoped to other tenants is absent from `GET /node-types` by design (see [Tenant-scoped nodes](/guides/tenant-scoped-nodes/)), and an install with `KILASFLOW_PACKS_DIR` set serves its packs beside these. Ask your own instance for the truth: `curl -s -H \"Authorization: Bearer $KILASFLOW_TOKEN\" $KILASFLOW_HOST/api/v1/node-types | jq -r '.[].type'`, with an API key from **Settings**.");
	lines.push('');
	lines.push('## Index');
	lines.push('');
	const newestOf = (type) => byType.get(type)[byType.get(type).length - 1];
	for (const [heading, members] of indexGroups(types, newestOf)) {
		lines.push(`### ${heading}`);
		lines.push('');
		lines.push('| Node | What it does | Type |');
		lines.push('| --- | --- | --- |');
		for (const type of members.sort((left, right) => newestOf(left).displayName.localeCompare(newestOf(right).displayName, 'en'))) {
			lines.push(`| [${oneLine(newestOf(type).displayName)}](#${slug(type)}) | ${firstSentence(newestOf(type).description)} | \`${type}\` |`);
		}
		lines.push('');
	}
	for (const type of types) {
		const definitions = byType.get(type);
		const newest = definitions[definitions.length - 1];
		lines.push(`## ${type}`);
		lines.push('');
		const description = oneLine(newest.description) || oneLine(newest.displayName);
		lines.push(`${description}${/\.$/.test(description) ? '' : '.'}`);
		lines.push('');
		lines.push('| | |');
		lines.push('| --- | --- |');
		lines.push(`| Display name | ${oneLine(newest.displayName)} |`);
		lines.push(`| Category | ${oneLine(newest.category)}${newest.group?.length ? ` (${newest.group.join(', ')})` : ''} |`);
		lines.push(`| Versions | ${definitions.map((definition) => `\`${definition.version}\``).join(', ')} |`);
		lines.push(`| Inputs | ${renderPorts(newest.inputs)} |`);
		lines.push(`| Outputs | ${renderPorts(newest.outputs)} |`);
		const credentials = newest.credentials ?? [];
		lines.push(`| Credentials | ${credentials.length > 0 ? credentials.map((credential) => `\`${credential.type}\`${credential.required ? ' (required)' : ''}`).join(', ') : '—'} |`);
		const n8n = mappings.get(type) ?? [];
		lines.push(`| Source | ${newest.source} |`);
		lines.push(`| Imports from n8n | ${n8n.map((entry) => `\`${entry}\``).join(', ') || '—'} |`);
		if (newest.documentationUrl) lines.push(`| Documentation | ${newest.documentationUrl} |`);
		lines.push('');
		if (definitions.length > 1) {
			lines.push(`Parameters below are version \`${newest.version}\`, the newest; earlier versions may differ.`);
			lines.push('');
		}
		renderParameters(lines, newest);
	}
	return lines.join('\n') + '\n';
}

function renderCredentialTypes(credentialTypes, version) {
	const lines = [];
	lines.push('---');
	lines.push('title: Credential types');
	lines.push('description: Every credential type the server knows — its fields, which are secret, where an empty allowed-domains list may send it — generated from the live catalogue.');
	lines.push('sidebar:');
	lines.push('  order: 8');
	lines.push('---');
	lines.push('');
	lines.push('<!-- Generated from GET /api/v1/credential-types of a real binary by scripts/generate-node-catalogue.mjs — do not edit by hand. -->');
	lines.push('');
	lines.push(`> **Generated reference — KilasFlow \`${version}\`.** Produced from the credential-type catalogue a real binary serves at \`GET /api/v1/credential-types\`, not hand-written.`);
	lines.push('');
	lines.push(`**${credentialTypes.length} credential types ship**; a directory node pack can declare more of its own ([credential types in a pack](/reference/node-packs/#credential-types)), and the server that loads it lists those too. The concepts page covers [how a credential is stored, scoped and tested](/concepts/credentials/); this page is the per-type field reference an integrator or editor renders a form from.`);
	lines.push('');
	lines.push('| ID | Name | Fields | Testable |');
	lines.push('| --- | --- | --- | --- |');
	for (const type of credentialTypes) {
		lines.push(`| [\`${type.id}\`](#${slug(type.id)}) | ${oneLine(type.displayName)} | ${(type.fields ?? []).map((field) => `\`${field.key}\``).join(', ')} | ${type.testable ? 'yes' : 'no'} |`);
	}
	lines.push('');
	for (const type of credentialTypes) {
		lines.push(`## ${type.id}`);
		lines.push('');
		const description = oneLine(type.description) || oneLine(type.displayName);
		lines.push(`${description}${/\.$/.test(description) ? '' : '.'}`);
		lines.push('');
		lines.push('| Field | Required | Secret | Default | Description |');
		lines.push('| --- | --- | --- | --- | --- |');
		for (const field of type.fields ?? []) {
			lines.push(`| \`${field.key}\` | ${field.required ? 'yes' : 'no'} | ${field.secret ? 'yes' : 'no'} | ${renderDefault(field.default)} | ${oneLine(field.description)} |`);
		}
		lines.push('');
		if (type.defaultDomains?.length) {
			lines.push(`An empty allowed-domains list means **${type.defaultDomains.map((domain) => `\`${domain}\``).join(', ')}** for this type.`);
			lines.push('');
		} else if (type.defaultDomainPatterns?.length) {
			lines.push(`An empty allowed-domains list means **${type.defaultDomainPatterns.map((host) => `\`${host}\``).join(', ')}** for this type, with the credential's own \`${type.defaultDomainsFrom}\` in place of \`{${type.defaultDomainsFrom}}\`.`);
			lines.push('');
		} else if (type.defaultDomainsFrom) {
			lines.push(`An empty allowed-domains list means **the host of \`${type.defaultDomainsFrom}\`** for this type — the address its owner set.`);
			lines.push('');
		} else {
			lines.push('An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.');
			lines.push('');
		}
		lines.push(type.testable
			? 'The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.'
			: 'This type answers `untestable` on the test endpoints — there is no probe that proves it.');
		lines.push('');
	}
	return lines.join('\n') + '\n';
}

async function main() {
	const check = process.argv.includes('--check');
	const mappings = await n8nMappings();
	// One boot serves every read: the two catalogues and the OpenAPI
	// document's info block, which is where the banner's version comes from —
	// the same source the API reference's banner names.
	const { nodeTypes, credentialTypes, version } = await withServerURL(async (baseURL) => {
		const [nodesResponse, credentialsResponse, specResponse] = await Promise.all([
			fetch(`${baseURL}/api/v1/node-types`),
			fetch(`${baseURL}/api/v1/credential-types`),
			fetch(`${baseURL}/api/openapi.json`)
		]);
		if (!nodesResponse.ok || !credentialsResponse.ok) {
			throw new Error(`node-catalogue: catalogue endpoints answered ${nodesResponse.status}/${credentialsResponse.status}`);
		}
		const document = await specResponse.json();
		return {
			nodeTypes: await nodesResponse.json(),
			credentialTypes: await credentialsResponse.json(),
			version: document?.info?.version ?? 'unknown'
		};
	});

	const outputs = new Map();
	outputs.set(cataloguePath, renderCatalogue(nodeTypes, credentialTypes, mappings, version));
	outputs.set(credentialTypesPath, renderCredentialTypes(credentialTypes, version));

	if (!check) {
		for (const [path, content] of outputs) {
			await writeFile(path, content);
		}
		console.log(`node-catalogue: wrote ${outputs.size} pages (${nodeTypes.length} type-and-version pairs, ${nodeTypes.filter((definition) => definition.source === 'pack').length} from packs; ${credentialTypes.length} credential types)`);
		return;
	}
	let failed = false;
	for (const [path, content] of outputs) {
		let committed;
		try {
			committed = await readFile(path, 'utf8');
		} catch {
			console.error(`node-catalogue: ${path} is missing. Run \`node scripts/generate-node-catalogue.mjs\` and commit the result.`);
			failed = true;
			continue;
		}
		if (committed !== content) {
			console.error(`node-catalogue: ${path} is stale. Run \`node scripts/generate-node-catalogue.mjs\` and commit the result.`);
			failed = true;
		}
	}
	if (failed) throw new Error('generated node catalogue is stale');
	console.log(`node-catalogue: ${outputs.size} pages fresh (${nodeTypes.length} pairs, ${credentialTypes.length} credential types)`);
}

try {
	await main();
} catch (error) {
	console.error(error.message);
	process.exit(1);
}
