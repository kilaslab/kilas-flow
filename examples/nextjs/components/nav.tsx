'use client';

import Link from 'next/link';
import { usePathname } from 'next/navigation';

const LINKS = [
	{ href: '/automations', label: 'Automations' },
	{ href: '/orders', label: 'Orders' },
	{ href: '/usage', label: 'Usage' }
];

export function Nav() {
	const pathname = usePathname();
	return (
		<nav className="nav">
			{LINKS.map((link) => (
				<Link key={link.href} href={link.href} aria-current={pathname.startsWith(link.href) ? 'page' : undefined}>
					{link.label}
				</Link>
			))}
		</nav>
	);
}
