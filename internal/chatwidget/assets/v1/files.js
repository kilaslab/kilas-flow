/**
 * Client-side checks on picked files. They save the visitor a round trip; the
 * trigger checks the same limits again, because a page's script is not a
 * boundary anyone has to respect.
 */
/** The entries of an accept list such as `image/*, .pdf`, lowercased. */
export function acceptEntries(accept) {
    return accept
        .split(',')
        .map((entry) => entry.trim().toLowerCase())
        .filter((entry) => entry !== '');
}
/**
 * Whether a file matches an accept list, with the semantics of `<input
 * accept>`: an extension matches the name, `type/*` matches the type's family,
 * anything else is an exact MIME type. An empty list, or `*` / `*\/*`, allows
 * everything.
 */
export function fileAllowed(file, accept) {
    const entries = acceptEntries(accept);
    if (entries.length === 0)
        return true;
    const type = file.type.toLowerCase();
    const name = file.name.toLowerCase();
    return entries.some((entry) => {
        if (entry === '*' || entry === '*/*')
            return true;
        if (entry.startsWith('.'))
            return name.endsWith(entry);
        if (entry.endsWith('/*'))
            return type.startsWith(entry.slice(0, -1));
        return type === entry;
    });
}
/** A size for people: `512 B`, `1.5 KB`, `12 MB`. */
export function formatBytes(bytes) {
    if (bytes < 1024)
        return `${bytes} B`;
    const units = ['KB', 'MB', 'GB'];
    let value = bytes / 1024;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit += 1;
    }
    const rounded = value < 10 ? Math.round(value * 10) / 10 : Math.round(value);
    return `${rounded} ${units[unit]}`;
}
