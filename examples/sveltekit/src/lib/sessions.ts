/**
 * The browser asks its own backend for a fresh embed session. The backend
 * checks the signed-in user again before it mints (src/routes/api/sessions).
 */
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';

export type SessionRequest = { kind: 'workspace' } | { kind: 'orders' } | { kind: 'workflow'; workflowId: string };

export async function refresh(request: SessionRequest): Promise<EmbedSessionHandle> {
	const response = await fetch('/api/sessions', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(request)
	});
	if (!response.ok) throw new Error(`could not refresh the KilasFlow session (${response.status})`);
	return response.json();
}
