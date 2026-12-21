import { test, expect } from '../fixtures';

// FEAT-6m295t criterion 5: the browser chrome colour (<meta name="theme-color">)
// and the page's color-scheme switch with the theme, both ways.

test('theme-color and color-scheme follow the theme the reader picks', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	const meta = page.locator('meta[name="theme-color"]');
	const read = () =>
		page.evaluate(() => ({
			theme: document.documentElement.getAttribute('data-theme'),
			scheme: getComputedStyle(document.documentElement).colorScheme,
			bg: getComputedStyle(document.body).backgroundColor
		}));

	const pick = async (label: 'Light' | 'Dark') => {
		await page.locator('[data-theme-menu]:visible').first().click();
		await page.getByRole('menuitemradio', { name: label }).click();
		await expect(page.locator('html')).toHaveAttribute('data-theme', label.toLowerCase());
	};

	await pick('Dark');
	const darkColour = await meta.getAttribute('content');
	expect(darkColour).toMatch(/^#[0-9a-f]{6}$/i);
	expect((await read()).scheme).toContain('dark');

	await pick('Light');
	await expect(meta).not.toHaveAttribute('content', darkColour!);
	const lightColour = await meta.getAttribute('content');
	expect(lightColour).toMatch(/^#[0-9a-f]{6}$/i);
	expect((await read()).scheme).toContain('light');
	// A light chrome colour is lighter than the dark one.
	const lum = (hex: string) => parseInt(hex.slice(1, 3), 16) + parseInt(hex.slice(3, 5), 16) + parseInt(hex.slice(5, 7), 16);
	expect(lum(lightColour!)).toBeGreaterThan(lum(darkColour!));

	await pick('Dark');
	await expect(meta).toHaveAttribute('content', darkColour!);
	expect((await read()).scheme).toContain('dark');
});
