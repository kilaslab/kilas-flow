// The template library: the workflows in examples/templates/, each with a page
// of its own under src/content/docs/templates/. astro.config.mjs fails the build
// when one is there without the other.
const files = import.meta.glob('../../../examples/templates/*.json', { eager: true, import: 'default' });

/** The workflow documents by slug. */
export const workflows = Object.fromEntries(Object.entries(files).map(([path, workflow]) => [path.replace(/^.*\/(.*)\.json$/, '$1'), workflow]));

/** What a server takes: the file as it is in the repository. */
export const asJSON = (slug) => `${JSON.stringify(workflows[slug], null, 2)}\n`;

export const jsonPath = (slug) => `/templates/${slug}.json`;

// Each node type has a generated page in the reference, which names the type.
const pages = import.meta.glob('../content/docs/reference/nodes/*.md', { eager: true, query: '?raw', import: 'default' });
const nodePages = Object.fromEntries(
	Object.entries(pages).map(([path, text]) => [
		text.match(/^\| Type \| `(.+?)`/m)[1],
		{ title: JSON.parse(text.match(/^title: (.*)$/m)[1]), path: path.replace(/^.*\/(.*)\.md$/, '/reference/nodes/$1/') },
	]),
);

/** The reference pages of the nodes in a workflow, in the order they first appear, without its notes. */
export const nodesIn = (workflow) =>
	[...new Set(workflow.nodes.map((node) => node.type))].filter((type) => type !== 'kilasflow.stickyNote').map((type) => {
		if (!nodePages[type]) throw new Error(`${type} has no page in reference/nodes/.`);
		return nodePages[type];
	});
