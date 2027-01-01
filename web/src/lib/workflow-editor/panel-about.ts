/** How long a node's description may be before the panel folds it. */
const ABOUT_LENGTH = 240;

/** A node's description as the panel shows it: whole, or its first sentence and the rest behind it. */
export function splitAbout(text: string): { lead: string; rest: string } {
	const whole = text.trim();
	if (whole.length <= ABOUT_LENGTH) return { lead: whole, rest: '' };
	const end = whole.search(/[.!?]\s/);
	return end < 0 ? { lead: whole, rest: '' } : { lead: whole.slice(0, end + 1), rest: whole.slice(end + 1).trim() };
}
