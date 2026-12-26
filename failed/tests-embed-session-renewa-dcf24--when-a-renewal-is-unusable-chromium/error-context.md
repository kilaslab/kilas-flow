# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/embed-session-renewal.spec.ts >> an editor opened with an ended session has everything once the host renews it, and keeps its edits when a renewal is unusable
- Location: tests/embed-session-renewal.spec.ts:26:1

# Error details

```
Error: POST /workflows: status 422, want 201 (body: {"$schema":"http://127.0.0.1:29462/api/schemas/ErrorModel.json","title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"message":"expected string","location":"body.nodes[1].credentials.httpHeaderAuth"}]}
)
```

# Test source

```ts
  1   | import { expect } from '@playwright/test';
  2   | 
  3   | // API seeding for end-to-end tests. Everything a test needs — workflows,
  4   | // credentials, schedules, runs, embed sessions — is created through the
  5   | // public REST API, the same surface a host application uses. Nothing writes
  6   | // GORM rows directly, so the seeders keep working when migrations change the
  7   | // schema.
  8   | //
  9   | // Authentication is off in the test instances (the product default), so every
  10  | // call is already scoped to the bootstrapped default tenant: there is no
  11  | // tenant endpoint to seed through and no login step to perform.
  12  | 
  13  | export interface SeedWorkflow {
  14  | 	id: string;
  15  | 	name: string;
  16  | }
  17  | 
  18  | async function api(baseURL: string, method: string, path: string, body?: unknown, wantStatus = 200): Promise<any> {
  19  | 	const response = await fetch(`${baseURL}/api/v1${path}`, {
  20  | 		method,
  21  | 		headers: { 'content-type': 'application/json' },
  22  | 		body: body === undefined ? undefined : JSON.stringify(body)
  23  | 	});
  24  | 	if (response.status !== wantStatus) {
> 25  | 		throw new Error(`${method} ${path}: status ${response.status}, want ${wantStatus} (body: ${await response.text()})`);
      |         ^ Error: POST /workflows: status 422, want 201 (body: {"$schema":"http://127.0.0.1:29462/api/schemas/ErrorModel.json","title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"message":"expected string","location":"body.nodes[1].credentials.httpHeaderAuth"}]}
  26  | 	}
  27  | 	if (response.status === 204) return null;
  28  | 	return response.json();
  29  | }
  30  | 
  31  | 
  32  | export function manualWorkflowDocument(name: string): Record<string, unknown> {
  33  | 	return {
  34  | 		schemaVersion: 1,
  35  | 		name,
  36  | 		nodes: [{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } }],
  37  | 		connections: [],
  38  | 		settings: {}
  39  | 	};
  40  | }
  41  | 
  42  | export function chatWorkflowDocument(name: string): Record<string, unknown> {
  43  | 	return {
  44  | 		schemaVersion: 1,
  45  | 		name,
  46  | 		nodes: [
  47  | 			{
  48  | 				id: 'chat',
  49  | 				name: 'When chat message received',
  50  | 				type: 'kilasflow.chatTrigger',
  51  | 				typeVersion: 1,
  52  | 				position: { x: 0, y: 0 }
  53  | 			},
  54  | 			{
  55  | 				id: 'set',
  56  | 				name: 'Reply',
  57  | 				type: 'kilasflow.set',
  58  | 				typeVersion: 1,
  59  | 				position: { x: 240, y: 0 },
  60  | 				parameters: {
  61  | 					assignments: { output: { mode: 'expression', value: '{{ $json.chatInput }}' } }
  62  | 				}
  63  | 			}
  64  | 		],
  65  | 		connections: [
  66  | 			{
  67  | 				id: 'c1',
  68  | 				kind: 'main',
  69  | 				source: { nodeId: 'chat', port: 'main' },
  70  | 				target: { nodeId: 'set', port: 'main' }
  71  | 			}
  72  | 		],
  73  | 		settings: {}
  74  | 	};
  75  | }
  76  | 
  77  | // A chat answered by Respond to Chat nodes (response mode responseNodes):
  78  | // one message before a step, one after. The Set node between them echoes the
  79  | // message as `output`, which a chat answered by its last node would show; the
  80  | // dock must show the two messages instead.
  81  | export function respondToChatWorkflowDocument(name: string): Record<string, unknown> {
  82  | 	const message = (value: string) => ({ mode: 'expression', value });
  83  | 	return {
  84  | 		schemaVersion: 1,
  85  | 		name,
  86  | 		nodes: [
  87  | 			{
  88  | 				id: 'chat',
  89  | 				name: 'When chat message received',
  90  | 				type: 'kilasflow.chatTrigger',
  91  | 				typeVersion: 1,
  92  | 				position: { x: 0, y: 0 },
  93  | 				parameters: { options: { responseMode: 'responseNodes' } }
  94  | 			},
  95  | 			{
  96  | 				id: 'ack',
  97  | 				name: 'Acknowledge',
  98  | 				type: 'kilasflow.respondToChat',
  99  | 				typeVersion: 1,
  100 | 				position: { x: 240, y: 0 },
  101 | 				parameters: { operation: 'send', message: message('Looking up {{ $json.chatInput }}…') }
  102 | 			},
  103 | 			{
  104 | 				id: 'set',
  105 | 				name: 'Work',
  106 | 				type: 'kilasflow.set',
  107 | 				typeVersion: 1,
  108 | 				position: { x: 480, y: 0 },
  109 | 				parameters: { assignments: { output: { mode: 'expression', value: 'last node: {{ $json.chatInput }}' } } }
  110 | 			},
  111 | 			{
  112 | 				id: 'answer',
  113 | 				name: 'Answer',
  114 | 				type: 'kilasflow.respondToChat',
  115 | 				typeVersion: 1,
  116 | 				position: { x: 720, y: 0 },
  117 | 				parameters: { operation: 'send', message: message('Found {{ $json.chatInput }}.') }
  118 | 			}
  119 | 		],
  120 | 		connections: [
  121 | 			{ id: 'c1', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'ack', port: 'main' } },
  122 | 			{ id: 'c2', kind: 'main', source: { nodeId: 'ack', port: 'main' }, target: { nodeId: 'set', port: 'main' } },
  123 | 			{ id: 'c3', kind: 'main', source: { nodeId: 'set', port: 'main' }, target: { nodeId: 'answer', port: 'main' } }
  124 | 		],
  125 | 		settings: {}
```