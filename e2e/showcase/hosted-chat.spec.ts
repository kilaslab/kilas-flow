import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures/hosted-chat';
import { agentChatDocument, echoChatDocument, publishChat, widgetHostPage } from '../helpers/chat';

// The public Chat Trigger: the page the instance hosts for a chat, its
// welcome screen, the widget on someone else's site, and where the editor
// shows the chat's address. Each scene publishes its own chat on its own
// instance; agent replies come from a scripted model on loopback.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

const botReply = (page: Page) => page.locator('.kf-message[data-role="bot"][data-status="done"]').last();

async function sendChat(page: Page, text: string): Promise<void> {
	await page.locator('textarea.kf-input').fill(text);
	await page.getByRole('button', { name: 'Send message' }).click();
}

function warungScript(): string[] {
	return [
		'We are open every day, and yes, we deliver around Ubud:\n\n',
		'- **Hours:** 08:00 to 22:00, kitchen closes at 21:30\n',
		'- **Delivery:** free within 5 km on orders over Rp 100.000\n',
		'- **Pickup:** ready in about 15 minutes\n\n',
		'Want me to start an order for you?'
	];
}

test('37 a hosted chat page mid-conversation', async ({ page, kf, model }) => {
	model.script = warungScript;
	const chat = await publishChat(
		kf.baseURL,
		agentChatDocument(
			'Warung Sari support',
			{
				initialMessages: 'Halo! 👋 Welcome to Warung Sari.\nAsk me about the menu, opening hours or delivery.',
				options: { title: 'Warung Sari', subtitle: 'Usually answers in a few seconds', inputPlaceholder: 'Ask about your order…' }
			},
			{ baseURL: model.baseURL, stream: false }
		)
	);
	await page.emulateMedia({ colorScheme: 'light' });
	await page.goto(chat.url);
	await sendChat(page, 'Are you open on Sunday, and do you deliver to Ubud?');
	await expect(botReply(page).locator('li')).toHaveCount(3, { timeout: 30_000 });
	await shoot(page, '37-hosted-chat');
});

test('38 the welcome screen of a hosted chat', async ({ page, kf }) => {
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Warung Sari support', {
			options: {
				showWelcomeScreen: true,
				title: 'Warung Sari',
				subtitle: 'Questions about the menu, an order or a booking? We answer here.',
				getStarted: 'Start a conversation'
			}
		})
	);
	await page.goto(chat.url);
	await expect(page.getByRole('button', { name: 'Start a conversation' })).toBeVisible();
	await shoot(page, '38-hosted-chat-welcome');
});

// A plain product page on another origin, the kind a SaaS puts the chat on.
const MARKETING_BODY = `
<style>
	body { margin: 0; font-family: system-ui, -apple-system, 'Segoe UI', sans-serif; color: #1f2937; background: #fafaf9; }
	header { display: flex; align-items: center; justify-content: space-between; padding: 20px 64px; border-bottom: 1px solid #e7e5e4; background: #fff; }
	header strong { font-size: 20px; }
	nav a { margin-left: 28px; color: #57534e; text-decoration: none; }
	.hero { padding: 88px 64px 56px; max-width: 760px; }
	.hero h1 { font-size: 48px; line-height: 1.1; margin: 0 0 20px; }
	.hero p { font-size: 19px; line-height: 1.6; color: #57534e; margin: 0 0 28px; }
	.hero a { display: inline-block; padding: 14px 22px; border-radius: 10px; background: #0f766e; color: #fff; text-decoration: none; font-weight: 600; }
	.cards { display: grid; grid-template-columns: repeat(3, minmax(0, 260px)); gap: 20px; padding: 0 64px; }
	.card { background: #fff; border: 1px solid #e7e5e4; border-radius: 14px; padding: 20px; }
	.card h2 { font-size: 17px; margin: 0 0 8px; }
	.card p { margin: 0; color: #57534e; line-height: 1.5; }
</style>
<header><strong>Kopi Kilas</strong><nav><a href="#">Beans</a><a href="#">Subscriptions</a><a href="#">Wholesale</a></nav></header>
<section class="hero">
	<h1>Fresh-roasted beans, at your door every month.</h1>
	<p>Single-origin coffee from Bali, Flores and Toraja, roasted to order and shipped within two days.</p>
	<a href="#">Start a subscription</a>
</section>
<section class="cards">
	<div class="card"><h2>Roasted to order</h2><p>Every bag is roasted the week it ships.</p></div>
	<div class="card"><h2>Pause any time</h2><p>Skip a month or change beans from your account.</p></div>
	<div class="card"><h2>Free shipping</h2><p>On every subscription across Indonesia.</p></div>
</section>`;

test('39 the chat widget open on a host page', async ({ page, kf, model, host }) => {
	model.script = () => [
		'Yes! Subscriptions ship on the 1st of each month. You can **pause or skip** a month from your account, ',
		'and changing beans takes effect from the next delivery.'
	];
	const chat = await publishChat(
		kf.baseURL,
		agentChatDocument('Kopi Kilas assistant', { mode: 'webhook', options: { allowedOrigins: host.origin } }, { baseURL: model.baseURL, stream: false })
	);
	const pageURL = host.serve(
		'/',
		widgetHostPage({
			instance: kf.baseURL,
			title: 'Kopi Kilas',
			body: MARKETING_BODY,
			chat: {
				webhookUrl: chat.url,
				mode: 'window',
				theme: 'light',
				initialMessages: ['Hi! Questions about beans or your subscription?'],
				i18n: { title: 'Kopi Kilas', subtitle: 'We reply in a few seconds' }
			}
		})
	);
	await page.goto(pageURL);
	await page.getByRole('button', { name: 'Open chat' }).click();
	await sendChat(page, 'Can I pause my subscription next month?');
	await expect(botReply(page)).toContainText('pause or skip', { timeout: 30_000 });
	await shoot(page, '39-chat-widget-window');
});

test('40 a public Chat Trigger’s settings with its chat address', async ({ page, kf }) => {
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Warung Sari support', {
			initialMessages: 'Halo! Welcome to Warung Sari.',
			options: { title: 'Warung Sari', allowedOrigins: 'https://warungsari.example' }
		})
	);
	await page.goto(`${kf.baseURL}/app/workflows/${chat.workflowId}`);
	const canvas = page.locator('[data-testid="workflow-canvas"]');
	await canvas.locator('.svelte-flow__node[data-id="chat"]').click();
	const panel = page.getByRole('region', { name: 'When chat message received properties' });
	await expect(panel.getByTestId('webhook-url')).toHaveText(chat.url);
	await shoot(page, '40-chat-trigger-public');
});
