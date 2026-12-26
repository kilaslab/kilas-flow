import { describe, expect, it } from 'vitest';

import {
	CANVAS_DURATION_FALLBACK_MS,
	LARGE_CANVAS_NODES,
	WHEEL_ZOOM_STEP,
	afterExit,
	afterNextPaint,
	afterNextPaintOrPress,
	canvasDuration,
	zoomUnderWay,
	durationToken,
	parseCssDuration,
	prefersReducedMotion,
	revealDuration,
	wheelDeltaPixels,
	wheelZoomFactor,
	wheelZoomViewport,
	zoomAbout,
	type FrameEnvironment,
	type MotionEnvironment
} from './motion.js';

/** A document whose root computes `tokens`, and a matchMedia answering `reduced`. */
function env(tokens: Record<string, string>, reduced = false): MotionEnvironment {
	const root = {} as Element;
	return {
		document: { documentElement: root },
		getComputedStyle: (element) => {
			expect(element).toBe(root);
			return { getPropertyValue: (name: string) => tokens[name] ?? '' };
		},
		matchMedia: (query) => ({ matches: reduced && query === '(prefers-reduced-motion: reduce)' })
	};
}

describe('parseCssDuration', () => {
	it.each([
		['280ms', 280],
		[' 280ms ', 280],
		['0.28s', 280],
		['.5s', 500],
		// What the production build minifies the tokens to.
		['.28s', 280],
		['.22s', 220],
		['.14s', 140],
		['.12s', 120],
		['1S', 1000],
		['0ms', 0],
		['0s', 0],
		['0', 0],
		['12.5ms', 12.5]
	])('reads %j as %d ms', (value, ms) => {
		expect(parseCssDuration(value)).toBe(ms);
	});

	it.each(['', '   ', 'var(--kf-dur-canvas)', '280', '-1s', 'fast', '1e3ms', null, undefined])('refuses %j', (value) => {
		expect(parseCssDuration(value)).toBeNull();
	});
});

describe('revealDuration (FEAT-zhdxc4 AC2)', () => {
	it('animates the reveal over --kf-dur-canvas up to LARGE_CANVAS_NODES nodes', () => {
		expect(LARGE_CANVAS_NODES).toBe(150);
		expect(revealDuration(1, env({ '--kf-dur-canvas': '280ms' }))).toBe(280);
		expect(revealDuration(LARGE_CANVAS_NODES, env({ '--kf-dur-canvas': '280ms' }))).toBe(280);
	});

	it('jumps on a larger canvas, whatever the token says', () => {
		expect(revealDuration(LARGE_CANVAS_NODES + 1, env({ '--kf-dur-canvas': '280ms' }))).toBe(0);
		expect(revealDuration(300, env({ '--kf-dur-canvas': '1s' }))).toBe(0);
	});

	it('still jumps under prefers-reduced-motion on any canvas', () => {
		expect(revealDuration(3, env({ '--kf-dur-canvas': '280ms' }, true))).toBe(0);
	});
});

describe('zoomUnderWay', () => {
	it('ends a zoom once, and only while it runs', () => {
		let time = 0;
		const ended: string[] = [];
		const zoom = zoomUnderWay(() => time);
		zoom.end();
		zoom.started(200, () => ended.push('first'));
		time = 199;
		zoom.end();
		zoom.end();
		expect(ended).toEqual(['first']);
		zoom.started(200, () => ended.push('second'));
		time = 399;
		zoom.end();
		zoom.started(0, () => ended.push('without motion'));
		zoom.end();
		expect(ended).toEqual(['first']);
	});
});

describe('canvasDuration (FEAT-zhdxc4 AC3)', () => {
	it('is --kf-dur-canvas from the computed style', () => {
		expect(canvasDuration(env({ '--kf-dur-canvas': '280ms' }))).toBe(280);
		expect(canvasDuration(env({ '--kf-dur-canvas': '0.3s' }))).toBe(300);
	});

	it('falls back to the shipped 280 ms when the token is missing or unreadable', () => {
		expect(canvasDuration(env({}))).toBe(CANVAS_DURATION_FALLBACK_MS);
		expect(canvasDuration(env({ '--kf-dur-canvas': 'soon' }))).toBe(CANVAS_DURATION_FALLBACK_MS);
		expect(canvasDuration({})).toBe(CANVAS_DURATION_FALLBACK_MS);
		expect(CANVAS_DURATION_FALLBACK_MS).toBe(280);
	});

	it('is 0 under prefers-reduced-motion, whatever the token says', () => {
		expect(canvasDuration(env({ '--kf-dur-canvas': '280ms' }, true))).toBe(0);
		expect(prefersReducedMotion(env({}, true))).toBe(true);
		expect(prefersReducedMotion(env({}))).toBe(false);
		expect(prefersReducedMotion({})).toBe(false);
	});

	it('reads any duration token the same way', () => {
		expect(durationToken('--kf-dur-exit', 1, env({ '--kf-dur-exit': '140ms' }))).toBe(140);
		expect(durationToken('--kf-dur-exit', 1, env({}))).toBe(1);
	});
});

describe('Ctrl/Cmd + wheel zoom clamp (FEAT-zhdxc4 AC3)', () => {
	it('normalises wheel units to pixels', () => {
		expect(wheelDeltaPixels(100, 0, 800)).toBe(100);
		// Firefox: a notch is 3 lines, which must equal Chromium's 100 px notch.
		expect(wheelDeltaPixels(3, 1, 800)).toBeCloseTo(100);
		expect(wheelDeltaPixels(-1, 2, 800)).toBe(-800);
	});

	it('scales by at most ×1.25 per 100 px of wheel travel (baseline was ×4)', () => {
		expect(wheelZoomFactor(-100)).toBeCloseTo(1.25);
		expect(wheelZoomFactor(100)).toBeCloseTo(1 / 1.25);
		expect(WHEEL_ZOOM_STEP).toBe(1.25);
		for (const px of [1, 4, 10, 33, 50, 99, 100]) {
			expect(wheelZoomFactor(-px)).toBeLessThanOrEqual(1.25 + 1e-12);
			expect(1 / wheelZoomFactor(px)).toBeLessThanOrEqual(1.25 + 1e-12);
		}
		expect(wheelZoomFactor(0)).toBe(1);
		expect(wheelZoomFactor(Number.NaN)).toBe(1);
	});

	it('adds up: ten 10 px events zoom exactly as far as one 100 px notch', () => {
		let factor = 1;
		for (let i = 0; i < 10; i++) factor *= wheelZoomFactor(-10);
		expect(factor).toBeCloseTo(wheelZoomFactor(-100), 12);
	});

	it('keeps the flow point under the pointer where it was', () => {
		const viewport = { x: 40, y: -20, zoom: 0.8 };
		const point = { x: 300, y: 200 };
		const flowAt = (v: typeof viewport) => ({ x: (point.x - v.x) / v.zoom, y: (point.y - v.y) / v.zoom });
		const next = zoomAbout(viewport, point, 1.6, 0.1, 2);
		expect(next.zoom).toBe(1.6);
		expect(flowAt(next).x).toBeCloseTo(flowAt(viewport).x);
		expect(flowAt(next).y).toBeCloseTo(flowAt(viewport).y);
	});

	it('clamps to the zoom limits and leaves a view at the limit alone', () => {
		expect(zoomAbout({ x: 0, y: 0, zoom: 1.9 }, { x: 0, y: 0 }, 5, 0.1, 2).zoom).toBe(2);
		expect(zoomAbout({ x: 0, y: 0, zoom: 0.12 }, { x: 0, y: 0 }, 0.01, 0.1, 2).zoom).toBe(0.1);
		const atMax = { x: 10, y: 20, zoom: 2 };
		expect(zoomAbout(atMax, { x: 50, y: 50 }, 3, 0.1, 2)).toBe(atMax);
	});

	it('turns one wheel event into the next viewport', () => {
		const next = wheelZoomViewport(
			{ x: 0, y: 0, zoom: 1 },
			{ deltaY: -100, deltaMode: 0, point: { x: 0, y: 0 }, pageHeight: 800 },
			{ min: 0.1, max: 2 }
		);
		expect(next.zoom).toBeCloseTo(1.25);
		const out = wheelZoomViewport({ x: 0, y: 0, zoom: 1 }, { deltaY: 3, deltaMode: 1, point: { x: 0, y: 0 }, pageHeight: 800 }, { min: 0.1, max: 2 });
		expect(out.zoom).toBeCloseTo(0.8);
	});
});

/** A frame clock the test advances by hand. */
function frames() {
	const queue = new Map<number, FrameRequestCallback>();
	let next = 1;
	const env: FrameEnvironment = {
		requestAnimationFrame: (callback) => {
			queue.set(next, callback);
			return next++;
		},
		cancelAnimationFrame: (handle) => void queue.delete(handle)
	};
	const tick = () => {
		const due = [...queue.values()];
		queue.clear();
		for (const callback of due) callback(0);
	};
	return { env, tick, pending: () => queue.size };
}

describe('afterNextPaint', () => {
	it('calls back in the second frame, once the first has been drawn', () => {
		const clock = frames();
		let done = 0;
		afterNextPaint(() => (done += 1), clock.env);
		clock.tick();
		expect(done).toBe(0);
		clock.tick();
		expect(done).toBe(1);
		expect(clock.pending()).toBe(0);
	});

	it('never calls back once cancelled, before the first frame or between the two', () => {
		for (const framesFirst of [0, 1]) {
			const clock = frames();
			let done = 0;
			const cancel = afterNextPaint(() => (done += 1), clock.env);
			for (let i = 0; i < framesFirst; i += 1) clock.tick();
			cancel();
			expect(clock.pending()).toBe(0);
			clock.tick();
			clock.tick();
			expect(done).toBe(0);
		}
	});
});

describe('afterNextPaintOrPress', () => {
	function page(visibilityState = 'visible') {
		const clock = frames();
		const listeners = new Map<string, () => void>();
		const env = {
			...clock.env,
			document: { visibilityState },
			addEventListener: (type: string, listener: () => void) => void listeners.set(type, listener),
			removeEventListener: (type: string, listener: () => void) => {
				if (listeners.get(type) === listener) listeners.delete(type);
			}
		};
		return { clock, env, listeners };
	}

	it('calls back once, in the second frame, and stops listening', () => {
		const { clock, env, listeners } = page();
		let done = 0;
		afterNextPaintOrPress(() => (done += 1), env);
		clock.tick();
		expect(done).toBe(0);
		clock.tick();
		expect(done).toBe(1);
		expect(listeners.size).toBe(0);
	});

	it.each(['keydown', 'pointerdown'])('is brought forward by a %s, and not called again', (type) => {
		const { clock, env, listeners } = page();
		let done = 0;
		afterNextPaintOrPress(() => (done += 1), env);
		listeners.get(type)!();
		expect(done).toBe(1);
		expect(listeners.size).toBe(0);
		expect(clock.pending()).toBe(0);
	});

	it('never calls back once cancelled', () => {
		const { clock, env, listeners } = page();
		let done = 0;
		afterNextPaintOrPress(() => (done += 1), env)();
		expect(listeners.size).toBe(0);
		clock.tick();
		clock.tick();
		expect(done).toBe(0);
	});

	it('does not wait for a frame on a page that draws none', () => {
		const { clock, env, listeners } = page('hidden');
		let done = 0;
		afterNextPaintOrPress(() => (done += 1), env);
		expect(done).toBe(1);
		expect(listeners.size + clock.pending()).toBe(0);
	});
});

describe('afterExit', () => {
	/** An element whose getAnimations() answers what `animations()` holds when it is called. */
	function element(animations: () => Array<{ playState: string; finished: Promise<unknown> }>): Element {
		return { getAnimations: () => animations() } as unknown as Element;
	}

	const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

	it('reads the animations a frame after the exit starts, not before', async () => {
		const clock = frames();
		let reads = 0;
		let finish!: () => void;
		const exit = { playState: 'running', finished: new Promise<void>((resolve) => (finish = resolve)) };
		let done = 0;
		afterExit(
			element(() => {
				reads += 1;
				return [exit];
			}),
			() => (done += 1),
			clock.env
		);
		expect(reads).toBe(0);
		clock.tick();
		expect(reads).toBe(1);
		await settle();
		expect(done).toBe(0);
		finish();
		await settle();
		expect(done).toBe(1);
	});

	it('ends on the next frame when nothing animates, and ignores finished animations', async () => {
		const clock = frames();
		let done = 0;
		afterExit(element(() => [{ playState: 'finished', finished: new Promise(() => {}) }]), () => (done += 1), clock.env);
		clock.tick();
		await settle();
		expect(done).toBe(1);
	});

	it('is ended by a cancelled animation too', async () => {
		const clock = frames();
		let done = 0;
		afterExit(element(() => [{ playState: 'running', finished: Promise.reject(new DOMException('aborted', 'AbortError')) }]), () => (done += 1), clock.env);
		clock.tick();
		await settle();
		expect(done).toBe(1);
	});

	it('never calls back once cancelled, before or after the frame', async () => {
		const early = frames();
		let done = 0;
		const cancelEarly = afterExit(element(() => []), () => (done += 1), early.env);
		cancelEarly();
		expect(early.pending()).toBe(0);
		early.tick();

		const late = frames();
		let finish!: () => void;
		const cancelLate = afterExit(element(() => [{ playState: 'running', finished: new Promise<void>((resolve) => (finish = resolve)) }]), () => (done += 1), late.env);
		late.tick();
		cancelLate();
		finish();
		await settle();
		expect(done).toBe(0);
	});
});
