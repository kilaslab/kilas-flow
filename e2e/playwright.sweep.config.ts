import base from './playwright.config';
// Lab only: the whole suite and the review's scenes. Two workers, as in CI.
export default { ...base, testDir: '.', testMatch: ['sweep/*.spec.ts', 'tests/**/*.spec.ts'], workers: 2, retries: 1 };
