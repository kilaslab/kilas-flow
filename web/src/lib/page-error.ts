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
 * Asks until the server answers, then calls `back` once. Returns the function
 * that stops asking. The next question is only asked after the last one was
 * answered or failed, so a slow server is never asked twice at once.
 */
export function whenServerIsBack(back: () => void, { every = 2000, probe = () => serverAnswers() } = {}): () => void {
	let stopped = false;
	let timer: ReturnType<typeof setTimeout>;
	const ask = async () => {
		const answers = await probe();
		if (stopped) return;
		if (answers) back();
		else timer = setTimeout(ask, every);
	};
	timer = setTimeout(ask, every);
	return () => {
		stopped = true;
		clearTimeout(timer);
	};
}
