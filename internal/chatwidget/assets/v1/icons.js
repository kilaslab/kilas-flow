/**
 * The widget's icons, drawn for this package on a 24-unit grid as 2-unit
 * strokes in `currentColor`. They are built with createElementNS, so they need
 * no image request (the hosted page's CSP allows none of ours) and no markup
 * string.
 */
const SVG_NS = 'http://www.w3.org/2000/svg';
const PATHS = {
    // A speech bubble with its tail at the lower left.
    chat: ['M6.5 4h11A2.5 2.5 0 0 1 20 6.5v7a2.5 2.5 0 0 1-2.5 2.5H11l-4 3.5V16h-.5A2.5 2.5 0 0 1 4 13.5v-7A2.5 2.5 0 0 1 6.5 4Z'],
    close: ['M6 6l12 12', 'M18 6 6 18'],
    chevronDown: ['M6 9l6 6 6-6'],
    // An arrow pointing up, inside the round send button.
    send: ['M12 19V5.5', 'M6.5 11 12 5.5 17.5 11'],
    // A square with a pen over its corner: start writing something new.
    compose: [
        'M11.5 4.5h-5a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h11a2 2 0 0 0 2-2v-5',
        'M17.4 3.6a2 2 0 0 1 2.9 2.9L13 13.8l-3.6.8.8-3.6Z'
    ],
    copy: [
        'M9.5 9h9a1.5 1.5 0 0 1 1.5 1.5v9a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 8 19.5v-9A1.5 1.5 0 0 1 9.5 9Z',
        'M16 9V5.5A1.5 1.5 0 0 0 14.5 4h-9A1.5 1.5 0 0 0 4 5.5v9A1.5 1.5 0 0 0 5.5 16H8'
    ],
    check: ['M5 12.5l4.5 4.5L19 7.5'],
    // A clip drawn as one stroke: two nested hooks joined at the bottom.
    attach: ['M16 7.5 9.3 14.2a1.8 1.8 0 0 0 2.5 2.5l7-7a3.6 3.6 0 0 0-5.1-5.1l-7.2 7.2a5.4 5.4 0 0 0 7.6 7.6l5.4-5.4'],
    file: ['M13.5 3.5h-6A1.5 1.5 0 0 0 6 5v14a1.5 1.5 0 0 0 1.5 1.5h9A1.5 1.5 0 0 0 18 19V8Z', 'M13.5 3.5V8H18'],
    // A circle with an exclamation mark.
    alert: ['M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18Z', 'M12 7.5v5.5', 'M12 16.5v.5'],
    // A nearly closed circular arrow.
    retry: ['M19.5 12a7.5 7.5 0 1 1-2.2-5.3', 'M19.5 4.5v4h-4']
};
/** A decorative icon: hidden from assistive technology, never focusable. */
export function icon(doc, name) {
    const svg = doc.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', '20');
    svg.setAttribute('height', '20');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    svg.classList.add('kf-icon');
    for (const d of PATHS[name]) {
        const path = doc.createElementNS(SVG_NS, 'path');
        path.setAttribute('d', d);
        svg.append(path);
    }
    return svg;
}
