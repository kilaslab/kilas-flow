/**
 * Turns the parsed markdown tree into DOM nodes.
 *
 * Every piece of reply text reaches the page through `textContent` or a text
 * node, and the one attribute built from it — a link's `href` — is set only
 * for an http(s) or mailto target. Nothing here assigns `innerHTML`, so a
 * reply that contains markup shows that markup as text.
 */
import { parseChatMarkdown, SAFE_HREF } from './markdown.js';
/** The rendered form of a reply's markdown. */
export function renderMarkdown(doc, source) {
    const fragment = doc.createDocumentFragment();
    const blocks = parseChatMarkdown(source);
    // A reply that opens with "## Title" has no level above it: its headings are
    // numbered from the first one it uses, so none is skipped, and keep the
    // size of the level they were written at.
    const levels = [...new Set(blocks.flatMap((block) => (block.kind === 'heading' ? [block.level] : [])))].sort();
    for (const block of blocks)
        fragment.append(renderBlock(doc, block, levels));
    return fragment;
}
function renderBlock(doc, block, levels) {
    switch (block.kind) {
        case 'paragraph':
            return withInline(doc.createElement('p'), block.inline);
        case 'heading': {
            // The widget's own title is an h2 (an h1 where the chat is the whole
            // page), so a reply's headings start below it.
            const heading = doc.createElement(`h${3 + levels.indexOf(block.level)}`);
            heading.dataset.level = String(block.level);
            return withInline(heading, block.inline);
        }
        case 'quote':
            return withInline(doc.createElement('blockquote'), block.inline);
        case 'code': {
            const pre = doc.createElement('pre');
            const code = doc.createElement('code');
            if (block.lang)
                code.dataset.language = block.lang;
            code.textContent = block.text;
            pre.append(code);
            return pre;
        }
        case 'list': {
            let list;
            if (block.ordered) {
                const ordered = doc.createElement('ol');
                if (block.start !== 1)
                    ordered.start = block.start;
                list = ordered;
            }
            else {
                list = doc.createElement('ul');
            }
            for (const item of block.items)
                list.append(withInline(doc.createElement('li'), item));
            return list;
        }
        case 'rule':
            return doc.createElement('hr');
        case 'table': {
            // In a box of its own, which scrolls: a wide table must not widen
            // the bubble, and squeezing its columns makes it unreadable.
            const box = doc.createElement('div');
            box.className = 'kf-table';
            const table = doc.createElement('table');
            const row = (cells, tag) => {
                const line = doc.createElement('tr');
                cells.forEach((inline, column) => {
                    const cell = withInline(doc.createElement(tag), inline);
                    if (tag === 'th')
                        cell.setAttribute('scope', 'col');
                    const align = block.align[column];
                    if (align && align !== 'start')
                        cell.style.textAlign = align;
                    line.append(cell);
                });
                return line;
            };
            const head = doc.createElement('thead');
            head.append(row(block.head, 'th'));
            const body = doc.createElement('tbody');
            for (const cells of block.rows)
                body.append(row(cells, 'td'));
            table.append(head, body);
            box.append(table);
            return box;
        }
    }
}
function withInline(element, inline) {
    for (const node of inline)
        element.append(renderInline(element.ownerDocument, node));
    return element;
}
function renderInline(doc, node) {
    switch (node.kind) {
        case 'text':
            return doc.createTextNode(node.text);
        case 'break':
            return doc.createElement('br');
        case 'code': {
            const code = doc.createElement('code');
            code.textContent = node.text;
            return code;
        }
        case 'strong':
            return withInline(doc.createElement('strong'), node.children);
        case 'em':
            return withInline(doc.createElement('em'), node.children);
        case 'strike':
            return withInline(doc.createElement('s'), node.children);
        case 'link': {
            // The parser only produces safe targets; checking again here keeps
            // that property local to the one place an attribute is written.
            if (!SAFE_HREF.test(node.href))
                return withInline(doc.createElement('span'), node.children);
            const link = doc.createElement('a');
            link.href = node.href;
            link.target = '_blank';
            link.rel = 'noopener noreferrer nofollow';
            return withInline(link, node.children);
        }
    }
}
