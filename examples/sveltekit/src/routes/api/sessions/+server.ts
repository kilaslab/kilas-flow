import { error, json } from '@sveltejs/kit';
import { HostError } from '#lib/orderly/host.ts';
import { orderly } from '#lib/server/orderly.ts';
import type { RequestHandler } from './$types';

/**
 * Mints a fresh session for the signed-in user, for a frame or list whose
 * token is about to expire. host.ts makes the same checks as on first mint.
 */
export const POST: RequestHandler = async ({ locals, request }) => {
	const user = locals.user;
	if (!user) error(401, 'Sign in first');
	const body = (await request.json().catch(() => null)) as { kind?: string; workflowId?: unknown } | null;
	const host = orderly();
	try {
		switch (body?.kind) {
			case 'workspace':
				return json(await host.workspaceSession(user));
			case 'orders':
				return json(await host.ordersSession(user));
			case 'workflow':
				if (typeof body.workflowId !== 'string') error(400, 'workflowId is required');
				return json(await host.editorSession(user, body.workflowId));
			default:
				error(400, 'kind must be workspace, orders or workflow');
		}
	} catch (failure) {
		if (failure instanceof HostError) error(failure.status, failure.message);
		throw failure;
	}
};
