import type { Page } from '@playwright/test';

import { test as base } from '../fixtures/hosted-chat';
import { agentChatDocument, echoChatDocument, publishChat, widgetHostPage } from '../helpers/chat';
import { audit, frames, perf, prepare, shot, tabOrder, write } from './lib';
import { text } from './hosted';

const test = base;
const box = (page: Page) => page.locator('textarea.kf-input');
const bots = (page: Page) => page.locator('.kf-message[data-role="bot"][data-status]');

const RICH = [
	'## Order status\n\nYour order **#1042** is *on the way*. See [the tracking page](https://track.example/1042) for more.\n\n',
	'1. Packed at 09:10\n2. Picked up at 10:25\n3. Arrives before 17:00\n\n',
	'| Item | Qty | Price |\n|---|---:|---:|\n| Kopi susu | 2 | Rp 36.000 |\n| Roti bakar | 1 | Rp 22.000 |\n\n',
	'```json\n{ "orderId": 1042, "status": "shipped", "address": "Jalan Sudirman Kavling 52-53, Senayan, Kebayoran Baru, Jakarta Selatan 12190" }\n```\n\n',
	'> Couriers call before they arrive.\n\nhttps://example.com/a/very/long/address/without/any/space/that/could/break/the/bubble/on/a/phone/screen\n\n---\n\n~~Old price~~ and `inline code`.'
];

async function send(page: Page, message: string): Promise<void> {
	await box(page).fill(message);
	await page.getByRole('button', { name: 'Send message' }).click();
}

for (const [scheme, width] of [['light', 1280], ['dark', 1280], ['light', 390], ['dark', 390]] as const) {
	test(`hosted chat ${scheme} ${width}`, async ({ page, kf, model }) => {
		const errors = await prepare(page, { width, height: width === 390 ? 844 : 900 });
		await page.emulateMedia({ colorScheme: scheme });
		model.chunkDelayMs = 250;
		model.script = () => RICH;
		const chat = await publishChat(
			kf.baseURL,
			agentChatDocument('Warung Sari', { initialMessages: 'Halo! Ada yang bisa kami bantu?', options: { title: 'Warung Sari', subtitle: 'We usually answer within a minute.', responseMode: 'streaming', showWelcomeScreen: true, loadPreviousSession: 'memory', allowFileUploads: true } }, { baseURL: model.baseURL, stream: true }, { memory: true })
		);
		const key = `chat/${scheme}-${width}`;
		await page.goto(chat.url);
		await page.waitForTimeout(500);
		await shot(page, `${key}-1welcome`, { png: scheme === 'light' });
		const out: Record<string, unknown> = { title: await page.title(), lang: await page.locator('html').getAttribute('lang'), welcomeFocus: await tabOrder(page, 3) };
		await page.getByRole('button', { name: 'Start chatting' }).click();
		await page.waitForTimeout(300);
		await shot(page, `${key}-2empty`);
		out.audit = await audit(page);
		await perf(page);
		out.frames = await frames(page, async () => {
			await send(page, 'Where is my order?');
			await page.waitForTimeout(150);
			await shot(page, `${key}-3typing`);
			await page.waitForTimeout(500);
			await shot(page, `${key}-4streaming`);
			await bots(page).last().and(page.locator('[data-status="done"]')).filter({ hasText: 'inline code' }).waitFor({ timeout: 20_000 });
		});
		out.perf = await perf(page);
		await page.waitForTimeout(300);
		await shot(page, `${key}-5rich`, { png: true });
		await page.locator('.kf-messages').evaluate((e) => (e.scrollTop = 0));
		await shot(page, `${key}-6rich-top`, { png: scheme === 'light' });
		// While reading above, a new reply arrives.
		model.script = () => ['Short answer.'];
		await send(page, 'Kata yang sangat panjang tanpa spasi: '.concat('pertanggungjawaban'.repeat(12)));
		await page.waitForTimeout(1500);
		await shot(page, `${key}-7long-user`);
		await box(page).fill(Array.from({ length: 12 }, (_, i) => `Line ${i + 1} of a long message`).join('\n'));
		await shot(page, `${key}-8composer-tall`);
		await box(page).fill('');
		const input = page.locator('input[type=file]');
		if (await input.count()) {
			await input.setInputFiles([
				{ name: 'receipt.png', mimeType: 'image/png', buffer: Buffer.alloc(2000) },
				{ name: 'a-very-long-file-name-that-goes-on-and-on-until-the-chip-has-to-cut-it-somewhere-2026.pdf', mimeType: 'application/pdf', buffer: Buffer.alloc(90000) }
			]);
			await shot(page, `${key}-9files`);
			await page.locator('.kf-remove').first().click();
			await page.locator('.kf-remove').first().click();
		}
		// Phone keyboard: the visual viewport shrinks.
		if (width === 390) {
			await page.setViewportSize({ width: 390, height: 420 });
			await page.waitForTimeout(200);
			await shot(page, `${key}-10keyboard`);
			await page.setViewportSize({ width: 390, height: 844 });
		}
		await page.reload();
		await page.waitForTimeout(80);
		await shot(page, `${key}-11restoring`);
		await page.waitForTimeout(1200);
		await shot(page, `${key}-12restored`);
		out.restored = await bots(page).count();
		out.scroll = await page.locator('.kf-messages').evaluate((e) => [e.scrollTop, e.scrollHeight, e.clientHeight]);
		out.tabs = await tabOrder(page, 8);
		write(key, { errors, ...out });
	});
}

test('chat errors and reconnect', async ({ page, kf }) => {
	await prepare(page, { width: 900, height: 700 });
	await page.emulateMedia({ colorScheme: 'light' });
	const chat = await publishChat(kf.baseURL, echoChatDocument('Errors', { options: { title: 'Warung Sari' } }));
	await page.goto(chat.url);
	const out: Record<string, unknown> = {};
	await page.waitForTimeout(300);
	await page.context().setOffline(true);
	await send(page, 'Are you there?');
	await page.waitForTimeout(500);
	await shot(page, 'chat/error-offline', { png: true });
	await page.context().setOffline(false);
	await page.getByRole('button', { name: 'Retry' }).click();
	await page.waitForTimeout(1500);
	await shot(page, 'chat/error-retried');
	for (const status of [429, 500, 404]) {
		await page.route(chat.url, (route) => (route.request().method() === 'POST' ? route.fulfill({ status, contentType: 'application/problem+json', body: JSON.stringify({ status, title: 'x', detail: 'y' }) }) : route.continue()));
		await send(page, `Status ${status}`);
		await page.waitForTimeout(400);
		await page.unroute(chat.url);
	}
	await shot(page, 'chat/error-statuses');
	await page.route(chat.url, async (route) => {
		if (route.request().method() === 'POST') await new Promise((r) => setTimeout(r, 15_000));
		await route.continue().catch(() => undefined);
	});
	await send(page, 'Slow one');
	await page.waitForTimeout(1200);
	out.sendDisabledWhileWaiting = await page.locator('.kf-send').isDisabled();
	await box(page).fill('Typed while waiting');
	await page.keyboard.press('Enter');
	out.keptDraft = await box(page).inputValue();
	await shot(page, 'chat/slow');
	await page.unroute(chat.url);
	// The page of a chat whose workflow is off, and with the server gone.
	await fetch(`${kf.baseURL}/api/v1/workflows/${chat.workflowId}/deactivate`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' });
	const off = await page.goto(chat.url);
	out.off = `${off?.status()} ${await text(page)}`;
	await shot(page, 'chat/off');
	const login = await publishChat(kf.baseURL, echoChatDocument('Members', { authentication: 'kilasflowUserAuth', options: { title: 'Members chat' } }));
	const signIn = await page.goto(login.url);
	out.signIn = `${signIn?.status()} ${await text(page)}`;
	await shot(page, 'chat/sign-in');
	write('chat/errors', out);
});

for (const [scheme, width] of [['light', 1280], ['dark', 390]] as const) {
	test(`widget ${scheme} ${width}`, async ({ page, kf, model, host }) => {
		const errors = await prepare(page, { width, height: width === 390 ? 844 : 900 });
		await page.emulateMedia({ colorScheme: scheme });
		model.script = () => RICH;
		const chat = await publishChat(kf.baseURL, agentChatDocument('Widget', { mode: 'webhook', options: { allowedOrigins: '*' } }, { baseURL: model.baseURL, stream: false }));
		const url = host.serve('/shop', widgetHostPage({ instance: kf.baseURL, chat: { webhookUrl: chat.url, mode: 'window', showWelcomeScreen: true, i18n: { title: 'Warung Sari', subtitle: 'Tanya apa saja' } }, body: `<h1>Shop</h1>${'<p>Some text on the page of the shop.</p>'.repeat(40)}<a href="#x">Last link</a>` }));
		await page.goto(url);
		await page.waitForFunction(() => (window as any).__chatMounted);
		const key = `widget/${scheme}-${width}`;
		await shot(page, `${key}-1closed`);
		await page.locator('.kf-toggle').click();
		await page.waitForTimeout(400);
		await shot(page, `${key}-2open`, { png: true });
		const out: Record<string, unknown> = { audit: await audit(page) };
		out.scrollLocked = await page.evaluate(() => {
			scrollTo(0, 300);
			return scrollY;
		});
		await page.keyboard.press('Enter');
		await page.waitForTimeout(200);
		await send(page, 'Order?');
		await page.waitForTimeout(1500);
		await shot(page, `${key}-3chat`);
		await page.keyboard.press('Escape');
		await page.waitForTimeout(200);
		out.focusAfterEscape = await page.evaluate(() => { const h = document.activeElement; return h?.shadowRoot?.activeElement?.getAttribute('aria-label') ?? h?.nodeName; });
		await shot(page, `${key}-4closed-again`);
		await page.locator('.kf-toggle').click();
		await page.waitForTimeout(300);
		out.keptMessages = await bots(page).count();
		if (width === 1280) {
			await page.setViewportSize({ width: 700, height: 360 });
			await page.waitForTimeout(200);
			await shot(page, `${key}-5short`);
		}
		write(key, { errors, ...out });
	});
}

test('hosted chat in Indonesian', async ({ browser, kf, model }) => {
	model.script = () => RICH;
	const chat = await publishChat(kf.baseURL, agentChatDocument('Tanpa judul', { options: { responseMode: 'streaming', showWelcomeScreen: true } }, { baseURL: model.baseURL, stream: true }));
	const context = await browser.newContext({ locale: 'id-ID', viewport: { width: 390, height: 844 }, colorScheme: 'light' });
	const page = await context.newPage();
	await page.goto(chat.url);
	await page.waitForTimeout(600);
	await shot(page, 'chat/id-390-1welcome', { png: true });
	const out: Record<string, unknown> = { lang: await page.locator('html').getAttribute('lang') };
	await page.getByRole('button', { name: 'Mulai chat' }).click();
	await box(page).fill('Pesanan saya di mana?');
	await page.getByRole('button', { name: 'Kirim pesan' }).click();
	await page.waitForTimeout(2500);
	await shot(page, 'chat/id-390-2reply', { png: true });
	write('chat/id', out);
	await context.close();
});
