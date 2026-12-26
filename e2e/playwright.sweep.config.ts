import base from './playwright.config';
// Lab only: frames of the panels on a large canvas, alone on the runner.
export default { ...base, testMatch: ['**/motion-frames.spec.ts'], workers: 1, retries: 0, repeatEach: 4, reporter: [['line']] as const };
