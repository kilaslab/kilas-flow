import { describe, expect, it } from 'vitest';

// Svelte drops the space a block starts with, so `{#if author} · {author}{/if}`
// showed "7 minutes ago· Ana". Written as `{#if author}{' · '}{author}{/if}`
// it stays.
const SOURCES = import.meta.glob('/src/**/*.svelte', { query: '?raw', import: 'default', eager: true }) as Record<string, string>;
const DROPPED_SPACE = /\{(?:#if|:else)[^{}]*\}[ \t]+[·•|–—][^\n]{0,40}/g;

describe('a separator at the start of a block', () => {
	it('keeps the space before it', () => {
		expect(Object.keys(SOURCES).length).toBeGreaterThan(100);
		const found = Object.entries(SOURCES).flatMap(([file, source]) => [...source.matchAll(DROPPED_SPACE)].map((match) => `${file}: ${match[0]}`));
		expect(found).toEqual([]);
	});
});
