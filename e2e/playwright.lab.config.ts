import base from './playwright.config';
export default { ...base, retries: 0, projects: [{ name: 'firefox', use: { browserName: 'firefox' } }, { name: 'webkit', use: { browserName: 'webkit' } }] };
