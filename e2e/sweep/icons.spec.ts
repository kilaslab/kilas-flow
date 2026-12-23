import { createWorkflow } from '../helpers/seed';
import { prepare, settle, shot, test } from './lib';
const T = ['rssFeedRead', 'rssFeedReadTrigger', 'emailSend', 'emailReadImap', 'informationExtractor', 'textClassifier', 'chainSummarization', 'sentimentAnalysis', 'chainRetrievalQa', 'retrieverVectorStore', 'openAi', 'googleGemini', 'facebookGraphApi', 'set', 'gmail'];
for (const theme of ['dark', 'light'] as const) test(`icons ${theme}`, async ({ page, server }) => {
	await prepare(page, { theme });
	const known = new Set(((await (await fetch(`${server.baseURL}/api/v1/node-types`)).json()).items ?? []).map((d: any) => d.type));
	const nodes = T.map((t) => `kilasflow.${t}`).filter((t) => known.size === 0 || known.has(t)).map((type, i) => ({ id: `n${i}`, name: type.slice(10), type, typeVersion: 1, position: { x: (i % 5) * 260, y: Math.floor(i / 5) * 200 }, parameters: {} }));
	const w = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Icons', settings: {}, connections: [], nodes });
	await page.goto(`${server.baseURL}/app/workflows/${w.id}`); await settle(page); await page.waitForTimeout(800);
	await shot(page, `${theme}/canvas`, { png: true });
	await page.getByRole('button', { name: 'Add step' }).click(); await page.keyboard.type('rss'); await page.waitForTimeout(600);
	await shot(page, `${theme}/picker`, { png: true });
});
