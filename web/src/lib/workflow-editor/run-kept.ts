/**
 * The run a tab shows on a workflow's canvas, kept across a reload.
 *
 * A reload used to empty the canvas: every step said again that it had not run,
 * and the next step's picker and expressions had no data. Only the run's id is
 * kept, in this tab. Its data is read back from the run, so the browser holds
 * nothing that the server would refuse to show. The key holds who is signed in,
 * for the reason chatKeeper's does.
 */
export type RunKeeper = {
	read: () => string | null;
	write: (executionId: string) => void;
	forget: () => void;
};

export function runKeeper(workflowId: string, owner: string | null, storage: () => Storage = () => sessionStorage): RunKeeper | undefined {
	if (!workflowId || owner === null) return undefined;
	const key = `kilasflow.last-run.${owner}.${workflowId}`;
	// A storage that refuses only costs the reload its run.
	const attempt = <T>(use: (store: Storage) => T): T | null => {
		try {
			return use(storage());
		} catch {
			return null;
		}
	};
	return {
		read: () => attempt((store) => store.getItem(key)) || null,
		write: (executionId) => void attempt((store) => store.setItem(key, executionId)),
		forget: () => void attempt((store) => store.removeItem(key))
	};
}
