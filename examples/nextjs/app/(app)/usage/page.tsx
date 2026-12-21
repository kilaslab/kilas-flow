import { getOrderly, requireUser } from '@/lib/server';

/** What KilasFlow metered for this customer this month: the numbers a host bills on. */
export default async function UsagePage() {
	const user = await requireUser();
	const usage = await getOrderly().usage(user);
	const stats = [
		{ label: 'Runs', value: usage.executions, id: 'usage-executions' },
		{ label: 'Succeeded', value: usage.succeeded, id: 'usage-succeeded' },
		{ label: 'Failed', value: usage.failed, id: 'usage-failed' },
		{ label: 'Node runs', value: usage.nodeRuns, id: 'usage-node-runs' },
		{ label: 'Run time', value: `${(usage.durationMs / 1000).toFixed(1)} s`, id: 'usage-duration' }
	];
	return (
		<>
			<header className="page-head">
				<div>
					<h1>Usage</h1>
					<p>
						{usage.from} to {usage.to}, counted by KilasFlow for your workspace only.
					</p>
				</div>
			</header>
			<section className="stats">
				{stats.map((stat) => (
					<div key={stat.id} className="card stat">
						<span>{stat.label}</span>
						<strong data-testid={stat.id}>{stat.value}</strong>
					</div>
				))}
			</section>
		</>
	);
}
