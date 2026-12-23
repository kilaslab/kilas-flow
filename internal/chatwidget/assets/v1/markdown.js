/**
 * The markdown subset a chat reply is rendered with.
 *
 * This mirrors web/src/lib/workflow-editor/chat-markdown.ts, the editor's own
 * chat panel parser, so a reply reads the same on the canvas and on a host
 * page; keep the two in step (their tests are the same cases). The only
 * differences are the index accesses this package's stricter compiler
 * settings (`noUncheckedIndexedAccess`) ask to be spelled out, and that
 * SAFE_HREF is exported so the renderer can check each href once more.
 *
 * Models answer in markdown whether or not anyone asked them to, and a reply
 * shown as raw text reads as `**7,006,652**` with every list collapsed into one
 * line. The parser returns a small tree that markdown-dom.ts turns into DOM
 * nodes — never an HTML string — so a reply can never inject markup, whatever
 * the model or a tool put in it.
 *
 * It is deliberately forgiving: a streamed reply is parsed on every chunk, so an
 * unterminated fence or emphasis must still produce something sensible rather
 * than flicker between shapes.
 */
const FENCE = /^\s*```\s*([\w+-]*)\s*$/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const QUOTE = /^>\s?(.*)$/;
const BULLET = /^\s*[-*+]\s+(.*)$/;
const ORDERED = /^\s*(\d{1,9})[.)]\s+(.*)$/;
const RULE = /^\s*([-*_])(?:[ \t]*\1){2,}\s*$/;
/**
 * The widest table drawn, and how many cells the tables of one reply may have
 * together. Every row is as wide as the head, so a wide head over lines of a
 * single `|` makes far more cells than characters: 24 KB of it froze the tab.
 * What is over either limit stays the text it is.
 */
const MAX_TABLE_COLUMNS = 50;
const MAX_TABLE_CELLS = 5000;
const CONTINUATION = /^\s{2,}\S/;
export const SAFE_HREF = /^(https?:\/\/|mailto:)/i;
export function parseChatMarkdown(source) {
    const lines = source.replace(/\r\n?/g, '\n').split('\n');
    const blocks = [];
    let paragraph = [];
    let quote = [];
    let list = null;
    let cells = MAX_TABLE_CELLS;
    const flushParagraph = () => {
        if (paragraph.length > 0)
            blocks.push({ kind: 'paragraph', inline: inlineLines(paragraph) });
        paragraph = [];
    };
    const flushQuote = () => {
        if (quote.length > 0)
            blocks.push({ kind: 'quote', inline: inlineLines(quote) });
        quote = [];
    };
    const flushList = () => {
        if (list) {
            blocks.push({ kind: 'list', ordered: list.ordered, start: list.start, items: list.items.map(inlineLines) });
        }
        list = null;
    };
    const flushAll = () => {
        flushParagraph();
        flushQuote();
        flushList();
    };
    for (let index = 0; index < lines.length; index += 1) {
        const line = lines[index];
        const fence = FENCE.exec(line);
        if (fence) {
            flushAll();
            const body = [];
            index += 1;
            while (index < lines.length && !FENCE.test(lines[index])) {
                body.push(lines[index]);
                index += 1;
            }
            blocks.push({ kind: 'code', lang: fence[1] ?? '', text: body.join('\n') });
            continue;
        }
        if (line.trim() === '') {
            flushAll();
            continue;
        }
        const heading = HEADING.exec(line);
        if (heading) {
            flushAll();
            const level = Math.min(heading[1].length, 3);
            blocks.push({ kind: 'heading', level, inline: parseInline(heading[2].trim()) });
            continue;
        }
        if (RULE.test(line)) {
            flushAll();
            blocks.push({ kind: 'rule' });
            continue;
        }
        const table = readTable(lines, index, cells);
        if (table) {
            flushAll();
            blocks.push(table.block);
            index = table.last;
            cells -= table.block.head.length * (table.block.rows.length + 1);
            continue;
        }
        const quoted = QUOTE.exec(line);
        if (quoted) {
            flushParagraph();
            flushList();
            quote.push(quoted[1]);
            continue;
        }
        const ordered = ORDERED.exec(line);
        const bullet = ordered ? null : BULLET.exec(line);
        if (ordered || bullet) {
            flushParagraph();
            flushQuote();
            const isOrdered = Boolean(ordered);
            const text = ordered ? ordered[2] : bullet[1];
            if (!list || list.ordered !== isOrdered) {
                flushList();
                list = { ordered: isOrdered, start: ordered ? Number(ordered[1]) : 1, items: [] };
            }
            list.items.push([text]);
            continue;
        }
        if (list && CONTINUATION.test(line)) {
            list.items[list.items.length - 1].push(line.trim());
            continue;
        }
        flushList();
        flushQuote();
        paragraph.push(line);
    }
    flushAll();
    return blocks;
}
/**
 * The table whose head is the line at `index`, or null: a row of cells, a line
 * of dashes under it with as many cells, then the rows, up to the first line
 * without a `|`.
 *
 * While a reply streams in, the line of dashes is not there yet or not whole.
 * A row in pipes at the very end of the text is taken as a head already, so
 * the start of a table does not show as text for a moment.
 *
 * `room` is how many cells the reply may still have.
 */
function readTable(lines, index, room) {
    const line = lines[index];
    if (!line.includes('|'))
        return null;
    const head = tableCells(line);
    if (head.length > Math.min(MAX_TABLE_COLUMNS, room))
        return null;
    const most = Math.floor(room / head.length) - 1;
    const next = lines[index + 1];
    const under = next === undefined ? [] : tableCells(next);
    const whole = next !== undefined && next.includes('-') && under.length === head.length && under.every((cell) => /^:?-+:?$/.test(cell));
    const arriving = index + 2 >= lines.length && head.length > 1 && /^\s*\|/.test(line) && /\|\s*$/.test(line) && (next === undefined || /^[\s|:-]*$/.test(next));
    if (!whole && !arriving)
        return null;
    const align = head.map((_, column) => {
        const dashes = whole ? (under[column] ?? '') : '';
        if (!dashes.endsWith(':'))
            return 'start';
        return dashes.startsWith(':') ? 'center' : 'end';
    });
    const rows = [];
    let last = Math.min(index + 1, lines.length - 1);
    while (whole && rows.length < most && last + 1 < lines.length && lines[last + 1].includes('|')) {
        last += 1;
        const cells = tableCells(lines[last]);
        rows.push(head.map((_, column) => parseInline(cells[column] ?? '')));
    }
    return { block: { kind: 'table', align, head: head.map((cell) => parseInline(cell)), rows }, last };
}
/** A row's cells: split at `|`, except an escaped one, without the outer pair. */
function tableCells(line) {
    const cells = [];
    const row = line.trim();
    let from = row.startsWith('|') ? 1 : 0;
    for (let at = from; at < row.length; at += 1) {
        if (row.charAt(at) === '\\') {
            at += 1;
            continue;
        }
        if (row.charAt(at) !== '|')
            continue;
        cells.push(row.slice(from, at));
        from = at + 1;
    }
    if (from < row.length || cells.length === 0)
        cells.push(row.slice(from));
    return cells.map((cell) => cell.trim().replaceAll('\\|', '|'));
}
/** Inline content for consecutive lines, joined by explicit breaks. */
function inlineLines(lines) {
    const out = [];
    lines.forEach((line, index) => {
        if (index > 0)
            out.push({ kind: 'break' });
        out.push(...parseInline(line.trim()));
    });
    return out;
}
/**
 * Inline spans, left to right. An opening marker without a closing one is kept
 * as the literal text it is — `2 * 3`, or a half-streamed `**bold`.
 *
 * Every scan is bounded so that a reply stays linear in its length, however it
 * is built: a streamed reply is parsed again on every chunk, and a model (or a
 * tool's output it repeats) can produce thousands of unclosed `[` in a row.
 *
 * `linked` is set for the label of a link, inside which an address stays text:
 * a link does not hold another.
 */
export function parseInline(text, linked = false) {
    const out = [];
    let index = 0;
    // Plain text runs from `textStart` to `index`, and is cut out of `text` in one
    // slice when a span starts or the text ends. Gluing it on a character at
    // a time would build one string per character, all live until the run
    // ends, which the garbage collector copies over and over on a long run.
    let textStart = 0;
    const pushText = () => {
        if (index > textStart)
            out.push({ kind: 'text', text: text.slice(textStart, index) });
    };
    const hrefEnd = hrefEndFinder(text);
    while (index < text.length) {
        const char = text.charAt(index);
        if (char === '`') {
            const end = text.indexOf('`', index + 1);
            if (end > index + 1) {
                pushText();
                out.push({ kind: 'code', text: text.slice(index + 1, end) });
                index = end + 1;
                textStart = index;
                continue;
            }
        }
        const strongMarker = text.startsWith('**', index) ? '**' : text.startsWith('__', index) ? '__' : null;
        if (strongMarker) {
            const end = text.indexOf(strongMarker, index + 2);
            if (end > index + 2) {
                pushText();
                out.push({ kind: 'strong', children: parseInline(text.slice(index + 2, end), linked) });
                index = end + 2;
                textStart = index;
                continue;
            }
        }
        if (char === '~' && text.charAt(index + 1) === '~') {
            const end = text.indexOf('~~', index + 2);
            if (end > index + 2) {
                pushText();
                out.push({ kind: 'strike', children: parseInline(text.slice(index + 2, end), linked) });
                index = end + 2;
                textStart = index;
                continue;
            }
        }
        if (!linked && (char === 'h' || char === 'H') && !/\w/.test(index > 0 ? text.charAt(index - 1) : ' ')) {
            const end = addressEnd(text, index);
            if (end > index) {
                pushText();
                const href = text.slice(index, end);
                out.push({ kind: 'link', href, children: [{ kind: 'text', text: href }] });
                index = end;
                textStart = index;
                continue;
            }
        }
        const next = text.charAt(index + 1);
        if ((char === '*' || char === '_') && next !== '' && next !== ' ' && next !== char) {
            const end = text.indexOf(char, index + 1);
            const previous = index > 0 ? text.charAt(index - 1) : ' ';
            // `_` inside a word (snake_case) is not emphasis.
            const wordBoundary = char === '*' || /[\s(]/.test(previous);
            if (end > index + 1 && text.charAt(end - 1) !== ' ' && wordBoundary) {
                pushText();
                out.push({ kind: 'em', children: parseInline(text.slice(index + 1, end), linked) });
                index = end + 1;
                textStart = index;
                continue;
            }
        }
        if (char === '[' && !linked) {
            const link = matchLink(text, index, hrefEnd);
            if (link && SAFE_HREF.test(link.href)) {
                pushText();
                out.push({ kind: 'link', href: link.href, children: parseInline(link.label, true) });
                index = link.end;
                textStart = index;
                continue;
            }
            if (link) {
                // An unsafe link stays in the text as written.
                index = link.end;
                continue;
            }
        }
        index += 1;
    }
    pushText();
    return out;
}
/**
 * Where a web address written out in the text ends, or `start` when there is
 * none there. The full stop, comma or bracket after an address belongs to the
 * sentence, except a `)` that closes one inside the address.
 */
function addressEnd(text, start) {
    const scheme = /^https?:\/\//i.exec(text.slice(start, start + 8));
    if (!scheme)
        return start;
    const first = start + scheme[0].length;
    let end = first;
    let open = 0;
    while (end < text.length && !/[\s<>"`|]/.test(text.charAt(end))) {
        if (text.charAt(end) === '(')
            open += 1;
        else if (text.charAt(end) === ')')
            open -= 1;
        end += 1;
    }
    while (end > first && (/[.,;:!?'*_~\]}]/.test(text.charAt(end - 1)) || (text.charAt(end - 1) === ')' && open < 0))) {
        if (text.charAt(end - 1) === ')')
            open += 1;
        end -= 1;
    }
    return end > first ? end : start;
}
/**
 * `[label](href)` at `start`, or null. The label holds no `[` or `]` and the
 * href no `)` or whitespace. Read by hand rather than with a regex, because a
 * regex tried at every `[` rescans the rest of the text each time: 50 000 `[`
 * with no `]` took seconds. Here a label scan stops at the next bracket, so no
 * two label scans cover the same text, and the href's end comes from
 * `hrefEnd`, which never scans the same text twice either.
 */
function matchLink(text, start, hrefEnd) {
    let close = start + 1;
    while (close < text.length && text.charAt(close) !== ']' && text.charAt(close) !== '[')
        close += 1;
    if (close === start + 1 || text.charAt(close) !== ']' || text.charAt(close + 1) !== '(')
        return null;
    const hrefStart = close + 2;
    const end = hrefEnd(hrefStart);
    if (end === hrefStart || text.charAt(end) !== ')')
        return null;
    return { end: end + 1, label: text.slice(start + 1, close), href: text.slice(hrefStart, end) };
}
/**
 * The index of the first `)` or whitespace at or after a position (or the
 * text's length). The last answer is remembered with the span it covers, and
 * links are tried left to right, so `[a](b[a](b[a](b…` — every href running to
 * the end of the text — is scanned once in all rather than once per `[`.
 */
function hrefEndFinder(text) {
    let scannedFrom = 0;
    let found = -1;
    return (from) => {
        if (from >= scannedFrom && from <= found)
            return found;
        let at = from;
        while (at < text.length && text.charAt(at) !== ')' && !/\s/.test(text.charAt(at)))
            at += 1;
        scannedFrom = from;
        found = at;
        return at;
    };
}
