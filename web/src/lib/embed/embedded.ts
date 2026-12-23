import { getContext, setContext } from 'svelte';

const KEY = Symbol('embedded');

/** Marks everything below as framed in a host's page. The embed shell calls it. */
export function markEmbedded(): void {
	setContext(KEY, true);
}

/**
 * Whether this component is framed in a host's page, where the reader is the
 * host's customer: ids and type names, which help whoever runs the server,
 * are folded away or left out there.
 */
export function isEmbedded(): boolean {
	return getContext<boolean | undefined>(KEY) === true;
}
