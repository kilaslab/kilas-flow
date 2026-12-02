/**
 * How many cron fields an expression has once its zone prefix is set aside.
 *
 * The server's parser (internal/scheduler) takes five fields, or six with
 * seconds first, after an optional `TZ=Area/City ` or `CRON_TZ=` prefix, and
 * this counts them the way its FieldCount does. The schedule form uses it to
 * refuse the one mistake a person makes most — a sentence, or a field too few —
 * before the request, in their language. Everything else about an expression
 * (a range past its maximum, an unknown zone) is left to the parser, which is
 * the only thing that knows.
 */
export function cronFieldCount(expression: string): number {
	let rest = expression.trim();
	if (rest.startsWith('TZ=') || rest.startsWith('CRON_TZ=')) {
		const space = rest.search(/\s/);
		rest = space < 0 ? '' : rest.slice(space).trim();
	}
	return rest === '' ? 0 : rest.split(/\s+/).length;
}
