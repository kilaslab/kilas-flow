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
    let buffer = '';
    let finished = false;
    try {
        for (;;) {
            const { done, value } = await reader.read();
            if (done)
                break;
            buffer += decoder.decode(value, { stream: true });
            let newline = buffer.indexOf('\n');
            while (newline !== -1) {
                yield stripCarriageReturn(buffer.slice(0, newline));
                buffer = buffer.slice(newline + 1);
                newline = buffer.indexOf('\n');
            }
        }
        finished = true;
        // Flushes a character whose last bytes never arrived as U+FFFD rather
        // than dropping it silently.
        buffer += decoder.decode();
        if (buffer !== '')
            yield stripCarriageReturn(buffer);
    }
    finally {
        if (!finished)
            await reader.cancel().catch(() => undefined);
        reader.releaseLock();
    }
}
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
