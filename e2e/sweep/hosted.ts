import { mkdirSync } from 'node:fs';
import { dirname, join } from 'node:path';

import type { Page } from '@playwright/test';

import { freePort, startServer, type E2EServer } from '../helpers/server';
import { OUT } from './lib';

export type Doc = Record<string, unknown>;

export async function api(base: string, method: string, path: string, body?: unknown): Promise<any> {
	const r = await fetch(`${base}/api/v1${path}`, { method, headers: { 'content-type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) });
	const text = await r.text();
	if (!r.ok) throw new Error(`${method} ${path} ${r.status} ${text.slice(0, 500)}`);
	return text ? JSON.parse(text) : null;
}

export const node = (id: string, name: string, type: string, x: number, parameters: Doc = {}, extra: Doc = {}) => ({ id, name, type, typeVersion: 1, position: { x, y: 0 }, parameters, ...extra });
export const link = (id: string, a: string, b: string) => ({ id, kind: 'main', source: { nodeId: a, port: 'main' }, target: { nodeId: b, port: 'main' } });
export const doc = (name: string, nodes: unknown[], connections: unknown[] = []) => ({ schemaVersion: 1, name, nodes, connections, settings: {} });

const options = (...list: string[]) => ({ values: list.map((option) => ({ option })) });
export const FIELDS = [
	{ fieldLabel: 'Full name', fieldType: 'text', requiredField: true, placeholder: 'Ayu Lestari' },
	{ fieldLabel: 'Email', fieldType: 'email', requiredField: true, placeholder: 'ayu@example.com' },
	{ fieldLabel: 'Password', fieldType: 'password' },
	{ fieldLabel: 'Budget in million rupiah', fieldType: 'number', placeholder: '2.5' },
	{ fieldLabel: 'Start date', fieldType: 'date' },
	{ fieldLabel: 'Tell us what you need', fieldType: 'textarea', placeholder: 'A few sentences are enough' },
	{ fieldLabel: 'City', fieldType: 'dropdown', requiredField: true, fieldOptions: options('Jakarta', 'Bandung', 'Yogyakarta') },
	{ fieldLabel: 'Services', fieldType: 'dropdown', multiselect: true, fieldOptions: options('Design', 'Development', 'Support', 'Training') },
	{ fieldLabel: 'Days that suit you', fieldType: 'checkbox', requiredField: true, fieldOptions: options('Monday', 'Wednesday', 'Friday') },
	{ fieldLabel: 'Contact me by', fieldType: 'radio', requiredField: true, fieldOptions: options('Email', 'WhatsApp') },
	{ fieldLabel: 'Attachment', fieldType: 'file' },
	{ fieldType: 'html', html: '<p>We only use this to <b>answer you</b>.</p><p>Read the terms first.</p>' }
];

export async function publish(base: string, document: Doc, nodeId: string): Promise<{ id: string; url: string }> {
	const made = await api(base, 'POST', '/workflows', document);
	const hooks = (await api(base, 'GET', `/workflows/${made.id}/webhooks`)) as { nodeId: string; url: string }[];
	await api(base, 'POST', `/workflows/${made.id}/activate`, {});
	return { id: made.id, url: base + hooks.find((h) => h.nodeId === nodeId)!.url };
}

export const form = (name: string, parameters: Doc, more: unknown[] = [], links: unknown[] = []) =>
	doc(name, [node('form', 'Form', 'kilasflow.formTrigger', 0, { path: 'f', formTitle: name, ...parameters }), ...more], links);

export const runs = async (base: string, id: string) => (await api(base, 'GET', `/executions?workflowId=${id}&limit=100`)).items as { id: string; status: string }[];

/** A server that knows its public address, which a message's approval links need. */
export async function publicServer(options: { stubEndpoint: string; allowedOrigin: string }): Promise<E2EServer> {
	return startServer({
		...options,
		pickPort: async () => {
			const port = await freePort();
			process.env.KILASFLOW_SERVER_PUBLIC_URL = `http://127.0.0.1:${port}`;
			return port;
		}
	}).finally(() => delete process.env.KILASFLOW_SERVER_PUBLIC_URL);
}

export async function waiting(base: string, id: string): Promise<any> {
	const run = await api(base, 'POST', `/workflows/${id}/run`, {});
	for (let i = 0; i < 60; i += 1) {
		const e = await api(base, 'GET', `/executions/${run.id}`);
		if (e.status === 'waiting') return e;
		if (['failed', 'succeeded'].includes(e.status)) throw new Error(JSON.stringify(e.error ?? e.status));
		await new Promise((r) => setTimeout(r, 100));
	}
	throw new Error('never waited');
}

export async function text(page: Page): Promise<string> {
	return (await page.locator('body').innerText().catch(() => '')).slice(0, 2000);
}

export function outFile(name: string): string {
	const path = join(OUT, name);
	mkdirSync(dirname(path), { recursive: true });
	return path;
}
