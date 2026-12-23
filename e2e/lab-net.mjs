import http from 'node:http'; import { execFile } from 'node:child_process'; import { promisify } from 'node:util'; import { chromium } from '@playwright/test';
const run = promisify(execFile);
const js = 'x'.repeat(200000);
const server = http.createServer((q, r) => { if (q.url === '/') { r.setHeader('content-type','text/html'); r.end(Array.from({length:30},(_, i)=>`<script src="/a${i}.js"></script>`).join('')); } else setTimeout(() => r.end('/*'+js+'*/'), 20); }).listen(0, '127.0.0.1');
await new Promise((ok) => server.on('listening', ok)); const url = `http://127.0.0.1:${server.address().port}/`;
await run('docker', ['pull', '-q', 'redis:8-alpine']);
const browser = await chromium.launch(); const page = await browser.newPage(); let changed = 0;
page.on('requestfailed', (q) => { if (/NETWORK_CHANGED/.test(q.failure()?.errorText)) changed++; });
for (const churn of [false, true]) {
  changed = 0; let loads = 0, broken = 0, cycles = 0, go = true;
  const churner = (async () => { while (go && churn) { const { stdout } = await run('docker', ['run', '-d', '--rm', 'redis:8-alpine']); await new Promise((r) => setTimeout(r, 1500)); await run('docker', ['rm', '-f', stdout.trim()]); await new Promise((r) => setTimeout(r, 1500)); cycles++; } })();
  const end = Date.now() + 60000;
  while (Date.now() < end) { const was = changed; await page.goto(url).catch(() => {}); loads++; if (changed > was) broken++; }
  go = false; await churner; console.log(`RESULT containers=${churn} cycles=${cycles} loads=${loads} broken=${broken} aborted_requests=${changed}`);
}
await browser.close(); server.close();
