/**
 * The Next.js side of host.ts: one Orderly per server process, configured from
 * the environment, and the signed-in user read from a cookie.
 */
import 'server-only';
import { cookies } from 'next/headers';
import { notFound, redirect } from 'next/navigation';
import { createOrderly, HostError, type Orderly, type User } from './orderly/host';

export const SESSION_COOKIE = 'orderly_session';

let orderly: Orderly | undefined;

function env(name: string): string {
	const value = process.env[name];
	if (!value) throw new Error(`${name} is not set: run examples/setup.mjs, or copy .env.example to .env.local`);
	return value;
}

/** Built on first use, so `next build` never needs the keys. */
export function getOrderly(): Orderly {
	orderly ??= createOrderly({
		kilasflowUrl: env('KILASFLOW_URL'),
		publicUrl: process.env.KILASFLOW_PUBLIC_URL || env('KILASFLOW_URL'),
		appOrigin: env('APP_ORIGIN'),
		sessionSecret: env('SESSION_SECRET'),
		tenantKeys: { acme: process.env.ACME_API_KEY, birch: process.env.BIRCH_API_KEY }
	});
	return orderly;
}

export async function currentUser(): Promise<User | null> {
	const jar = await cookies();
	return getOrderly().currentUser(jar.get(SESSION_COOKIE)?.value);
}

/** The signed-in user, or a redirect to the sign-in page. */
export async function requireUser(): Promise<User> {
	const user = await currentUser();
	if (!user) redirect('/login');
	return user;
}

/** Runs a host call for a page: a refusal becomes the 404 page, as a missing page would. */
export async function forPage<T>(call: () => Promise<T>): Promise<T> {
	try {
		return await call();
	} catch (error) {
		if (error instanceof HostError) notFound();
		throw error;
	}
}
