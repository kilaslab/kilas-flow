import { error, redirect } from '@sveltejs/kit';
import { HostError, SESSION_TTL_SECONDS, TENANTS, USERS } from '#lib/orderly/host.ts';
import { orderly, SESSION_COOKIE } from '#lib/server/orderly.ts';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = () => ({
	users: USERS.map((user) => ({ ...user, tenantName: TENANTS[user.tenant].name }))
});

/** Pick a user. A real host has its own sign-in; KilasFlow never sees it. */
export const actions: Actions = {
	default: async ({ request, cookies, url }) => {
		const form = await request.formData();
		let value: string;
		try {
			value = orderly().signIn(String(form.get('user') ?? ''));
		} catch (failure) {
			if (failure instanceof HostError) error(failure.status, failure.message);
			throw failure;
		}
		cookies.set(SESSION_COOKIE, value, {
			httpOnly: true,
			sameSite: 'lax',
			secure: url.protocol === 'https:',
			path: '/',
			maxAge: SESSION_TTL_SECONDS
		});
		redirect(303, '/automations');
	}
};
