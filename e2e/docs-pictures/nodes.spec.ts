import { readFileSync } from 'node:fs';

import { expect, expr, fields, flow, node, ORDERS, panel, shoot, snug, test, tile, wire, type App } from './kit';

// The settings of the nodes people use most, for reference/nodes. Most come out
// of the template library, filled in as a template fills them in.
// scripts/generate-node-catalogue.mjs puts node-<page>-light.webp on the page.

type Parts = { nodes: any[]; connections: any[] };
const SAMPLES: Record<string, string> = {
	YOUR_API_ADDRESS: 'https://api.kopikilas.example/products',
	YOUR_CHANNEL_NAME: 'sales',
	YOUR_DRIVE_FOLDER_ID: '1kopikilas-videos',
	YOUR_FEED_ADDRESS: 'https://news.example.com/feed.xml',
	YOUR_RECIPIENT_EMAIL: 'owner@kopikilas.example',
	YOUR_REPOSITORY_NAME: 'shop',
	YOUR_REPOSITORY_OWNER: 'kopikilas',
	YOUR_SENDER_EMAIL: 'Kopi Kilas <hello@kopikilas.example>',
	YOUR_SPREADSHEET_ID: '1kopikilas-leads-2027',
	YOUR_TELEGRAM_CHAT_ID: '-100200300'
};
const template = (file: string): Parts => {
	const document = JSON.parse(readFileSync(new URL(`../../examples/templates/${file}.json`, import.meta.url), 'utf-8').replace(/YOUR_[A-Z_]+/g, (name) => SAMPLES[name] ?? 'sample'));
	return document.workflow ?? document;
};

type Login = [type: string, name: string, values: Record<string, unknown>];
const google = (type: string, name: string): Login => [type, name, { clientId: '1234567890-sample.apps.googleusercontent.com', clientSecret: 'sample' }];
const TELEGRAM: Login = ['telegramApi', 'Shop bot', { accessToken: '123:sample' }];
const OPENAI: Login = ['openAiApi', 'OpenAI', { apiKey: 'sk-sample' }];

const FROM_A_TEMPLATE: [page: string, file: string, name: string, login?: Login][] = [
	['google-sheets', 'lead-form-to-sheets-email-telegram', 'Add to Sheets', google('googleSheetsOAuth2Api', 'Google Sheets')],
	['google-calendar', 'time-off-requests', 'Add to calendar', google('googleCalendarOAuth2Api', 'Google Calendar')],
	['google-drive', 'google-drive-to-youtube', 'Download video', google('googleDriveOAuth2Api', 'Google Drive')],
	['google-drive-trigger', 'google-drive-to-youtube', 'New video in Drive', google('googleDriveOAuth2Api', 'Google Drive')],
	['google-tasks', 'voice-notes-to-google-tasks', 'Add task', google('googleTasksOAuth2Api', 'Google Tasks')],
	['gmail', 'sort-gmail-and-draft-replies', 'Save draft', google('gmailOAuth2', 'Gmail')],
	['gmail-trigger', 'sort-gmail-and-draft-replies', 'New email', google('gmailOAuth2', 'Gmail')],
	['telegram', 'lead-form-to-sheets-email-telegram', 'Tell sales', TELEGRAM],
	['telegram-trigger', 'order-status-on-telegram', 'Customer message', TELEGRAM],
	['slack', 'score-leads-with-ai', 'Tell sales', ['slackApi', 'Slack', { accessToken: 'xoxb-sample' }]],
	['whatsapp-business-cloud', 'answer-whatsapp-with-ai', 'Send answer', ['whatsAppApi', 'WhatsApp', { accessToken: 'sample', businessAccountId: '100200300' }]],
	['github', 'label-github-issues', 'Get issues', ['githubApi', 'GitHub', { accessToken: 'sample' }]],
	['send-email', 'lead-form-to-sheets-email-telegram', 'Reply by email', ['smtp', 'Shop mail', { host: 'mail.kopikilas.example', port: '465', user: 'hello@kopikilas.example', password: 'sample' }]],
	['postgresql', 'api-to-postgresql', 'Save to PostgreSQL', ['postgres', 'Shop database', { host: 'db.kopikilas.example', database: 'shop', user: 'kilasflow', password: 'sample' }]],
	['http-request', 'api-to-postgresql', 'Read API'],
	['form', 'lead-form-to-sheets-email-telegram', 'Contact form'],
	['schedule', 'follow-up-quiet-leads', 'Working days at 9 am'],
	['if', 'approve-expenses-on-telegram', 'Above the limit?'],
	['filter', 'content-calendar-google-sheets-tebar', 'Ready for today'],
	['wait', 'one-video-to-tiktok-reels-shorts-tebar', 'Wait 5 minutes'],
	['respond-to-webhook', 'product-api', 'Answer one'],
	['simple-memory', 'refund-assistant-with-approval', 'Memory'],
	['human-review', 'refund-assistant-with-approval', 'Approve first'],
	['ai-agent-tool', 'research-team-of-agents', 'Researcher'],
	['basic-llm-chain', 'daily-threads-post', 'Write post'],
	['structured-output-parser', 'invoice-pdf-to-sheets', 'Answer format'],
	['text-classifier', 'sort-gmail-and-draft-replies', 'Sort email'],
	['openai', 'voice-notes-to-google-tasks', 'Turn into text', OPENAI],
	['vector-store', 'chatbot-from-your-documents', 'Store document'],
	['extract-from-file', 'invoice-pdf-to-sheets', 'Read PDF text'],
	['convert-to-file', 'daily-sales-report-excel', 'Make Excel file'],
	['rss-read', 'morning-news-on-telegram', 'Read feed'],
	['remove-duplicates', 'label-github-issues', 'Not handled yet'],
	['split-out', 'api-to-postgresql', 'One per product'],
	['aggregate', 'low-stock-alert', 'Make one list']
];

async function settings({ app, page }: { app: App; page: App['page'] }, name: string, document: ReturnType<typeof flow>, id: string) {
	await page.setViewportSize({ width: 1200, height: 900 });
	// What a connected spreadsheet answers.
	const mapped = ['date', 'name', 'email', 'request'].map((id) => ({ id, displayName: id, type: 'string', canBeUsedToMatch: true }));
	await page.route('**/node-types/kilasflow.googleSheets/load-schema', (route) => route.fulfill({ json: { fields: mapped } }));
	await app.open(document);
	await tile(page, id).click();
	await expect(panel(page)).toBeVisible();
	await shoot(page, `node-${name}`, { of: await snug(panel(page), { most: 660 }), pad: 0 });
}

for (const [name, file, title, login] of FROM_A_TEMPLATE) {
	test(`node ${name}`, async ({ app, page }) => {
		const { nodes, connections } = template(file);
		const one = nodes.find((candidate) => candidate.name === title);
		if (!one) throw new Error(`no node ${title} in ${file}`);
		if (login) one.credentials = { [login[0]]: (await app.credential(login[1], login[0], login[2])).id };
		await settings({ app, page }, name, flow('Sample', nodes, connections), one.id);
	});
}

const start = node('start', 'Manual Trigger', 'manual', 0, 0);
const COUNT = `const totals = {};
for (const item of $input.all()) {
  const { customer, total } = item.json;
  totals[customer] = (totals[customer] ?? 0) + total;
}
return Object.entries(totals).map(([customer, total]) => ({ json: { customer, total } }));`;
const rule = (outputKey: string, value: string) => ({
	outputKey,
	conditions: { combinator: 'and', conditions: [{ leftValue: expr('{{ $json.status }}'), operator: { type: 'string', operation: 'equals' }, rightValue: value }] }
});

test('node webhook', ({ app, page }) => settings({ app, page }, 'webhook', flow('Orders', [node('one', 'New order', 'webhook', 0, 0, { path: 'orders', httpMethod: 'POST', responseMode: 'lastNode' })]), 'one'));
test('node set', ({ app, page }) =>
	settings(
		{ app, page },
		'set',
		flow('Orders', [start, node('one', 'Write message', 'set', 240, 0, { include: 'none', ...fields(['customer', 'string', expr('{{ $json.customer }}')], ['text', 'string', expr('{{ $json.customer }} ordered {{ $json.item }}')]) })], [wire('start', 'one')]),
		'one'
	));
test('node switch', ({ app, page }) => settings({ app, page }, 'switch', flow('Orders', [start, node('one', 'By status', 'switch', 240, 0, { rules: [rule('Paid', 'paid'), rule('Open', 'open')], fallbackOutput: 'extra' })], [wire('start', 'one')]), 'one'));
test('node loop over items', ({ app, page }) => settings({ app, page }, 'loop-over-items', flow('Orders', [start, node('one', 'Loop Over Items', 'loop', 240, 0, { batchSize: 10 })], [wire('start', 'one')]), 'one'));
test('node merge', ({ app, page }) => settings({ app, page }, 'merge', flow('Orders', [start, node('one', 'Merge', 'merge', 240, 0)], [wire('start', 'one')]), 'one'));
test('node code', async ({ app, page }) => {
	const load = node('load', 'Load orders', 'jsCode', 240, 0, { jsCode: `return ${JSON.stringify(ORDERS.map((json) => ({ json })))};` });
	await settings({ app, page }, 'code-javascript', flow('Orders', [start, load, node('one', 'Total per customer', 'jsCode', 480, 0, { jsCode: COUNT })], [wire('start', 'load'), wire('load', 'one')]), 'one');
});
