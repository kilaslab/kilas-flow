import { orderly } from '#lib/server/orderly.ts';
import { forPage } from '#lib/server/pages.ts';
import type { PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ locals, params }) => {
	const user = locals.user!;
	const host = orderly();
	// A 404 for an automation outside this user's folder or tenant: the
	// session is minted only after the host's own check.
	const [name, session] = await forPage(() => Promise.all([host.automationName(user, params.id), host.editorSession(user, params.id)]));
	return { id: params.id, name, session, baseUrl: host.baseUrl };
};
