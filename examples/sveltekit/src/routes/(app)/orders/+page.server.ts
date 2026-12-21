import { orderly } from '#lib/server/orderly.ts';
import type { PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ locals }) => {
	const host = orderly();
	// A datastore session: this one table, read-only for a viewer.
	return { baseUrl: host.baseUrl, session: await host.ordersSession(locals.user!) };
};
