/**
 * Newline-delimited JSON over a fetch response body.
 *
 * A network read ends wherever the transport cut it, which is rarely at a line
 * break and not always between the bytes of one character: a line can arrive
 * in two reads, and so can the two halves of an "é". The decoder is therefore
 * run in streaming mode and lines are only cut at a newline it has produced.
 */
/**
 * The lines of a byte stream, without their line terminators (`\n` or
 * `\r\n`). A last line with no newline after it is still yielded.
 *
 * Stopping early — a `break` in the consumer's loop, or an abort that makes a
 * read reject — cancels the stream, so the connection behind it is released
 * rather than left reading into a buffer nobody drains.
 */
export async function* readLines(stream) {
    const reader = stream.getReader();
    const decoder = new TextDecoder();
    // The line in progress, as the pieces it arrived in: each read is searched
    // for newlines once, and never again with the reads before it.
    let pieces = [];
    let length = 0;
    // Inside a line that went over MAX_LINE_LENGTH: dropped up to its newline.
    let skipping = false;
    let finished = false;
    const take = (text) => {
        if (skipping || text === '')
            return;
        if (length + text.length > MAX_LINE_LENGTH) {
            pieces = [];
            length = 0;
            skipping = true;
            return;
        }
        pieces.push(text);
        length += text.length;
    };
    /** Ends the line in progress; its text, or null for a dropped one. */
    const end = () => {
        const line = skipping ? null : stripCarriageReturn(pieces.join(''));
        pieces = [];
        length = 0;
        skipping = false;
        return line;
    };
    try {
        for (;;) {
            const { done, value } = await reader.read();
            if (done)
                break;
            const text = decoder.decode(value, { stream: true });
            let start = 0;
            let newline = text.indexOf('\n');
            while (newline !== -1) {
                take(text.slice(start, newline));
                const line = end();
                if (line !== null)
                    yield line;
                start = newline + 1;
                newline = text.indexOf('\n', start);
            }
            take(text.slice(start));
        }
        finished = true;
        // Flushes a character whose last bytes never arrived as U+FFFD rather
        // than dropping it silently.
        take(decoder.decode());
        if (length > 0) {
            const line = end();
            if (line !== null)
                yield line;
        }
    }
    finally {
        if (!finished)
            await reader.cancel().catch(() => undefined);
        reader.releaseLock();
    }
}
/**
 * The longest line read, in UTF-16 code units (4 Mi, so at least 4 MiB of
 * bytes). A longer one is no chunk a chat sends: it is skipped whole rather
 * than buffered without end, so a misbehaving server cannot grow the page's
 * memory one unterminated line at a time.
 */
export const MAX_LINE_LENGTH = 4 * 1024 * 1024;
function stripCarriageReturn(line) {
    return line.endsWith('\r') ? line.slice(0, -1) : line;
}
/**
 * Parses one line. Blank lines are keep-alives and a line that is not JSON is
 * noise from a proxy or a misbehaving server; both come back as `undefined`
 * and are skipped, because one bad line must not end an otherwise good reply.
 */
export function parseLine(line) {
    if (line.trim() === '')
        return undefined;
    try {
        return JSON.parse(line);
    }
    catch {
        return undefined;
    }
}
/**
 * Every JSON value of a newline-delimited JSON stream, in order. Blank lines
 * and lines that are not valid JSON are skipped.
 *
 * ```ts
 * const response = await fetch(url, { method: 'POST', body });
 * for await (const chunk of readNdjsonStream(response.body!)) console.log(chunk);
 * ```
 */
export async function* readNdjsonStream(stream) {
    for await (const line of readLines(stream)) {
        const value = parseLine(line);
        if (value !== undefined)
            yield value;
    }
}
