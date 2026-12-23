import { mount, unmount, type Component } from 'svelte';

import type { NodeVisual } from './node-visual';

/** The first drawing of each icon at each size, which the others are copied from. */
const drawn = new Map<NodeVisual['icon'], Map<string, Element>>();

function firstDrawing(icon: NodeVisual['icon'], className: string): Element | null {
	const sizes = drawn.get(icon) ?? new Map<string, Element>();
	drawn.set(icon, sizes);
	const held = sizes.get(className);
	if (held) return held;
	const sheet = document.createElement('div');
	const component = mount(icon as Component<Record<string, unknown>>, {
		target: sheet,
		props: { class: className, style: 'color: var(--node-accent)', 'aria-hidden': 'true' }
	});
	const picture = sheet.firstElementChild?.cloneNode(true) as Element | undefined;
	void unmount(component);
	if (!picture) return null;
	sizes.set(className, picture);
	return picture;
}

/**
 * Attaches a copy of a lucide icon, as NodeGlyph draws it, to the element.
 *
 * The icon component works out every attribute of every path for each icon it
 * draws. That was a third of what a tile on the canvas cost, and going back to
 * a workflow of 300 steps draws some 200 tiles in one frame. A copy of the
 * first drawing is one DOM call. It is of our own icons only: logos and a
 * pack's artwork stay with NodeGlyph.
 */
export function iconCopy(icon: NodeVisual['icon'], className: string): (host: Element) => () => void {
	return (host) => {
		const copy = firstDrawing(icon, className)?.cloneNode(true) as Element | undefined;
		if (copy) host.append(copy);
		return () => copy?.remove();
	};
}
