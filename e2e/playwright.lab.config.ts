import { defineConfig } from '@playwright/test';

import docs from './playwright.docs.config';

export default defineConfig({ ...docs, testDir: './lab', outputDir: '../lab-out/failures', retries: 0, timeout: 120_000, use: { ...docs.use, deviceScaleFactor: 1 } });
