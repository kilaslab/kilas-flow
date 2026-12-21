import type { Metadata } from 'next';
import type { ReactNode } from 'react';
import '@/lib/orderly/orderly.css';

export const metadata: Metadata = {
	title: 'Orderly · KilasFlow embed example',
	description: 'A pretend SaaS that embeds the KilasFlow workflow editor for its customers.'
};

export default function RootLayout({ children }: { children: ReactNode }) {
	return (
		<html lang="en">
			<body>{children}</body>
		</html>
	);
}
