import type { CSSProperties, ReactNode } from 'react';
import { Nav } from '@/components/nav';
import { getOrderly, requireUser } from '@/lib/server';
import { signOut } from '../actions';

/** Every signed-in page: the tenant's own name and accent, its user and the nav. */
export default async function AppLayout({ children }: { children: ReactNode }) {
	const user = await requireUser();
	const tenant = getOrderly().tenantOf(user);
	return (
		<div className="shell" style={{ '--accent': tenant.branding.accent } as CSSProperties}>
			<aside className="sidebar">
				<div className="brand">
					<span className="brand-mark" aria-hidden="true">
						{tenant.name[0]}
					</span>
					<span data-testid="tenant-name">{tenant.name}</span>
				</div>
				<Nav />
				<div className="who">
					<strong data-testid="user-name">{user.name}</strong>
					{user.role} · {user.email}
					<form action={signOut}>
						<button className="btn" type="submit" style={{ marginTop: 10 }}>
							Sign out
						</button>
					</form>
				</div>
			</aside>
			<main className="main">{children}</main>
		</div>
	);
}
