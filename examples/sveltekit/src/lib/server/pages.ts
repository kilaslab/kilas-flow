import { error } from '@sveltejs/kit';
import { HostError } from '#lib/orderly/host.ts';

/** Runs a host call for a page: a refusal becomes the 404 page, as a missing page would. */
export async function forPage<T>(call: () => Promise<T>): Promise<T> {
	try {
		return await call();
	} catch (failure) {
		if (failure instanceof HostError) error(404, 'Not found');
		throw failure;
	}
}
