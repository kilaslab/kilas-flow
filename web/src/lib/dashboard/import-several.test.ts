import { describe, expect, it } from 'vitest';

import { archivedCount, credentialChoices, credentialKey, holdsSeveral, importFile } from './import-several';

const workflow = { name: 'A', nodes: [], connections: {} };

describe('holdsSeveral', () => {
	it('knows every list of workflows that n8n writes', () => {
		expect(holdsSeveral([workflow, workflow])).toBe(true);
		expect(holdsSeveral({ data: [workflow], nextCursor: null })).toBe(true);
		expect(holdsSeveral({ workflows: [workflow] })).toBe(true);
		expect(holdsSeveral([])).toBe(true);
	});

	it('leaves a single workflow to the dialog for one', () => {
		expect(holdsSeveral(workflow)).toBe(false);
		expect(holdsSeveral([workflow])).toBe(false);
		expect(holdsSeveral({ ...workflow, data: [] })).toBe(false);
		expect(holdsSeveral({ name: 'Template', workflow })).toBe(false);
		expect(holdsSeveral(null)).toBe(false);
		expect(holdsSeveral('text')).toBe(false);
	});
});

describe('importFile', () => {
	it('sends JSON as it is and anything else as its text', () => {
		expect(importFile('a.json', '\uFEFF{"name":"A"}')).toEqual({ name: 'a.json', content: { name: 'A' } });
		expect(importFile(undefined, '{"name":')).toEqual({ content: '{"name":' });
	});
});

describe('credentialChoices', () => {
	it('sends what was picked for the credentials of the report', () => {
		const bot = { type: 'telegramApi', name: 'Shop bot' };
		const mail = { type: 'smtp', name: 'Mail' };
		const gone = { type: 'smtp', name: 'Gone' };
		expect(credentialChoices([bot, mail], { [credentialKey(bot)]: 'cred_1', [credentialKey(mail)]: '', [credentialKey(gone)]: 'cred_2' })).toEqual([
			{ ...bot, credentialId: 'cred_1' }
		]);
	});
});

describe('archivedCount', () => {
	it('counts only what was skipped for being archived', () => {
		const one = { activeInN8n: false, blocking: 0, dropped: 0, lossy: 0, name: 'A', nameTaken: false, issues: [], webhooks: [] };
		expect(
			archivedCount({
				workflows: [
					{ ...one, archived: true, status: 'skipped' },
					{ ...one, archived: true, status: 'ready' },
					{ ...one, archived: false, status: 'skipped' }
				]
			})
		).toBe(1);
		expect(archivedCount(null)).toBe(0);
	});
});
