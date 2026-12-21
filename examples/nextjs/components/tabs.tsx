import Link from 'next/link';

/** Editor and Runs for one automation. */
export function AutomationTabs({ id, current }: { id: string; current: 'editor' | 'runs' }) {
	const base = `/automations/${encodeURIComponent(id)}`;
	return (
		<nav className="tabs">
			<Link href={base} aria-current={current === 'editor' ? 'page' : undefined}>
				Editor
			</Link>
			<Link href={`${base}/runs`} aria-current={current === 'runs' ? 'page' : undefined} data-testid="runs-tab">
				Runs
			</Link>
		</nav>
	);
}
