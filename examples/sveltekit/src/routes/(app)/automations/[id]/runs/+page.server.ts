import { orderly } from '#lib/server/orderly.ts';
import { forPage } from '#lib/server/pages.ts';
import type { PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ locals, params }) => {
	const user = locals.user!;
	const host = orderly();
	// One workflow session opens both the editor and its run history, after
	// the same check.
	const [name, session] = await forPage(() => Promise.all([host.automationName(user, params.id), host.editorSession(user, params.id)]));
	return { id: params.id, name, session, baseUrl: host.baseUrl };
};
