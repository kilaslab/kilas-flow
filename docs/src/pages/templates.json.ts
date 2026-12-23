// /templates.json: the whole library as a list, so a program can pick one
// without reading a page.
import { getCollection } from 'astro:content';
import type { APIContext } from 'astro';
import { to } from '../lib/links.mjs';
import { jsonPath } from '../lib/templates.mjs';

export async function GET({ site }: APIContext) {
	const pages = await getCollection('docs', ({ data }) => data.workflowTemplate !== undefined);
	const list = pages
		.sort((a, b) => a.id.localeCompare(b.id, 'en'))
		.map(({ id, data }) => ({
			title: data.title,
			description: data.description,
			category: data.workflowTemplate!.category,
			uses: data.workflowTemplate!.uses,
			page: new URL(to(`/${id}/`), site).href,
			json: new URL(to(jsonPath(id.replace('templates/', ''))), site).href,
		}));
	return new Response(`${JSON.stringify(list, null, 2)}\n`, { headers: { 'Content-Type': 'application/json' } });
}
