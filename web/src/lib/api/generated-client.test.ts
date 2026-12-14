import { readFile } from 'node:fs/promises';

import { describe, expect, it } from 'vitest';

import { getListExecutionsUrl } from './generated/executions/executions';
import { getListWorkflowsUrl } from './generated/workflows/workflows';

describe('generated API client', () => {
	it('uses the shared ApiError type as its default TanStack Query error', async () => {
		const client = await readFile(new URL('./generated/system/system.ts', import.meta.url), 'utf8');

		expect(client).toContain("import { apiFetch } from '../../http';");
		expect(client).toContain("import type { ErrorType } from '../../http';");
		expect(client).toContain('TError = ErrorType<ErrorModel>');
	});

	it('repeats the metadata filter once per pair, as the server reads it', () => {
		const url = new URL(
			getListWorkflowsUrl({ metadata: ['team=growth', 'region=eu=west'], tag: 'billing' }),
			'http://kilasflow.test'
		);

		expect(url.searchParams.getAll('metadata')).toEqual(['team=growth', 'region=eu=west']);
		expect(url.searchParams.getAll('tag')).toEqual(['billing']);
	});

	it('keeps a non-exploded array parameter as one comma-joined value', () => {
		const url = new URL(
			getListExecutionsUrl({ status: ['failed', 'cancelled'] }),
			'http://kilasflow.test'
		);

		expect(url.searchParams.getAll('status')).toEqual(['failed,cancelled']);
	});
});
