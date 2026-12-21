import { describe, expect, it } from 'vitest';

import { PALETTES, STYLES } from '../src/styles.js';

/** WCAG 2 contrast ratio of two #rrggbb colours. */
function contrast(a: string, b: string): number {
	const luminance = (hex: string) => {
		const [r, g, bl] = [1, 3, 5].map((index) => {
			const channel = parseInt(hex.slice(index, index + 2), 16) / 255;
			return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
		}) as [number, number, number];
		return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
	};
	const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
	return (light + 0.05) / (dark + 0.05);
}

describe('styles', () => {
	it('gives the message box at least 16px on touch screens, so iOS does not zoom', () => {
		expect(STYLES).toMatch(/@media \(pointer: coarse\) \{\s*\.kf-input \{ font-size: max\(16px, 1em\); \}\s*\}/);
	});

	it.each(['light', 'dark'] as const)('outlines the message box at 3:1 or more in the %s theme', (theme) => {
		const palette = PALETTES[theme];
		// The row sits on the composer's surface and is filled with the background.
		expect(contrast(palette['input-border'], palette.surface)).toBeGreaterThanOrEqual(3);
		expect(contrast(palette['input-border'], palette.background)).toBeGreaterThanOrEqual(3);
		expect(STYLES).toContain('border: 1px solid var(--_input-border)');
	});
});
