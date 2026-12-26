# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/embed-chat.spec.ts >> the embedded chat answers a question a run asks, with a token the host refreshed meanwhile
- Location: tests/embed-chat.spec.ts:40:1

# Error details

```
Error: expect(locator).toHaveCount(expected) failed

Locator:  locator('#e2e-frame').contentFrame().getByTestId('workflow-chat-messages').getByRole('link')
Expected: 0
Received: 2
Timeout:  10000ms

Call log:
  - Expect "toHaveCount" locator('#e2e-frame').contentFrame().getByTestId('workflow-chat-messages').getByRole('link') with timeout 10000ms
  - waiting for locator('#e2e-frame').contentFrame().getByTestId('workflow-chat-messages').getByRole('link')
    24 × locator resolved to 2 elements
       - unexpected value "2"

```

# Page snapshot

```yaml
- iframe [active] [ref=e2]:
  - /baseURI: http://127.0.0.1:27639/embed/wf_01a2b33e-8e6a-7087-bead-fb4c57005d6a
  - generic [ref=f1e2]:
    - main [ref=f1e4]:
      - region "Workflow editor" [ref=f1e5]:
        - generic [ref=f1e6]:
          - generic [ref=f1e7]:
            - button "Add step" [ref=f1e8]
            - button "Undo" [disabled] [ref=f1e11]
            - button "Redo" [disabled] [ref=f1e13]
            - button "Save" [disabled] [ref=f1e15]
            - button "Test run" [ref=f1e18]
            - button "History" [ref=f1e21]
            - button "Keyboard shortcuts" [ref=f1e23]
          - generic [ref=f1e25]: All changes saved
        - paragraph [ref=f1e27]
        - paragraph [ref=f1e28]
        - generic [ref=f1e30]:
          - generic [ref=f1e31]:
            - application [ref=f1e32]:
              - generic [ref=f1e34]:
                - generic:
                  - generic:
                    - img:
                      - group "When chat message received main to Ask size main"
                    - img:
                      - group "Ask size main to Confirm main"
                  - generic:
                    - generic [ref=f1e35]: 1 item
                    - generic [ref=f1e36]: 1 item
                  - generic:
                    - group "When chat message received" [ref=f1e37]:
                      - generic [ref=f1e38]:
                        - button "Open chat"
                        - img "Succeeded, 1 item" [ref=f1e42]:
                          - generic [ref=f1e44]: "1"
                        - generic:
                          - paragraph: When chat message received
                        - button "When chat message received output main" [ref=f1e45]
                    - group "Ask size" [ref=f1e47]:
                      - generic [ref=f1e48]:
                        - img "Succeeded, 1 item" [ref=f1e52]:
                          - generic [ref=f1e54]: "1"
                        - generic:
                          - paragraph: Ask size
                        - button "Ask size input main" [ref=f1e55]
                        - button "Ask size output main" [ref=f1e57]
                    - group "Confirm" [ref=f1e59]:
                      - generic [ref=f1e60]:
                        - img "Succeeded, 1 item" [ref=f1e64]:
                          - generic [ref=f1e66]: "1"
                        - generic:
                          - paragraph: Confirm
                        - button "Confirm input main" [ref=f1e67]
                        - button "Confirm output main" [ref=f1e69]
                        - button "Add a step after Confirm" [ref=f1e71]
              - link "Svelte Flow attribution" [ref=f1e74] [cursor=pointer]:
                - /url: https://svelteflow.dev/?utm_source=attribution
                - text: Svelte Flow
              - generic "Control Panel" [ref=f1e76]:
                - button "Zoom In" [ref=f1e77] [cursor=pointer]
                - button "Zoom Out" [ref=f1e79] [cursor=pointer]
                - button "Fit View" [ref=f1e81] [cursor=pointer]
                - button "Tidy up" [ref=f1e83] [cursor=pointer]
            - button "Hide chat" [expanded] [ref=f1e85]
            - generic:
              - generic:
                - status:
                  - generic [ref=f1e87]:
                    - paragraph [ref=f1e89]: Run succeeded.
                    - button "Dismiss" [ref=f1e90]
          - region "Chat and logs" [ref=f1e92]:
            - separator "Resize the panel" [ref=f1e93]
            - generic [ref=f1e94]:
              - generic [ref=f1e95]:
                - button "Chat" [ref=f1e96]
                - button "Session 03499…, copy the full session ID" [ref=f1e99]:
                  - generic [ref=f1e100]: Session 03499…
                - button "Reset session" [ref=f1e101]
              - generic [ref=f1e103]:
                - button "Logs" [ref=f1e104]
                - button "Chat and logs" [expanded] [ref=f1e107]
            - generic [ref=f1e109]:
              - region "Chat" [ref=f1e111]:
                - generic [ref=f1e113]:
                  - group "You" [ref=f1e114]:
                    - group "Message actions" [ref=f1e115]:
                      - button "Send again" [ref=f1e116]
                      - button "Copy to input" [ref=f1e118]
                    - paragraph [ref=f1e120]: a shirt
                  - group "Answer" [ref=f1e121]:
                    - paragraph [ref=f1e124]: Which size?
                    - generic [ref=f1e125]:
                      - generic [ref=f1e126]: 1s
                      - generic [aria-hidden] [ref=f1e127]: ·
                      - button "Show in logs" [ref=f1e128]
                      - generic [aria-hidden] [ref=f1e129]: ·
                      - link "View execution" [ref=f1e130] [cursor=pointer]:
                        - /url: /executions/exec_01a2b33e-90b7-7719-ad7a-aba333188760
                      - group "Message actions" [ref=f1e132]:
                        - button "Copy" [ref=f1e133]
                  - group "You" [ref=f1e135]:
                    - group "Message actions" [ref=f1e136]:
                      - button "Send again" [ref=f1e137]
                      - button "Copy to input" [ref=f1e139]
                    - paragraph [ref=f1e141]: Large
                  - group "Answer" [ref=f1e142]:
                    - paragraph [ref=f1e145]: You picked Large.
                    - generic [ref=f1e146]:
                      - generic [ref=f1e147]: 0.1s
                      - generic [aria-hidden] [ref=f1e148]: ·
                      - button "Show in logs" [ref=f1e149]
                      - generic [aria-hidden] [ref=f1e150]: ·
                      - link "View execution" [ref=f1e151] [cursor=pointer]:
                        - /url: /executions/exec_01a2b33e-90b7-7719-ad7a-aba333188760
                      - group "Message actions" [ref=f1e153]:
                        - button "Copy" [ref=f1e154]
                - generic [ref=f1e156]:
                  - generic [ref=f1e157]:
                    - generic [ref=f1e158]: Type a message, or press ↑ for the previous one
                    - textbox "Type a message, or press ↑ for the previous one" [active] [ref=f1e159]
                    - button "Send" [disabled] [ref=f1e160]
                  - paragraph [ref=f1e162]: Enter to send · Shift+Enter for a new line
              - separator "Resize the chat" [ref=f1e163]
              - list "Steps of the run" [ref=f1e168]:
                - listitem [ref=f1e169]:
                  - 'button "Succeeded: When chat message received 0 ms" [ref=f1e170]':
                    - generic [ref=f1e172]: "Succeeded:"
                    - generic [ref=f1e175]: When chat message received
                    - generic [ref=f1e176]: 0 ms
                - listitem [ref=f1e177]:
                  - 'button "Succeeded: Ask size 0 ms" [ref=f1e178]':
                    - generic [ref=f1e180]: "Succeeded:"
                    - generic [ref=f1e183]: Ask size
                    - generic [ref=f1e184]: 0 ms
                - listitem [ref=f1e185]:
                  - 'button "Succeeded: Confirm 1 ms" [ref=f1e186]':
                    - generic [ref=f1e188]: "Succeeded:"
                    - generic [ref=f1e191]: Confirm
                    - generic [ref=f1e192]: 1 ms
    - region "Notifications alt+T"
```

# Test source

```ts
  1   | import type { Page } from '@playwright/test';
  2   | 
  3   | import { test, expect } from '../fixtures';
  4   | import { askingChatWorkflowDocument, createEmbedSession, createWorkflow } from '../helpers/seed';
  5   | 
  6   | // The Chat panel inside the embedded editor. canvas-chat-dock.spec.ts covers
  7   | // the panel itself; this is what an embed session changes: the question a
  8   | // Respond to Chat node asks is answered under the host's token, by the user
  9   | // the host named when it minted it, and by nobody else.
  10  | 
  11  | type HostEvent = { type: string; executionId?: string; status?: string; code?: string };
  12  | 
  13  | const hostEvents = (page: Page) => page.evaluate(() => (window as unknown as { __e2eEvents: HostEvent[] }).__e2eEvents);
  14  | 
  15  | async function openEditor(page: Page, options: { serverURL: string; hostURL: string; workflowId: string; session: { token: string; scopes: string[] } }) {
  16  | 	const query = new URLSearchParams({
  17  | 		server: options.serverURL,
  18  | 		workflow: options.workflowId,
  19  | 		token: options.session.token,
  20  | 		scopes: options.session.scopes.join(',')
  21  | 	});
  22  | 	await page.goto(`${options.hostURL}?${query.toString()}`);
  23  | 	const frame = page.frameLocator('#e2e-frame');
  24  | 	await frame.getByTestId('workflow-chat-button').click({ timeout: 30_000 });
  25  | 	const input = frame.getByTestId('workflow-chat-input');
  26  | 	const messages = frame.getByTestId('workflow-chat-messages');
  27  | 	return {
  28  | 		frame,
  29  | 		input,
  30  | 		answers: messages.locator('[data-role="assistant"]'),
  31  | 		errors: messages.locator('[data-role="error"]'),
  32  | 		waiting: frame.getByTestId('workflow-chat-waiting'),
  33  | 		say: async (text: string) => {
  34  | 			await input.fill(text);
  35  | 			await input.press('Enter');
  36  | 		}
  37  | 	};
  38  | }
  39  | 
  40  | test('the embedded chat answers a question a run asks, with a token the host refreshed meanwhile', async ({ page, server, stub }) => {
  41  | 	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Ask'));
  42  | 	const mint = () => createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, actor: { id: 'user-ada' } });
  43  | 	const first = await mint();
  44  | 	const replies: { token?: string; body: unknown }[] = [];
  45  | 	page.on('request', (request) => {
  46  | 		if (request.method() === 'POST' && request.url().endsWith('/chat-reply')) replies.push({ token: request.headers()['x-kilasflow-embed'], body: request.postDataJSON() });
  47  | 	});
  48  | 	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session: first });
  49  | 
  50  | 	await chat.say('a shirt');
  51  | 	await expect(chat.answers).toHaveCount(1, { timeout: 30_000 });
  52  | 	await expect(chat.answers.first()).toContainText('Which size?');
  53  | 	await expect(chat.waiting).toBeVisible();
  54  | 	// The run is paused, not over: the host is not told it finished.
  55  | 	expect((await hostEvents(page)).map((event) => event.type)).not.toContain('kilasflow:execution-finished');
  56  | 
  57  | 	// What the SDK's setSession posts. The editor is not reloaded, so the
  58  | 	// question is still on screen.
  59  | 	const second = await mint();
  60  | 	await page.evaluate(
  61  | 		({ session, workflowId, origin }) => {
  62  | 			const frame = document.getElementById('e2e-frame') as HTMLIFrameElement;
  63  | 			frame.contentWindow!.postMessage({ type: 'kilasflow:embed-session', token: session.token, workflowId, scopes: session.scopes, branding: {} }, origin);
  64  | 		},
  65  | 		{ session: second, workflowId: workflow.id, origin: new URL(server.baseURL).origin }
  66  | 	);
  67  | 	await expect(chat.waiting).toBeVisible();
  68  | 
  69  | 	await chat.say('Large');
  70  | 	await expect(chat.answers).toHaveCount(2, { timeout: 30_000 });
  71  | 	await expect(chat.answers.nth(1)).toContainText('You picked Large.');
  72  | 	await expect(chat.errors).toHaveCount(0);
  73  | 	// A reply leads to its logs in the frame, never to a page of the dashboard.
  74  | 	await expect(chat.frame.getByTestId('workflow-chat-show-run').last()).toBeVisible();
> 75  | 	await expect(chat.frame.getByTestId('workflow-chat-messages').getByRole('link')).toHaveCount(0);
      |                                                                                   ^ Error: expect(locator).toHaveCount(expected) failed
  76  | 	expect(replies).toHaveLength(1);
  77  | 	expect(replies[0].body).toMatchObject({ chatInput: 'Large' });
  78  | 	expect(replies[0].token).toBe(second.token);
  79  | 
  80  | 	// One run for the host: started once, finished once.
  81  | 	await expect
  82  | 		.poll(async () => (await hostEvents(page)).filter((event) => event.type === 'kilasflow:execution-finished').map((event) => event.status))
  83  | 		.toEqual(['succeeded']);
  84  | 	expect((await hostEvents(page)).filter((event) => event.type === 'kilasflow:execution-started')).toHaveLength(1);
  85  | });
  86  | 
  87  | test('an answer after the limit of its question starts a new run, and the host hears of no failure', async ({ page, server, stub }) => {
  88  | 	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Ask Limit', 5));
  89  | 	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, actor: { id: 'user-ada' } });
  90  | 	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session });
  91  | 
  92  | 	await chat.say('a shirt');
  93  | 	await expect(chat.answers).toHaveCount(1, { timeout: 30_000 });
  94  | 	await expect(chat.waiting).toBeVisible();
  95  | 	await expect(chat.waiting).toHaveCount(0, { timeout: 15_000 });
  96  | 
  97  | 	const refused = page.waitForResponse((response) => response.url().endsWith('/chat-reply'));
  98  | 	await chat.say('Large');
  99  | 	expect((await refused).status()).toBe(409);
  100 | 	await expect(chat.answers).toHaveCount(2, { timeout: 30_000 });
  101 | 	await expect(chat.answers.nth(1)).toContainText('Which size?');
  102 | 	const events = await hostEvents(page);
  103 | 	expect(events.filter((event) => event.type === 'kilasflow:execution-started')).toHaveLength(2);
  104 | 	expect(events.filter((event) => event.type === 'kilasflow:error')).toEqual([]);
  105 | });
  106 | 
  107 | test('Reset session tells the host that the waiting run ended', async ({ page, server, stub }) => {
  108 | 	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Reset'));
  109 | 	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, actor: { id: 'user-ada' } });
  110 | 	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session });
  111 | 
  112 | 	await chat.say('a shirt');
  113 | 	await expect(chat.waiting).toBeVisible({ timeout: 30_000 });
  114 | 	await chat.frame.getByTestId('workflow-chat-new').click();
  115 | 	await expect(chat.waiting).toHaveCount(0);
  116 | 	await expect
  117 | 		.poll(async () => (await hostEvents(page)).filter((event) => event.type === 'kilasflow:execution-finished').map((event) => event.status))
  118 | 		.toEqual(['cancelled']);
  119 | });
  120 | 
  121 | test('with no actor in the session the question is refused, and the chat says what the host has to do', async ({ page, server, stub }) => {
  122 | 	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Anonymous'));
  123 | 	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
  124 | 	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session });
  125 | 
  126 | 	await chat.say('a shirt');
  127 | 	await expect(chat.errors).toHaveCount(1, { timeout: 30_000 });
  128 | 	await expect(chat.errors.first()).toContainText('names no actor');
  129 | 	await expect(chat.waiting).toHaveCount(0);
  130 | });
  131 | 
```