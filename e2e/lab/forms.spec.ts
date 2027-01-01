import type { Page } from '@playwright/test';

import { expect } from '@playwright/test';

import { field, fields, flow, node, panel, snug, test, tile, wire, type App } from '../docs-pictures/kit';
import { cut, note, outline, picture } from './lab';

// The forms of the nodes people use most, filled in as a user does: picked
// from the panel, an operation chosen, its fields filled.
class Form {
	constructor(readonly page: Page, readonly name: string) {}
	async pick(key: string, label: string | RegExp, at = 0) {
		await field(this.page, key).getByRole('combobox').nth(at).click();
		await this.page.getByRole('option', { name: label, exact: typeof label === 'string' }).first().click();
	}
	async type(key: string, text: string, at = 0) {
		await field(this.page, key).locator('input:not([type=checkbox]), textarea, .cm-content').nth(at).fill(text);
	}
	async flip(key: string) {
		await field(this.page, key).locator('[role="switch"]:not([data-mode-toggle]), input[type="checkbox"]').first().click();
	}
	async option(key: string, label: string) {
		await field(this.page, key).getByRole('combobox', { name: /^Add / }).first().click();
		await this.page.getByRole('option', { name: label, exact: true }).first().click();
	}
	async press(key: string, label: string | RegExp) {
		await field(this.page, key).getByRole('button', { name: label }).first().click();
	}
	async shot(step: string) {
		await this.page.mouse.move(5, 5);
		await picture(this.page, `form-${this.name}-${step}`, panel(this.page));
		for (const line of await outline(panel(this.page))) await note(`FIELD ${this.name} ${step}: ${line}`);
		for (const line of await cut(panel(this.page))) await note(`CUT ${this.name} ${step}: ${line}`);
		const wide = await panel(this.page).evaluate((root) => root.scrollWidth - root.clientWidth);
		if (wide > 0) await note(`WIDE ${this.name} ${step}: ${wide}`);
	}
}
type Step = (form: Form) => Promise<void>;
const shot = (name: string): Step => (form) => form.shot(name);
const pick = (key: string, label: string | RegExp, at = 0): Step => (form) => form.pick(key, label, at);
const type = (key: string, text: string, at = 0): Step => (form) => form.type(key, text, at);
const flip = (key: string): Step => (form) => form.flip(key);
const option = (key: string, label: string): Step => (form) => form.option(key, label);
const press = (key: string, label: string | RegExp): Step => (form) => form.press(key, label);

const google = { clientId: '123-sample.apps.googleusercontent.com', clientSecret: 'sample' };
const LOGINS: [string, string, Record<string, string>][] = [
	['googleSheetsOAuth2Api', 'Google Sheets', google],
	['googleDriveOAuth2Api', 'Google Drive', google],
	['googleCalendarOAuth2Api', 'Google Calendar', google],
	['gmailOAuth2', 'Gmail', google],
	['telegramApi', 'Shop bot', { accessToken: '123:sample' }],
	['openAiApi', 'OpenAI', { apiKey: 'sk-sample' }],
	['slackApi', 'Slack', { accessToken: 'xoxb-sample' }],
	['notionApi', 'Notion', { apiKey: 'sample' }],
	['whatsAppApi', 'WhatsApp', { accessToken: 'sample', businessAccountId: '100200300' }],
	['postgres', 'Shop database', { host: 'db.kopikilas.example', database: 'shop', user: 'kilasflow', password: 'sample' }]
];
const LISTS: Record<string, string[]> = { documentId: ['Price list', 'Orders 2027'], sheetName: ['Prices', 'Orders'], calendar: ['Yusuf', 'Deliveries'], table: ['orders', 'customers'], schema: ['public'], channelId: ['#sales', '#general'], databaseId: ['Tasks', 'Notes'], modelId: ['gpt-4o', 'gpt-4o-mini'], model: ['gpt-4o', 'gpt-4o-mini'] };

const NODES: [name: string, query: string, title: string, steps: Step[]][] = [
	['set', 'set', 'Set', [shot('1-added'), press('assignments', 'Add field'), type('assignments', 'total'), shot('2-field'), pick('include', 'Selected input fields'), flip('duplicateItem'), option('options', 'Support dot notation'), shot('3-options'), pick('mode', 'JSON'), shot('4-json')]],
	['if', 'if', 'IF', [shot('1-added'), press('conditions', 'Add condition'), shot('2-two-conditions')]],
	['switch', 'switch', 'Switch', [shot('1-added'), press('rules', /^Add/), shot('2-two-rules'), pick('fallbackOutput', 'The output of a rule'), shot('3-fallback')]],
	['merge', 'merge', 'Merge', [shot('1-added'), pick('mode', 'Combine by matching fields'), type('fieldsToMatch', 'email'), shot('2-by-fields'), pick('mode', 'Combine by position'), shot('3-position'), pick('mode', 'Choose branch'), shot('4-branch')]],
	['loop', 'loop over items', 'Loop Over Items', [shot('1-added')]],
	['code', 'code', 'Code (JavaScript)', [shot('1-added')]],
	['http', 'http request', 'HTTP Request', [shot('1-added'), pick('method', 'POST'), type('url', 'https://api.kopikilas.example/orders'), flip('sendQuery'), flip('sendHeaders'), flip('sendBody'), shot('2-post'), pick('bodyType', 'Multipart form-data'), shot('3-multipart'), pick('authentication', 'Predefined credential type'), shot('4-predefined')]],
	['agent', 'ai agent', 'AI Agent', [shot('1-added'), option('options', 'Plan first'), option('options', 'Cost limit'), shot('2-options')]],
	['openai', 'openai', 'OpenAI', [shot('1-added'), pick('resource', /^(Image|Audio)/), shot('2-other-resource')]],
	['extractor', 'information extractor', 'Information Extractor', [shot('1-added'), press('attributes', 'Add attribute'), shot('2-attribute')]],
	['form-trigger', 'form', 'Form', [shot('1-added'), press('formFields', /^Add/), type('formFields', 'Email'), shot('2-field'), option('options', 'Button label'), shot('3-option')]],
	['schedule', 'schedule', 'Schedule', [shot('1-added')]],
	['webhook', 'webhook', 'Webhook', [shot('1-added')]],
	['wait', 'wait', 'Wait', [shot('1-added'), pick('resume', 'At a specified time'), shot('2-time'), pick('resume', 'On webhook call'), flip('limitWaitTime'), shot('3-webhook'), pick('resume', 'On form submitted'), shot('4-form')]],
	['sheets', 'google sheets', 'Google Sheets', [shot('1-added'), pick('documentId', 'Price list', 1), pick('sheetName', 'Prices', 1), shot('2-document'), pick('operation', 'Append row'), shot('3-append'), pick('operation', 'Append or update row'), shot('4-append-or-update'), pick('operation', 'Delete rows or columns'), shot('5-delete'), pick('authentication', 'Service account'), shot('6-service-account')]],
	['drive', 'google drive', 'Google Drive', [shot('1-added'), type('queryString', 'invoice'), option('filter', 'What to search'), shot('2-search'), pick('operation', 'Upload'), shot('3-upload'), pick('operation', 'Share'), shot('4-share')]],
	['calendar', 'google calendar', 'Google Calendar', [shot('1-added'), option('additionalFields', 'Summary'), option('additionalFields', 'Attendees'), option('additionalFields', 'Repeat until'), shot('2-create'), pick('operation', 'Get many'), option('options', 'Recurring event handling'), shot('3-get-many'), pick('resource', 'Calendar'), shot('4-availability')]],
	['gmail', 'gmail', 'Gmail', [shot('1-added'), pick('operation', 'Send'), type('to', 'ana@kopikilas.example'), option('options', 'CC'), option('options', 'Attachments'), shot('2-send'), pick('operation', 'Get many'), option('filters', 'Received after'), shot('3-get-many'), flip('simple'), shot('4-not-simple'), pick('operation', 'Send and wait for response'), shot('5-send-and-wait')]],
	['telegram', 'telegram', 'Telegram', [shot('1-added'), pick('operation', /^Send Photo/), shot('2-photo'), pick('operation', 'Send and Wait for Response'), shot('3-send-and-wait')]],
	['whatsapp', 'whatsapp', 'WhatsApp Business Cloud', [shot('1-added'), pick('operation', 'Send'), shot('2-send'), pick('messageType', 'Image'), shot('3-image')]],
	['notion', 'notion', 'Notion', [shot('1-added'), pick('resource', 'Database page'), shot('2-database-page'), press('propertiesUi', /^Add/), shot('3-property'), pick('operation', 'Get many'), pick('filterType', 'Build manually'), shot('4-get-many')]],
	['slack', 'slack', 'Slack', [shot('1-added'), option('otherOptions', 'Reply to a message'), pick('messageType', 'Blocks'), shot('2-blocks'), pick('resource', 'Channel'), pick('operation', 'History'), shot('3-history')]],
	['postgres', 'postgresql', 'PostgreSQL', [shot('1-added'), pick('operation', 'Insert'), shot('2-insert'), pick('operation', 'Select'), press('where', /^Add/), shot('3-select')]],
	['datatable', 'data table', 'Data table', [shot('1-added'), pick('operation', /^Insert/), shot('2-insert')]],
	['rss', 'rss read', 'RSS Read', [shot('1-added'), type('url', 'https://news.example.com/feed.xml'), shot('2-url')]],
	['gmail-trigger', 'gmail trigger', 'Gmail Trigger', [shot('1-added')]],
	['telegram-trigger', 'telegram trigger', 'Telegram Trigger', [shot('1-added')]],
	['sheets-trigger', 'google sheets trigger', 'Google Sheets Trigger', [shot('1-added')]],
	['respond', 'respond to webhook', 'Respond to Webhook', [shot('1-added')]],
	['filter', 'filter', 'Filter', [shot('1-added')]]
];

async function prepare(app: App, page: Page, name: string) {
	page.on('console', (message) => void (message.type() === 'error' ? note(`CONSOLE ${name}: ${message.text().slice(0, 300)}`) : undefined));
	page.on('pageerror', (error) => void note(`PAGEERROR ${name}: ${error.message.slice(0, 300)}`));
	await page.route('**/load-options', async (route) => {
		const { property } = route.request().postDataJSON() as { property: string };
		const list = LISTS[property];
		if (!list) return route.fallback();
		await route.fulfill({ json: { options: list.map((label, index) => ({ label, value: `${property}-${index}` })) } });
	});
	await page.route('**/load-schema', (route) => route.fulfill({ json: { fields: ['date', 'customer', 'total'].map((id) => ({ id, displayName: id, type: id === 'total' ? 'number' : 'string', canBeUsedToMatch: true })) } }));
	for (const [kind, title, values] of LOGINS) await app.credential(title, kind, values);
	await app.table('Orders', [{ name: 'customer', type: 'string' }, { name: 'total', type: 'number' }, { name: 'paid', type: 'boolean' }]);
	await page.setViewportSize({ width: 1200, height: 1500 });
	await app.open(flow('Orders', [node('start', 'Manual Trigger', 'manual', 0, 0), node('order', 'Order', 'set', 240, 0, fields(['customer', 'string', 'Warung Sari'], ['total', 'number', 420000]))], [wire('start', 'order')]));
}
async function add(page: Page, query: string, title: string) {
	await page.getByRole('button', { name: 'Add step' }).first().click();
	const picker = page.getByRole('dialog');
	await expect(picker).toBeVisible();
	await page.keyboard.type(query);
	await page.waitForTimeout(300);
	const options = picker.getByRole('option');
	const exact = options.filter({ has: page.getByText(title, { exact: true }) });
	await ((await exact.count()) ? exact : options).first().click();
	await expect(picker).toBeHidden();
	if (!(await panel(page).isVisible().catch(() => false))) await page.locator('.svelte-flow__node').last().click();
	await expect(panel(page)).toBeVisible();
}

for (const [name, query, title, steps] of NODES) {
	test(`form ${name}`, async ({ app, page }) => {
		await prepare(app, page, name);
		await add(page, query, title);
		const form = new Form(page, name);
		for (const [index, step] of steps.entries()) {
			try {
				await step(form);
			} catch (error) {
				await note(`STEP ${name} ${index}: ${String((error as Error).message).replace(/\s*\n\s*/g, ' / ').slice(0, 700)} || open list: ${(await page.getByRole('option').allTextContents()).join(' | ').slice(0, 300)}`);
				await page.keyboard.press('Escape').catch(() => undefined);
				if (!(await panel(page).isVisible())) await page.locator('.svelte-flow__node').last().click();
			}
		}
	});
}

test('agent with its slots filled', async ({ app, page }) => {
	await prepare(app, page, 'agent-slots');
	await add(page, 'ai agent', 'AI Agent');
	for (const [slot, query, title] of [['Chat Model', 'openai', 'OpenAI Chat Model'], ['Memory', 'simple memory', 'Simple Memory'], ['Tools', 'http request', 'HTTP Request Tool'], ['Output Parser', 'structured', 'Structured Output Parser']] as const) {
		await page.getByRole('button', { name: new RegExp(`^Add an? ${slot}`) }).click();
		const picker = page.getByRole('dialog');
		await picker.getByRole('option').first().waitFor();
		await picture(page, `slot-${slot.toLowerCase().replace(' ', '-')}`, picker);
		await page.keyboard.type(query);
		await page.waitForTimeout(300);
		await note(`PICKER ${slot} "${query}": ${(await picker.getByRole('option').allTextContents()).map((text) => text.trim().slice(0, 40)).slice(0, 6).join(' | ')}`);
		await picker.getByRole('option').first().click();
		await expect(picker).toBeHidden();
		if (!(await panel(page).isVisible())) await page.locator('.svelte-flow__node').last().click();
		await new Form(page, `agent-${title.toLowerCase().replaceAll(' ', '-')}`).shot('1-added');
	}
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.keyboard.press('Escape');
	await page.getByRole('button', { name: 'Tidy up' }).click().catch(() => undefined);
	await page.waitForTimeout(600);
	await note(`TIDY ${JSON.stringify(await page.locator('.svelte-flow__node').evaluateAll((all) => all.map((one) => { const box = one.getBoundingClientRect(); const name = one.querySelector('[data-node-name]')?.getBoundingClientRect(); return `${one.getAttribute('data-id')?.slice(0, 6)} ${(one.querySelector('[data-node-name]')?.textContent ?? 'hub').slice(0, 26)} x${Math.round(box.x)} w${Math.round(box.width)} name ${name ? `${Math.round(name.x)}+${Math.round(name.width)}` : '-'} t ${(one as HTMLElement).style.transform}`; })))}`);
	await picture(page, 'agent-canvas-filled');
});
void snug;
void tile;
