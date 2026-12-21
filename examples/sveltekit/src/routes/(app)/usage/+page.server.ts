import { orderly } from '#lib/server/orderly.ts';
import type { PageServerLoad } from './$types';

/** What KilasFlow metered for this customer this month: the numbers a host bills on. */
export const load: PageServerLoad = async ({ locals }) => ({ usage: await orderly().usage(locals.user!) });
