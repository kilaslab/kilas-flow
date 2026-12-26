import base from './playwright.config';
// Lab only: the whole suite, once, on the branch with the fixes.
export default { ...base, workers: 3, retries: 1, reporter: [['line']] as const };
