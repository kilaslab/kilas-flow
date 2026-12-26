import base from './playwright.config';
// Lab only: the whole suite on every branch of the hunt together. Two workers, as in CI.
export default { ...base, workers: 2, retries: 1 };
