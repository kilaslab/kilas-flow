import { redirect } from '@sveltejs/kit';
import { orderly } from '#lib/server/orderly.ts';
import type { LayoutServerLoad } from './$types';

/** Every signed-in page: the user and their tenant's name, accent and language. */
export const load: LayoutServerLoad = ({ locals }) => {
	if (!locals.user) redirect(307, '/login');
	const tenant = orderly().tenantOf(locals.user);
	return { user: locals.user, tenant: { name: tenant.name, accent: tenant.branding.accent ?? '', locale: tenant.locale } };
};
