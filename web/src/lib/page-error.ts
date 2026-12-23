/**
 * What the error page needs to know about a failed navigation.
 *
 * The app is one page that fetches the code of each section when it is first
 * opened. While the server restarts that fetch fails, and the browser reports
 * it as a TypeError worded its own way; nothing is wrong with the page that
 * was asked for, and it opens as soon as the server answers again.
 */

/** Chrome, Firefox and Safari, in that order. */
const MODULE_LOAD_FAILURES = [
	/failed to fetch dynamically imported module/i,
	/error loading dynamically imported module/i,
	/importing a module script failed/i,
	/unable to preload css/i
];

/** Whether a navigation failed because part of the app could not be fetched. */
export function isModuleLoadFailure(error: unknown): boolean {
	const text = error instanceof Error ? error.message : '';
	return MODULE_LOAD_FAILURES.some((pattern) => pattern.test(text));
}

/** The public probe: it needs no sign-in and touches no data. */
const HEALTH = '/api/v1/health';

/** Whether the server answers right now. Never rejects. */
export async function serverAnswers(fetcher: typeof fetch = fetch): Promise<boolean> {
	try {
		return (await fetcher(HEALTH, { cache: 'no-store' })).ok;
	} catch {
		return false;
	}
}

/**
 * Asks until the server answers, then calls `back` once, saying whether it had
 * failed to answer before. Returns the function
 * that stops asking. The next question is only asked after the last one was
 * answered or failed, so a slow server is never asked twice at once.
 */
export function whenServerIsBack(back: (wasAway: boolean) => void, { every = 2000, probe = () => serverAnswers() } = {}): () => void {
	let stopped = false;
	let wasAway = false;
	let timer: ReturnType<typeof setTimeout>;
	const ask = async () => {
		const answers = await probe();
		if (stopped) return;
		if (answers) back(wasAway);
		else {
			wasAway = true;
			timer = setTimeout(ask, every);
		}
	};
	timer = setTimeout(ask, every);
	return () => {
		stopped = true;
		clearTimeout(timer);
	};
}

const RELOADED = 'kilasflow.reloaded-for';

/**
 * Whether the error page may open this address again by itself although the
 * server has answered all along: once for each page that would not load.
 *
 * A healthy server can go on failing one file (two replicas on different
 * builds, an ad blocker, a stale proxy cache). The health check passes at once
 * then, and the page reloaded every two seconds for good. After the first try
 * it is left to the button. Without storage it is never done alone, since
 * nothing would stop the second one.
 */
export function mayReloadAlone(address: string, storage: () => Storage = () => sessionStorage): boolean {
	try {
		if (storage().getItem(RELOADED) === address) return false;
		storage().setItem(RELOADED, address);
		return true;
	} catch {
		return false;
	}
}

/** Forgets that try once a page has opened, so the next restart of the server is watched for again. */
export function pageOpened(storage: () => Storage = () => sessionStorage): void {
	try {
		storage().removeItem(RELOADED);
	} catch {
		// Nothing was remembered either.
	}
}
