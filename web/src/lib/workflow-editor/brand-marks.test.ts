import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

import { BRAND_MARK_ASSETS } from './brand-marks.generated';
import { BRANDED_NODE_TYPES, DARK_BRAND_LUMINANCE, brandMark, markColor, markImageSource, relativeLuminance } from './brand-marks';

// The node types the Go registry declares, read from its sources, so a mark
// keyed on a renamed or deleted type fails here instead of silently never
// showing.
function registeredNodeTypes(): Set<string> {
	const dir = fileURLToPath(new URL('../../../../nodes', import.meta.url));
	const types = new Set<string>();
	for (const file of readdirSync(dir)) {
		if (!file.endsWith('.go') || file.endsWith('_test.go')) continue;
		for (const match of readFileSync(join(dir, file), 'utf8').matchAll(/"(kilasflow\.[A-Za-z0-9]+)"/g)) types.add(match[1]);
	}
	return types;
}

describe('brand marks', () => {
	it('keys every mark on a node type the server registers', () => {
		const registered = registeredNodeTypes();
		expect(registered.size).toBeGreaterThan(50);
		for (const type of BRANDED_NODE_TYPES) expect(registered, type).toContain(type);
	});

	it('draws the same logo for an app, its tool and its trigger', () => {
		for (const [app, ...variants] of [
			['kilasflow.gmail', 'kilasflow.gmailTool', 'kilasflow.gmailTrigger'],
			['kilasflow.googleSheets', 'kilasflow.googleSheetsTool', 'kilasflow.googleSheetsTrigger'],
			['kilasflow.airtable', 'kilasflow.airtableTool'],
			['kilasflow.supabase', 'kilasflow.supabaseTool', 'kilasflow.vectorStoreSupabase'],
			['kilasflow.postgres', 'kilasflow.postgresTool', 'kilasflow.memoryPostgresChat', 'kilasflow.vectorStorePGVector']
		]) {
			const name = brandMark({ type: app })?.name;
			expect(name, app).toBeTruthy();
			for (const variant of variants) expect(brandMark({ type: variant })?.name, variant).toBe(name);
		}
	});

	it('leaves generic nodes and services without a shippable logo on their glyph', () => {
		for (const type of ['kilasflow.httpRequest', 'kilasflow.set', 'kilasflow.emailSend', 'kilasflow.slack', 'kilasflow.slackTool', 'kilasflow.linkedIn', 'kilasflow.microsoftOutlook', 'pack.anything']) {
			expect(brandMark({ type }), type).toBeNull();
		}
	});

	it('ships every one-colour mark as a single 24-unit path in a plain hex colour', () => {
		for (const [name, asset] of Object.entries(BRAND_MARK_ASSETS)) {
			if (asset.kind !== 'mono') continue;
			expect(asset.hex, name).toMatch(/^#[0-9A-Fa-f]{6}$/);
			expect(asset.path, name).toMatch(/^[Mm][0-9.\s,eE+\-MmLlHhVvCcSsQqTtAaZz]+$/);
		}
	});

	it('ships every full-colour mark as an inert SVG document', () => {
		const colour = Object.entries(BRAND_MARK_ASSETS).filter(([, asset]) => asset.kind === 'color');
		expect(colour.length).toBeGreaterThan(0);
		for (const [name, asset] of colour) {
			if (asset.kind !== 'color') continue;
			expect(asset.svg, name).toMatch(/^<svg width="24" height="24" viewBox="0 0 24 24"/);
			expect(asset.svg, name).not.toMatch(/<\s*script|foreignObject|\son[a-z]+\s*=|href\s*=\s*["']\s*(?:https?:|\/\/|javascript:)/i);
		}
	});

	it('renders a full-colour mark as a data URL image, never as markup', () => {
		const gemini = brandMark({ type: 'kilasflow.googleGemini' });
		expect(gemini?.kind).toBe('color');
		if (gemini?.kind !== 'color') return;
		expect(gemini.src.startsWith('data:image/svg+xml;charset=utf-8,')).toBe(true);
		expect(decodeURIComponent(gemini.src.slice(gemini.src.indexOf(',') + 1))).toBe(BRAND_MARK_ASSETS.gemini.svg);
		expect(markImageSource('<svg/>')).toBe('data:image/svg+xml;charset=utf-8,%3Csvg%2F%3E');
	});

	it('keeps a brand’s own colour, and draws a near-black one in the theme foreground', () => {
		expect(markColor('#3FCF8E')).toBe('#3FCF8E');
		expect(markColor('#FF0000')).toBe('#FF0000');
		for (const dark of ['#181717', '#000000', '#003B57']) expect(markColor(dark), dark).toBe('var(--kf-fg)');
		expect(brandMark({ type: 'kilasflow.github' })).toMatchObject({ kind: 'mono', color: 'var(--kf-fg)' });
		expect(brandMark({ type: 'kilasflow.supabase' })).toMatchObject({ kind: 'mono', color: '#3FCF8E' });
	});

	it('measures luminance the WCAG way', () => {
		expect(relativeLuminance('#000000')).toBe(0);
		expect(relativeLuminance('#FFFFFF')).toBeCloseTo(1, 6);
		expect(relativeLuminance('#808080')).toBeCloseTo(0.2159, 3);
		// The threshold sits between the darkest brand that keeps its colour
		// (Facebook blue) and the lightest that does not (SQLite navy).
		expect(relativeLuminance('#0866FF')).toBeGreaterThan(DARK_BRAND_LUMINANCE);
		expect(relativeLuminance('#003B57')).toBeLessThan(DARK_BRAND_LUMINANCE);
	});

	it('returns the same mark object for repeat lookups', () => {
		expect(brandMark({ type: 'kilasflow.gmail' })).toBe(brandMark({ type: 'kilasflow.gmailTool' }));
	});
});
