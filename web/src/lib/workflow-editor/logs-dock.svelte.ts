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
/**
 * The most a stored size is read back as. Storage is shared with every build
 * that ran on this origin, and a huge value would render as a huge dock for
 * the moment before the editor around it is measured.
 */
export const STORED_SIZE_MAX = 2000;
/** The canvas keeps at least this share of the editor's height. */
export const DOCK_HEIGHT_MAX_SHARE = 0.7;
export const CHAT_WIDTH_MIN = 280;
export const CHAT_WIDTH_DEFAULT = 380;
/**
 * The Logs column keeps at least this much beside the chat: its step list
 * stacked over the AI call browser, which is what a column this narrow
 * shows (logsColumnLayout). A dock too narrow for both minimums shows one
 * column at a time, as a narrow window does (showsOneColumn).
 */
export const LOGS_WIDTH_MIN = 360;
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

/**
 * Whether the dock shows one column at a time, its headers the switch between
 * them: in a narrow window, or in a dock (measured, so > 0) too narrow for
 * the chat's minimum beside the logs' minimum.
 */
export function showsOneColumn(narrowWindow: boolean, dockWidth: number): boolean {
	return narrowWindow || (dockWidth > 0 && dockWidth < CHAT_WIDTH_MIN + LOGS_WIDTH_MIN);
}

/** The step list sits beside the AI call browser from this column width up; the container query in logs-column.svelte is `@xl` (36rem). */
export const LOGS_SIDE_BY_SIDE_MIN = 576;
/** The step list's width when it sits beside the browser (`w-64`). */
const LOGS_OVERVIEW_WIDTH = 256;
/** The AI call browser splits its list and the call beside it from this width up. */
const AI_BROWSER_SPLIT_MIN = 480;

/**
 * How the Logs column lays out at `width`: the step list beside the AI call
 * browser or above it, and whether the browser has room to put its list
 * beside the call it shows. Unmeasured (0), it stacks.
 */
export function logsColumnLayout(width: number, overview: boolean): { sideBySide: boolean; browser: 'split' | 'stack' } {
	const sideBySide = overview && width >= LOGS_SIDE_BY_SIDE_MIN;
	const browserWidth = sideBySide ? width - LOGS_OVERVIEW_WIDTH : width;
	return { sideBySide, browser: browserWidth >= AI_BROWSER_SPLIT_MIN ? 'split' : 'stack' };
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
	const number = (field: unknown, fallback: number, min: number) =>
		typeof field === 'number' && Number.isFinite(field) ? Math.min(STORED_SIZE_MAX, Math.max(min, Math.round(field))) : fallback;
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
 * A pointer drag on one of the dock's handles: the primary button only, so a
 * right click opens the context menu instead of starting a resize. The
 * handle captures the pointer, so the gesture follows it over the canvas and
 * out of the window; listeners live for the gesture's span only, and the
 * body keeps the handle's cursor and no text selection until the pointer
 * comes up (`bodyClass`, in app.css). False when no drag started.
 */
function drag(start: PointerEvent, bodyClass: string, onMove: (event: PointerEvent) => void): boolean {
	if (start.button !== 0) return false;
	start.preventDefault();
	const handle = start.currentTarget instanceof Element ? start.currentTarget : null;
	try {
		handle?.setPointerCapture(start.pointerId);
	} catch {
		// A pointer that is already gone cannot be captured; the window
		// listeners still end the gesture.
	}
	document.body.classList.add(bodyClass);
	const up = () => {
		window.removeEventListener('pointermove', onMove);
		window.removeEventListener('pointerup', up);
		window.removeEventListener('pointercancel', up);
		handle?.removeEventListener('lostpointercapture', up);
		document.body.classList.remove(bodyClass);
	};
	window.addEventListener('pointermove', onMove);
	window.addEventListener('pointerup', up);
	window.addEventListener('pointercancel', up);
	handle?.addEventListener('lostpointercapture', up);
	return true;
}

/** Drags the dock's top edge: moving the pointer up makes the dock taller. */
export function startDockResize(start: PointerEvent, editorHeight: number, renderedHeight: number): boolean {
	const startY = start.clientY;
	return drag(start, 'kf-dock-resizing', (event) => setDockHeight(renderedHeight + (startY - event.clientY), editorHeight));
}

/** Drags the line between Chat and Logs: moving the pointer right widens the chat. */
export function startChatResize(start: PointerEvent, dockWidth: number, renderedWidth: number): boolean {
	const startX = start.clientX;
	return drag(start, 'kf-rail-resizing', (event) => setChatWidth(renderedWidth + (event.clientX - startX), dockWidth));
}
