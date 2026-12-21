// The fixtures a public Chat Trigger needs: an instance that may reach a
// scripted model (its one admitted private endpoint), the model, and a second
// loopback origin to host pages that embed the widget. Shared by the hosted
// chat suite and its showcase scenes.
import { copyFile } from 'node:fs/promises';
import { test as base } from '@playwright/test';

import { startPageHost, startScriptedModel, type PageHost, type ScriptedModel } from '../helpers/chat';
import { startServer, type E2EServer } from '../helpers/server';

export const test = base.extend<{ model: ScriptedModel; kf: E2EServer; host: PageHost }>({
	model: async ({}, use) => {
		const model = await startScriptedModel();
		await use(model);
		await model.close();
	},
	kf: async ({ model }, use, testInfo) => {
		const server = await startServer({ stubEndpoint: model.endpoint });
		await use(server);
		if (testInfo.status !== testInfo.expectedStatus) {
			const snapshot = testInfo.outputPath(`kilasflow-${server.port}.log`);
			await copyFile(server.logPath, snapshot);
			await testInfo.attach('kilasflow-server-log', { path: snapshot, contentType: 'text/plain' });
		}
		await server.close();
	},
	host: async ({}, use) => {
		const host = await startPageHost();
		await use(host);
		await host.close();
	}
});

export { expect } from '@playwright/test';
