import { fail } from '@sveltejs/kit';
import { HostError } from '#lib/orderly/host.ts';
import { orderly } from '#lib/server/orderly.ts';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ locals }) => {
	const user = locals.user!;
	const host = orderly();
	// Minted on the server for this user's folder; the page only ever holds this token.
	return { baseUrl: host.baseUrl, session: await host.workspaceSession(user), canEdit: user.role === 'admin' };
};

export const actions: Actions = {
	/** Publishes `order.created` for a test order and says what it started. */
	order: async ({ locals }) => {
		if (!locals.user) return fail(401, { message: 'Sign in first', error: true });
		try {
			const { orderId, started } = await orderly().simulateOrder(locals.user);
			const count = started.length === 1 ? '1 automation' : `${started.length} automations`;
			return { message: `Order ${orderId} placed. It started ${count}.`, error: false };
		} catch (failure) {
			if (failure instanceof HostError) return fail(failure.status, { message: failure.message, error: true });
			throw failure;
		}
	}
};
