/**
 * The dock under the canvas: whether it is open, how tall it is and how wide
 * its Chat column is (FEAT-rwitwa).
 *
 * One layout for every editor on the page, kept as module state (`$state` in
 * a .svelte.ts module is shared, not per-component) and written to
 * localStorage as it changes, the way the right rail keeps its width
 * (rail-width.svelte.ts). The stored height is what the person dragged to;
 * what renders is that height clamped to the editor it is in now, so a
 * smaller window shrinks the dock without forgetting the choice.
 */

/** The collapsed strip: the column headers and the chevron. */
export const DOCK_STRIP_HEIGHT = 32;
export const DOCK_HEIGHT_MIN = 180;
export const DOCK_HEIGHT_DEFAULT = 320;
/** The canvas keeps at least this share of the editor's height. */
export const DOCK_HEIGHT_MAX_SHARE = 0.7;
export const CHAT_WIDTH_MIN = 280;
export const CHAT_WIDTH_DEFAULT = 380;
/** The Logs column keeps at least this much beside the chat. */
export const LOGS_WIDTH_MIN = 320;
/** One arrow-key press on a resize handle. */
export const DOCK_RESIZE_STEP = 16;

const STORAGE_KEY = 'kilasflow.logs-dock';

export type DockLayout = { open: boolean; height: number; chatWidth: number };

export const DEFAULT_DOCK_LAYOUT: DockLayout = { open: false, height: DOCK_HEIGHT_DEFAULT, chatWidth: CHAT_WIDTH_DEFAULT };

/**
 * The height the dock renders at in an editor `editorHeight` tall: never under
 * the minimum, never over 70 % of the editor. In an editor too short for
 * both the dock keeps its minimum and the canvas above it is what gives way.
 */
export function clampDockHeight(px: number, editorHeight: number): number {
	const wanted = Number.isFinite(px) ? px : DOCK_HEIGHT_DEFAULT;
	const ceiling = editorHeight > 0 ? Math.max(DOCK_HEIGHT_MIN, Math.floor(editorHeight * DOCK_HEIGHT_MAX_SHARE)) : Number.POSITIVE_INFINITY;
	return Math.round(Math.min(ceiling, Math.max(DOCK_HEIGHT_MIN, wanted)));
}

/** The Chat column's width in a dock `dockWidth` wide, leaving the Logs column its minimum. */
export function clampChatWidth(px: number, dockWidth: number): number {
	const wanted = Number.isFinite(px) ? px : CHAT_WIDTH_DEFAULT;
	const ceiling = dockWidth > 0 ? Math.max(CHAT_WIDTH_MIN, dockWidth - LOGS_WIDTH_MIN) : Number.POSITIVE_INFINITY;
	return Math.round(Math.min(ceiling, Math.max(CHAT_WIDTH_MIN, wanted)));
}

/**
 * A stored layout, read defensively: storage is shared with every other
 * build that ever ran on this origin, so anything unexpected falls back to
 * the default for that field alone.
 */
export function parseDockLayout(raw: string | null): DockLayout {
	if (!raw) return { ...DEFAULT_DOCK_LAYOUT };
	let value: unknown;
	try {
		value = JSON.parse(raw);
	} catch {
		return { ...DEFAULT_DOCK_LAYOUT };
	}
	const record = value !== null && typeof value === 'object' ? (value as Record<string, unknown>) : {};
	const number = (field: unknown, fallback: number, min: number) => (typeof field === 'number' && Number.isFinite(field) ? Math.max(min, Math.round(field)) : fallback);
	return {
		open: typeof record.open === 'boolean' ? record.open : DEFAULT_DOCK_LAYOUT.open,
		height: number(record.height, DEFAULT_DOCK_LAYOUT.height, DOCK_HEIGHT_MIN),
		chatWidth: number(record.chatWidth, DEFAULT_DOCK_LAYOUT.chatWidth, CHAT_WIDTH_MIN)
	};
}

function stored(): DockLayout {
	try {
		return parseDockLayout(localStorage.getItem(STORAGE_KEY));
	} catch {
		// Private mode or blocked storage: the default for this session.
		return { ...DEFAULT_DOCK_LAYOUT };
	}
}

// SSR starts from the default: the dock only renders with an editor, which
// mounts on the client, so the first paint never disagrees with hydration.
export const dockLayout = $state<DockLayout>(typeof localStorage === 'undefined' ? { ...DEFAULT_DOCK_LAYOUT } : stored());

function persist(): void {
	try {
		localStorage.setItem(STORAGE_KEY, JSON.stringify(dockLayout));
	} catch {
		// The layout still works for the session; only the memory is lost.
	}
}

export function setDockOpen(open: boolean): void {
	if (dockLayout.open === open) return;
	dockLayout.open = open;
	persist();
}

export function setDockHeight(px: number, editorHeight: number): void {
	dockLayout.height = clampDockHeight(px, editorHeight);
	persist();
}

export function setChatWidth(px: number, dockWidth: number): void {
	dockLayout.chatWidth = clampChatWidth(px, dockWidth);
	persist();
}

/**
 * A pointer drag on one of the dock's handles. Listeners live on the window
 * for the gesture's span only, and the body keeps the handle's cursor and no
 * text selection until the pointer comes up (`bodyClass`, in app.css).
 */
function drag(start: PointerEvent, bodyClass: string, onMove: (event: PointerEvent) => void): void {
	start.preventDefault();
	document.body.classList.add(bodyClass);
	const up = () => {
		window.removeEventListener('pointermove', onMove);
		window.removeEventListener('pointerup', up);
		window.removeEventListener('pointercancel', up);
		document.body.classList.remove(bodyClass);
	};
	window.addEventListener('pointermove', onMove);
	window.addEventListener('pointerup', up);
	window.addEventListener('pointercancel', up);
}

/** Drags the dock's top edge: moving the pointer up makes the dock taller. */
export function startDockResize(start: PointerEvent, editorHeight: number, renderedHeight: number): void {
	const startY = start.clientY;
	drag(start, 'kf-dock-resizing', (event) => setDockHeight(renderedHeight + (startY - event.clientY), editorHeight));
}

/** Drags the line between Chat and Logs: moving the pointer right widens the chat. */
export function startChatResize(start: PointerEvent, dockWidth: number, renderedWidth: number): void {
	const startX = start.clientX;
	drag(start, 'kf-rail-resizing', (event) => setChatWidth(renderedWidth + (event.clientX - startX), dockWidth));
}
