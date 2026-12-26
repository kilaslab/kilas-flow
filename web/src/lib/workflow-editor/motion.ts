// Viewport motion for the canvas (FEAT-zhdxc4 AC3).
//
// Fit view, zoom-to-node, the zoom buttons and the zoom keys all move the
// viewport over one duration, --kf-dur-canvas, read from the stylesheet so
// the number lives in app.css with the other motion tokens. Under
// prefers-reduced-motion the viewport jumps: the duration is 0.
//
// Ctrl/Cmd + wheel zoom is the editor's own (see `wheelZoomViewport`): the
// flow library zooms ×4 per wheel notch with Ctrl on a Mac, and has no
// setting for the step. Pure functions here; the editor wires the event.

/** --kf-dur-canvas as shipped, for a document whose stylesheet has not loaded. */
export const CANVAS_DURATION_FALLBACK_MS = 280;

/** The most a wheel zoom may scale the view per 100 px of wheel travel. */
export const WHEEL_ZOOM_STEP = 1.25;
/** Wheel travel, in CSS pixels, that one WHEEL_ZOOM_STEP corresponds to. */
export const WHEEL_ZOOM_STEP_PX = 100;
/**
 * One wheel "line" in pixels. Firefox reports a mouse-wheel notch as 3 lines
 * where Chromium reports 100 px; a third of the step keeps the two the same.
 */
export const WHEEL_LINE_PX = WHEEL_ZOOM_STEP_PX / 3;

const REDUCED_MOTION = '(prefers-reduced-motion: reduce)';

/**
 * A CSS <time> as milliseconds: `280ms`, `0.28s`, `.28s`, `0`. Anything else
 * (empty, a var() that did not resolve, a negative time) is null.
 */
export function parseCssDuration(value: string | null | undefined): number | null {
	const text = (value ?? '').trim().toLowerCase();
	if (text === '0') return 0;
	const match = /^(\d+(?:\.\d+)?|\.\d+)(ms|s)$/.exec(text);
	if (!match) return null;
	const amount = Number(match[1]);
	return match[2] === 's' ? amount * 1000 : amount;
}

/** What `canvasDuration` reads; the browser's globals unless a test passes its own. */
export type MotionEnvironment = {
	document?: { documentElement: Element } | undefined;
	getComputedStyle?: ((element: Element) => { getPropertyValue(name: string): string }) | undefined;
	matchMedia?: ((query: string) => { matches: boolean }) | undefined;
};

/** Whether the user asked the operating system for less motion. */
export function prefersReducedMotion(env: MotionEnvironment = globalThis): boolean {
	return env.matchMedia?.(REDUCED_MOTION).matches ?? false;
}

/**
 * A duration token's value in milliseconds, read from the document's
 * computed style; `fallback` when it cannot be read.
 */
export function durationToken(name: string, fallback: number, env: MotionEnvironment = globalThis): number {
	const root = env.document?.documentElement;
	if (!root || !env.getComputedStyle) return fallback;
	return parseCssDuration(env.getComputedStyle(root).getPropertyValue(name)) ?? fallback;
}

/**
 * How long a viewport move (fit view, zoom to a node, the zoom buttons and
 * keys) animates: --kf-dur-canvas, or 0 under prefers-reduced-motion.
 */
export function canvasDuration(env: MotionEnvironment = globalThis): number {
	if (prefersReducedMotion(env)) return 0;
	return durationToken('--kf-dur-canvas', CANVAS_DURATION_FALLBACK_MS, env);
}

/**
 * Above this many nodes, the pan that brings a node into view when the
 * inspector opens jumps instead of animating (FEAT-zhdxc4 AC2). With
 * onlyRenderVisibleElements, every frame of an animated pan mounts the tiles
 * scrolling into view and lays out the canvas the inspector just narrowed;
 * on a 300-node canvas those frames ran 130 to 250 ms on CI, while the jump is
 * one frame. A canvas this size is read by its overview, not followed tile
 * by tile, so the motion carries little there.
 */
export const LARGE_CANVAS_NODES = 150;

/**
 * How long the pan that reveals a node animates: canvasDuration, or 0 on a
 * canvas of more than LARGE_CANVAS_NODES nodes.
 */
export function revealDuration(nodeCount: number, env: MotionEnvironment = globalThis): number {
	if (nodeCount > LARGE_CANVAS_NODES) return 0;
	return canvasDuration(env);
}

/**
 * Wheel travel in CSS pixels, whatever unit the event reported it in
 * (WheelEvent.deltaMode: 0 pixels, 1 lines, 2 pages).
 */
export function wheelDeltaPixels(deltaY: number, deltaMode: number, pageHeight: number): number {
	if (deltaMode === 1) return deltaY * WHEEL_LINE_PX;
	if (deltaMode === 2) return deltaY * pageHeight;
	return deltaY;
}

/**
 * The zoom factor for a wheel travel of `deltaPx`: ×WHEEL_ZOOM_STEP per
 * WHEEL_ZOOM_STEP_PX, in proportion, so many small trackpad events add up to
 * exactly what one notch of the same travel gives. Scrolling up (negative
 * delta) zooms in.
 */
export function wheelZoomFactor(deltaPx: number): number {
	if (!Number.isFinite(deltaPx)) return 1;
	return WHEEL_ZOOM_STEP ** (-deltaPx / WHEEL_ZOOM_STEP_PX);
}

export type Viewport = { x: number; y: number; zoom: number };

/**
 * The viewport after zooming to `zoom`, clamped to [min, max], about a point
 * on the pane (`point`, in pane pixels): the flow position under that point
 * stays under it.
 */
export function zoomAbout(viewport: Viewport, point: { x: number; y: number }, zoom: number, min: number, max: number): Viewport {
	const next = Math.min(max, Math.max(min, zoom));
	if (next === viewport.zoom || viewport.zoom <= 0) return viewport;
	const scale = next / viewport.zoom;
	return {
		x: point.x - (point.x - viewport.x) * scale,
		y: point.y - (point.y - viewport.y) * scale,
		zoom: next
	};
}

/** One Ctrl/Cmd + wheel event's effect on the viewport. */
export function wheelZoomViewport(
	viewport: Viewport,
	event: { deltaY: number; deltaMode: number; point: { x: number; y: number }; pageHeight: number },
	limits: { min: number; max: number }
): Viewport {
	const factor = wheelZoomFactor(wheelDeltaPixels(event.deltaY, event.deltaMode, event.pageHeight));
	return zoomAbout(viewport, event.point, viewport.zoom * factor, limits.min, limits.max);
}

/** What `afterExit` needs from the page; the browser's globals unless a test passes its own. */
export type FrameEnvironment = {
	requestAnimationFrame?: ((callback: FrameRequestCallback) => number) | undefined;
	cancelAnimationFrame?: ((handle: number) => void) | undefined;
};

/**
 * Calls `done` in the second animation frame from now: after the update that
 * asked for it has been drawn once. A panel that opens over a large canvas
 * puts its content in here (FEAT-zhdxc4 AC2, FEAT-ys734v AC2), so the frame
 * that opens it does not also build everything inside it. Returns a cancel.
 */
export function afterNextPaint(done: () => void, env: FrameEnvironment = globalThis): () => void {
	const nextFrame = env.requestAnimationFrame ?? ((callback: FrameRequestCallback) => setTimeout(() => callback(0), 16) as unknown as number);
	const cancelFrame = env.cancelAnimationFrame ?? ((handle: number) => clearTimeout(handle));
	let frame = nextFrame(() => {
		frame = nextFrame(() => done());
	});
	return () => cancelFrame(frame);
}

/** What `afterNextPaintOrPress` needs besides the frames. */
export type PressEnvironment = FrameEnvironment & {
	document?: { visibilityState?: string } | undefined;
	addEventListener?: ((type: string, listener: () => void, capture: boolean) => void) | undefined;
	removeEventListener?: ((type: string, listener: () => void, capture: boolean) => void) | undefined;
};

/**
 * `afterNextPaint` for a change that is already decided and only waits for the
 * screen: the next key or button pressed brings it forward, before anything
 * else hears of that press, so nobody can act on what is about to be replaced.
 * A page that is not on screen draws no frames, and there it is made at once.
 * Returns a cancel.
 */
export function afterNextPaintOrPress(done: () => void, env: PressEnvironment = globalThis as PressEnvironment): () => void {
	if (env.document?.visibilityState === 'hidden') {
		done();
		return () => {};
	}
	const run = () => {
		cancel();
		done();
	};
	const cancelPaint = afterNextPaint(run, env);
	const cancel = () => {
		cancelPaint();
		env.removeEventListener?.('keydown', run, true);
		env.removeEventListener?.('pointerdown', run, true);
	};
	env.addEventListener?.('keydown', run, true);
	env.addEventListener?.('pointerdown', run, true);
	return cancel;
}

/**
 * Calls `done` once the exit an element has just been switched to has played:
 * the node picker and the inspector stay mounted while they leave
 * (FEAT-ys734v AC2, FEAT-zhdxc4 AC2) and unmount here.
 *
 * The element's animations are read a frame after the exit classes went on,
 * once they have been styled: read in the same task, the exit is not among
 * them yet and the panel would vanish at once (the CI failure in #326). Each
 * running animation's `finished` is awaited, so the token durations, the
 * reduced-motion fade and a stylesheet with no animation at all (`done` on
 * the next frame) all end it. Returns a cancel, for an exit that is reversed
 * (the panel reopened) or an element that went away first.
 */
export function afterExit(element: Element, done: () => void, env: FrameEnvironment = globalThis): () => void {
	let cancelled = false;
	const nextFrame = env.requestAnimationFrame ?? ((callback: FrameRequestCallback) => setTimeout(() => callback(0), 16) as unknown as number);
	const cancelFrame = env.cancelAnimationFrame ?? ((handle: number) => clearTimeout(handle));
	const frame = nextFrame(() => {
		const exits =
			typeof element.getAnimations === 'function'
				? element
						.getAnimations()
						.filter((animation) => animation.playState !== 'finished')
						.map((animation) => animation.finished)
				: [];
		void Promise.allSettled(exits).then(() => {
			if (!cancelled) done();
		});
	});
	return () => {
		cancelled = true;
		cancelFrame(frame);
	};
}

/**
 * Ends a zoom that is still animated at once, for whoever has to know what the
 * view will show: a step in sight now can be out of it when the zoom is over.
 */
export function zoomUnderWay(now: () => number = () => performance.now()) {
	let ends: { at: number; finish: () => void } | null = null;
	return {
		started(duration: number, finish: () => void): void {
			ends = duration > 0 ? { at: now() + duration, finish } : null;
		},
		/** A zoom whose time is up is over, or the wheel took the view elsewhere. */
		end(): void {
			const zoom = ends;
			ends = null;
			if (zoom && now() < zoom.at) zoom.finish();
		}
	};
}
