---
id: FEAT-35bf3e
title: 'Design: storyboard ''Workflows in MitraChat'' (overview, one scenario) in the MitraChat Figma file'
status: doing
priority: high
labels:
    - design
    - figma
    - mitrachat
parent: EPIC-g2xm4b
phase: p1
created: "2026-12-07T03:07:51Z"
updated: "2026-12-07T07:57:33Z"
---

# Description

Storyboard spec for "Workflows in MitraChat, run by KilasFlow". This is phase 1 of the mitrachat-design storyboard playbook. The board is drawn from this ticket. Figma file `cGvFQIjf6D3BDigBZCkYbg`, new page `Storyboard workflows (KilasFlow)`. No other page is changed.

The spec is in this repository because the MitraChat checkout is on `feat/revamp-mitralink` and must hold only that epic (MitraChat session, 2026-12-07). The owner decides later if a copy goes to MitraChat `docs/plans/kilasflow-workflows/storyboard.md`.

## Decisions (owner, 2026-12-07)

1. Round one is an overview: one scenario, main path only, no edge-case branches.
2. The editor page is full screen. The MitraChat sidebar is hidden. A slim MitraChat bar stays: back, workflow name, status badge, Active switch.
3. The embedded editor is drawn in a light theme that matches MitraChat. KilasFlow does not have this today (the embed is dark only). The board marks it "belum ada di KilasFlow".
4. The agent answers conversations. A workflow does not take over a conversation. A workflow starts from an event or from an agent that calls it as a tool. There is no "Message received" trigger in round one.
5. Orchestrator default: the KilasFlow AI nodes are hidden from the node picker (outside MitraChat AI billing).
6. Orchestrator default: the product name is "Workflows". The KilasFlow brand does not show (white label).
7. Out of scope for round one: datastores, credentials, quotas, failed runs, expired session.

## Code facts

- Retired routes: `/dashboard/workflows`, `/dashboard/workflows/:id`, `/dashboard/workflows/executions` (MitraChat commit `4170520e0`). The old list had the columns Name, Status, Active, Nodes, Updated, Actions, plus search and a status filter.
- Sidebar: `apps/web/src/components/dashboard/dashboard-nav.config.ts`. Group `ai` holds AI agents, External tools, Plugins, Knowledge base. "Workflows" goes in group `ai`, after External tools.
- MitraChat events that exist: `order.paid`, `order.fulfilled`, `order.expired`, `contact.tagged`, `contact.updated`, `lead_funnel.stage.changed`, `conversation.handover.requested`.
- Embed branding today: `name`, `logoUrl`, `accent`, `hideRun`, `hideSave` (KilasFlow `docs/src/content/docs/guides/white-label.md`). No theme option.
- The embedded editor has its own execution history. A standalone embeddable history is FEAT-t58m89 (todo).
- Agent editor tabs in the revamp: General, Instructions, Knowledge Base, Capabilities, Evaluation. Tools show in Capabilities, section "Plugins & Tools", connected items only (owner rule 13).

## Personas

- Budi · pemilik toko (owner, dashboard). Agent: "Toko Mitra Support".
- Customer: Sari (WhatsApp).

## Scenario

| Id | Title (Indonesian) | Starts from | Ends with |
| --- | --- | --- | --- |
| W | Otomasi pertama dengan Workflows | Workspace with one agent, Midtrans connected, no workflow | Two workflows active, one used by the agent as a tool |

## State timeline

| Thing | W1 | W2-W3 | W4 | W5 | W6 | W7 |
| --- | --- | --- | --- | --- | --- | --- |
| Workflows | 0 | 1 draft | 1 active | 2 active | 2 active | 2 active |
| Runs of "Thank customer after payment" | 0 | 0 | 1 test | 1 test + 1 real | same | same |
| Order TM-1042 (Sari, Rp 185.000) | unpaid | unpaid | unpaid | paid 14:02 | paid 14:02 | paid |
| Agent tools from workflows | 0 | 0 | 0 | 0 | 0 | 1 on |

## Screens

| Id | Frame title | Trigger | Clone from | What changes | Values and their cause |
| --- | --- | --- | --- | --- | --- |
| W1 | Workflows (empty) | Sidebar "Workflows" | Shell + a list page capture | New sidebar entry, empty state with mascot, one primary button | No rows: Budi made nothing yet |
| W2 | Create workflow | W1 "Create workflow" | W1 + dialog | Dialog: Name, "Starts when" with three choices | Name typed here. Choice "An order is paid" selected |
| W3 | Editor (draft) | W2 "Create" | New full-screen frame | Slim bar + light canvas: "Order paid" then "Send message". Inspector open on "Send message" | Badge Draft, Active off: new workflow. Channel "WhatsApp · Toko Mitra": the workspace channel |
| W4 | Editor (tested and active) | W3 "Test" then Active switch | W3 | Success marks on the two nodes, Active on, badge Active, inspector closed | 1 test run: Budi pressed Test in W3 |
| W5 | Workflows (two active) | W4 back | W1 | Table with two rows | Row 1 last run "Succeeded · 14:02": Sari paid TM-1042 at 14:02. Row 2 "Check order status", starts "When an agent calls it", last run "No runs yet": caption says Budi made it the same way |
| W6 | Editor, Runs tab | W5 row 1 | W4 | Runs list (2 runs) and steps of the 14:02 run with the sent message | 14:02 run from TM-1042. 13:40 run is the test from W4 |
| W7 | Agent, Capabilities | AI agents, "Toko Mitra Support" | Agent editor capture (Capabilities) | Group "Workflows" in Plugins & Tools with one row, switch on | Only "Check order status" shows: it is the one workflow that starts from an agent call |

## Copy (English, sentence case)

| Where | String |
| --- | --- |
| Sidebar | Workflows |
| W1 title | Workflows |
| W1 empty title | Automate the routine work |
| W1 empty body | A workflow runs when something happens in your shop, or when your agent calls it. |
| Primary button | Create workflow |
| W2 title | Create workflow |
| W2 fields | Name · Starts when |
| W2 choices | An order is paid · A contact gets a tag · An agent calls it |
| W2 buttons | Cancel · Create |
| W2 name value | Thank customer after payment |
| Bar | Back · Draft / Active · Active (switch) |
| Editor buttons | Test · Save |
| Editor tabs | Editor · Runs |
| Node 1 | Order paid |
| Node 2 | Send message |
| Inspector fields | Channel · To · Message |
| Inspector values | WhatsApp · Toko Mitra / Customer of the order / "Terima kasih, {{ order.customer_name }}! Pembayaran pesanan {{ order.id }} sudah kami terima." |
| W4 toast | Workflow is active |
| W5 columns | Name · Starts when · Active · Last run · Updated |
| W5 row 2 | Check order status · When an agent calls it · No runs yet |
| W6 run rows | 14:02 · Succeeded · Order TM-1042 / 13:40 · Succeeded · Test |
| W6 sent message | Terima kasih, Sari! Pembayaran pesanan TM-1042 sudah kami terima. |
| W7 group | Workflows |
| W7 row | Check order status · Your agent sees it as check_order_status |

## Board annotations (Indonesian)

- Rule notes (max 4):
  1. "Agent yang membalas chat. Workflow jalan dari event atau dipanggil agent sebagai tool."
  2. "Editor = KilasFlow di dalam iframe, tanpa merek KilasFlow. Bar atas milik MitraChat."
  3. "Tema terang editor belum ada di KilasFlow (hari ini hanya gelap)."
  4. "Node AI KilasFlow disembunyikan: di luar billing AI MitraChat."
- Caption per screen: "<Id>  Judul" + "Langkah n · ...".
- End tag after W7.

# Acceptance Criteria

- [x] The seven full-size frames exist on the new page, named `<Id> - <Frame title>`.
- [x] The board section "Skenario W" has seven intact 0.5 thumbnails, captions, arrows, four rule notes and an End tag.
- [x] `scripts/figma/audit-board.js` returns `count: 0` for the new page.
- [x] The orchestrator reviewed the frames with tactile-design, ux-heuristics and ux-writing, and one fix round is done.
- [x] The verified Figma node ids are recorded in this ticket.

# Design (verified 2026-12-07 with a read-only script)

Figma file `cGvFQIjf6D3BDigBZCkYbg`, page `1295:2` "Storyboard workflows (KilasFlow)". Node ids change when a frame is built again: resolve by name before you cite one.

| Screen | Full-size frame | Board thumbnail |
| --- | --- | --- |
| W1 - Workflows (empty) | `1296:5` | `1299:1100` |
| W2 - Create workflow | `1296:261` | `1300:2993` |
| W3 - Editor (draft) | `1297:498` | `1300:2210` |
| W4 - Editor (tested and active) | `1297:600` | `1300:2267` |
| W5 - Workflows (two active) | `1298:584` | `1299:1265` |
| W6 - Editor, Runs tab | `1297:679` | `1300:2309` |
| W7 - Agent, Capabilities | `1298:887` | `1299:1392` |

Sections: board `1299:1083`, full-size `1295:3`. The audit returned `count: 0` (the tooltip checks were not run: the page has no tooltip).

## Changes from the spec after the review

- The slim bar has no status badge. The labelled "Active" switch shows the state. W4 has no toast.
- The W2 primary button is "Create workflow".
- The sidebar shows "Plugins & Tools" (the revamped navigation), so "Workflows" is after it.
- W5 has a search field and a "more" button for each row. Row 1 "Starts when" is "When an order is paid".
- W7 is a clone of plugins-board frame E3 and keeps its connected plugins. The caption names that start state.

## Gaps found

- Design system: `Shell/Sidebar` has no "Workflows" row (a local copy `1295:353` is on the page). No component exists for a canvas node, an edge, a table, a run row or a toast.
- KilasFlow: the embed has no light theme. The message field shows raw expressions (`{{ order.customer_name }}`); a friendlier variable picker is an open product question.

# Spec v2 (owner feedback, 2026-12-07, second round)

The owner rejected the host dialog that selects the trigger (W2): the trigger must be native in the workflow, as in n8n. Decisions 4 and 5 above are replaced. New decisions:

1. "Create workflow" opens the editor with an empty canvas and "Add first step". No dialog.
2. The node picker lists the MitraChat pack nodes (group "MitraChat") next to the built-in triggers (Manual, Schedule, Webhook, Form).
3. "Message received" is available, with a warning when an agent also answers on the channel.
4. AI nodes are visible (own API key). A MitraChat agent is a node. Each agent has a playful living icon, and its node shows that icon.
5. Runs have a quota for each plan. The plan number is not decided: draw `[NEED: plan limit]`.
6. The editor frames follow the real KilasFlow editor structure (`.github/assets/editor.png`): node picker as a right panel, node inspector, toolbar.
7. Orchestrator reading of "grokbot, dots, openbot": three avatar styles for agents (a bot face, a dot pattern, an outline bot). The owner confirms this on the board.

## Screens v2

| Id | Frame title | Trigger | Clone from | What changes |
| --- | --- | --- | --- | --- |
| W1 | Workflows (empty) | Sidebar | keep | none |
| W2 | Editor (choose a trigger) | W1 "Create workflow" | W3 | REPLACES the dialog. Name "Untitled workflow". Empty canvas with "Add first step". Right panel "What starts this workflow?" with search, group MitraChat (Message received, Order paid, Contact tagged, Agent calls this workflow) and group Core (Manually, On a schedule, Webhook, Form) |
| W3 | Editor (draft) | W2 "Order paid", then add "Send message" | keep | Name typed in the bar |
| W3b | Editor (message trigger warning) | W2 "Message received" | W3 | Trigger node "Message received" with a warning mark; inspector shows Channel and the notice "Toko Mitra Support also answers on this channel." |
| W4 | Editor (tested and active) | keep | keep | none |
| W5 | Workflows (three active) | W4 back | keep | Column "Starts when" becomes "Trigger". Third row "Daily low stock report · On a schedule · Today 08:00 Succeeded". Usage line: "3 runs this month · [NEED: plan limit]" |
| W6 | Editor, Runs tab | keep | keep | none |
| W8 | Editor (automation without a chat) | W5 row 3 | W4 | Five nodes: On a schedule (Every day 08:00) -> Google Sheets (Read rows) -> If (Stock under 5) -> Toko Mitra Support (agent node with the agent avatar, "Write a restock summary") -> Send message (To: Budi). Node picker closed |
| W7 | Agent, Capabilities | keep | keep | none |
| W9 | AI agents (living icons) | Sidebar "AI Agents" | The AI agents list capture | Only the avatar of each agent row changes: three agents, three avatar styles. All other controls stay |

State: W5 shows 3 runs (test 13:40, order 14:02, schedule 08:00). W8 workflow is made "dengan cara yang sama" (caption).

## Copy v2

| Where | String |
| --- | --- |
| W2 canvas | Add first step |
| W2 panel title | What starts this workflow? |
| W2 search | Search triggers |
| W3b notice | Toko Mitra Support also answers on this channel. |
| W5 usage | 3 runs this month · [NEED: plan limit] |
| W8 nodes | On a schedule · Google Sheets · If · Toko Mitra Support · Send message |
| W8 subtitles | Every day 08:00 · Read rows · Stock under 5 · Write a restock summary · To Budi |

## Rule notes v2 (Indonesian, max 4)

1. "Trigger dipilih di dalam editor, seperti n8n. MitraChat mendaftarkan event dan aksinya sebagai node (pack)."
2. "Workflow bisa jalan tanpa agent: jadwal, webhook, form, aplikasi lain."
3. "Belum ada di KilasFlow: tema terang, ikon node per agent, peringatan dari host."
4. "Kuota run per paket: angka belum diputuskan."

## Spec v2 addition (owner, 2026-12-07): AI agents list refresh

W9 is now "AI agents (before)", the unchanged capture as the reference. W10 is "AI agents (refreshed)": a design refresh of the MitraChat agents list (`apps/web/src/pages/AIAgents.tsx`).

- Each existing feature and field stays: search, status switch, model, knowledge bases, conversations, success rate, average response, edit, duplicate, turn on / off, delete, the plan-limit note, "Create agent".
- The living avatar is the identity of each agent, with an on / off state. The agent node in a workflow uses the same avatar.
- The list is designed for ten or more agents.
- The code for this refresh is MitraChat work. No MitraChat ticket exists yet.

# Design v2 (verified 2026-12-07 with a read-only script; replaces the id table above)

Page `1295:2`. Board section `1311:2277`, full-size section `1295:3`. The audit returned `count: 0` for 11 frames.

| Screen | Full-size frame | Board thumbnail |
| --- | --- | --- |
| W1 - Workflows (empty) | `1296:5` | `1311:2294` |
| W2 - Editor (choose a trigger) | `1308:2158` | `1311:2310` |
| W3 - Editor (draft) | `1297:498` | `1311:2400` |
| W3b - Editor (message trigger warning) | `1308:2311` | `1311:2966` |
| W4 - Editor (tested and active) | `1297:600` | `1311:2460` |
| W5 - Workflows (three active) | `1298:584` | `1312:2451` |
| W6 - Editor, Runs tab | `1297:679` | `1311:2580` |
| W8 - Editor (automation without a chat) | `1308:2392` | `1311:2649` |
| W7 - Agent, Capabilities | `1298:887` | `1311:2716` |
| W9 - AI agents (before) | `1309:2029` | `1311:2880` |
| W10 - AI agents (refreshed) | `1309:2030` | `1312:3120` |

Avatar components (local, 32 px): bot face `1306:2226`, dot pattern `1306:2231`, outline bot `1306:2242`.

Open items:
- The owner confirms the three avatar styles (the orchestrator's reading of "grokbot, dots, openbot").
- W10: "Sales Assistant", "Order Tracker" and all figures are example data. The plan-limit note shows only at the limit and is not drawn. Numeric columns do not use tabular figures (no such text style in the design system).
- W5: the plan run limit is `[NEED: plan limit]`.
- W2 picker descriptions and the W3b values are the designer's copy, not approved copy.

# Spec v3 (owner, 2026-12-07, third round): node settings and three use cases

The owner accepted the v2 board and asked for the fields and settings of each node, with use cases that clients will probably use, and a custom tool that an agent calls.

## Code facts (KilasFlow `docs/src/content/docs/reference/node-catalogue.md`)

- `kilasflow.schedule`: `rule` (several intervals on one trigger, with a time zone).
- `kilasflow.formTrigger`: `formTitle`, `formDescription`, `formFields` (one row for each field), `responseMode`, `authentication`. The public URL is made at activation.
- `kilasflow.httpRequest`: `method`, `url`, `sendQuery`, `sendHeaders`, `sendBody`, `bodyType`, credential.
- `kilasflow.if`: `conditions`.
- `kilasflow.googleSheets`: sign-in OAuth2, `operation` (read, append, append or update, update, delete, clear), `documentId`, `sheetName`, `filtersUI`.
- `kilasflow.hostEvent`: ONE trigger node with `events` (multi-select from the pack event catalogue) and `triggerFilter`. The picker rows "Order paid", "Contact tagged" in W2 are entries that put this node on the canvas with one event selected. KilasFlow does not have such picker entries today (gap, noted in FEAT-35y02d).
- `kilasflow.executeWorkflowTrigger`: `workflowInputs` (the fields a caller sends).
- The MitraChat pack nodes (Agent calls this workflow, Return to agent, Send message, Create contact, MitraChat agent) do not exist. Their fields below are a proposal for FEAT-35y02d and FEAT-ghaexv.

## Scenarios (after W, same workspace state)

| Id | Title (Indonesian) | Starts from | Ends with |
| --- | --- | --- | --- |
| T | Tool buatan sendiri untuk agent | End of W ("Check order status" exists, no steps yet) | The agent answers a customer with data from the workflow |
| L | Lead dari form masuk ke kontak dan WhatsApp | End of W | A new contact with a tag gets a welcome message |
| R | Laporan stok harian: isi tiap node | W8 | Each node of W8 is shown with its settings |

## Screens (each is the full-screen editor with ONE node selected and its inspector open, unless noted)

| Id | Frame title | Selected node | Inspector fields and values |
| --- | --- | --- | --- |
| T1 | Tool trigger settings | Agent calls this workflow | Tool name: Check order status (helper: Your agent sees it as check_order_status) · When to use it: "Use when a customer asks where an order is." · Inputs (rows): order_id · Text · Required · "The order number, for example TM-1042" · link "Add input" |
| T2 | HTTP request settings | HTTP Request | Method: GET · URL: https://erp.tokomitra.id/orders/{{ order_id }} · Authentication: Header auth · Credential: Toko Mitra ERP · Send query: off · Send headers: off |
| T3 | Return to agent settings | Return to agent | Fields (rows): status = {{ $json.status }} · courier = {{ $json.courier }} · eta = {{ $json.eta }} · link "Add field" |
| T4 | Test the tool | HTTP Request, after Test | Test dialog or panel "Test input": order_id = TM-1042. Canvas shows success marks. Inspector shows tabs Settings / Output; Output is a small table: status Shipped · courier JNE · eta 9 Dec |
| T5 | Agent uses the tool (simulator) | none: clone of W7 | Simulator chat only changes: Sari: "Pesanan TM-1042 sudah sampai mana kak?" · chip "Used Check order status" · Agent: "Pesanan TM-1042 sudah dikirim lewat JNE, perkiraan tiba 9 Des ya kak." |
| L1 | Form trigger settings | Form | Form title: Daftar reseller · Fields (rows): Nama · Text · Required / Nomor WhatsApp · Phone · Required / Kota · Text · link "Add field" · Form link: shown after you turn the workflow on |
| L2 | Form page (not MitraChat) | none: the public form page, 1440 frame with a centred 440 column | Title Daftar reseller, three fields filled (Rina, 0812-5550-142, Malang), button "Kirim". Board label: "bukan MitraChat" |
| L3 | Create contact settings | Create contact | Name: {{ Nama }} · Phone: {{ Nomor WhatsApp }} · Tags: reseller-lead |
| L4 | Send message settings | Send message | Channel: WhatsApp · Toko Mitra · To: The new contact · Message: "Halo {{ Nama }}, terima kasih sudah mendaftar reseller Toko Mitra. Tim kami segera menghubungi kamu." |
| R1 | Schedule settings | On a schedule | Runs: Every day · At: 08:00 · Time zone: Asia/Jakarta · link "Add another time" |
| R2 | Google Sheets settings | Google Sheets | Account: budi@tokomitra.id · Action: Read rows · Spreadsheet: Stok Toko Mitra · Sheet: Stok |
| R3 | If settings | If | Condition row: stock · is less than · 5 · link "Add condition". The canvas shows the true output joined and the false output free |
| R4 | Agent node settings | Toko Mitra Support | Agent: Toko Mitra Support (select with the avatar) · Task: "Write a short restock summary from these rows." · Input: All rows from If |

Canvas for T: Agent calls this workflow -> HTTP Request -> Return to agent. Canvas for L: Form -> Create contact -> Send message. Canvas for R: the W8 canvas.

Values and causes: TM-1042, Sari, JNE come from the W scenario (order paid 14:02). Rina is the first form visitor. "Toko Mitra ERP" is the credential that Budi saved before (rule note). `budi@tokomitra.id` is the signed-in user in the sidebar.

## Rule notes (Indonesian, one or two for each scenario)

- T: "Agent membaca 'Tool name' dan 'When to use it' untuk memutuskan kapan memanggil workflow." / "Isian node MitraChat di sini adalah usulan, belum ada di pack."
- L: "Form berjalan di luar MitraChat. Tautannya muncul setelah workflow aktif."
- R: "Isian mengikuti node KilasFlow asli: Schedule, Google Sheets, If."

## Inspector rules

- One field pattern in all frames: label above, well field, helper as one meta line at most. Rows (inputs, fields, conditions) use one compact row pattern.
- English, sentence case. Expressions show as written (`{{ }}`).
- Advanced or seldom-used settings are not drawn. One collapsed "More options" line stands for them where the real node has many.

# Design v3 (verified 2026-12-07 with a read-only script)

Page `1295:2`: 24 full-size frames in `1295:3`, 24 thumbnails, audit `count: 0`. Board sections: W `1311:2277`, T `1319:3340`, L `1319:3776`, R `1319:3994`.

| Screen | Full-size frame | | Screen | Full-size frame |
| --- | --- | --- | --- | --- |
| T1 - Tool trigger settings | `1318:2449` | | L3 - Create contact settings | `1318:3123` |
| T2 - HTTP request settings | `1318:2611` | | L4 - Send message settings | `1318:3247` |
| T3 - Return to agent settings | `1318:2740` | | R1 - Schedule settings | `1318:3374` |
| T4 - Test the tool | `1318:2848` | | R2 - Google Sheets settings | `1318:3545` |
| T5 - Agent uses the tool (simulator) | `1318:3950` | | R3 - If settings | `1318:3683` |
| L1 - Form trigger settings | `1318:3012` | | R4 - Agent node settings | `1318:3832` |
| L2 - Form page (not MitraChat) | `1318:4338` | | | |

Thumbnail ids change at each re-sync: resolve them by name. The inspector kit is eight local components at x -2000 (Field `1316:2402`, Select `1316:2414`, Switch row `1316:2419`, Compact row `1316:2429`, Add link `1316:2435`, tabs `1316:2440`, Output table `1316:2452`, More options `1316:2457`).

Notes:
- The R frames show the canvas at 74 % zoom so that the five nodes fit next to the inspector.
- The workflow name "Reseller form leads" and the node subtitles are the designer's copy.
- The orchestrator read T1, T2, T4, L1, R3 and R4. The designer read the other frames and the three board sections.

# Spec v4 (owner, 2026-12-07, fourth round; the owner is away and asked the orchestrator to decide as Product Owner)

The owner accepted the avatars and asked for: avatars that are more interactive, alive and playful; avatar customisation in the agent detail; a harder scenario; and KilasFlow data tables as a menu in MitraChat.

## PO decisions (orchestrator, for owner review)

1. An avatar is built from parts: shape, colour, face, accessory. A new agent gets a default from its name, so no two agents look the same before any customisation.
2. An avatar has states: idle (blink, slow breathing), thinking, talking, sleeping (agent off), needs attention (error or warning). On hover it looks at the pointer. Motion uses transform and opacity only, 150 to 300 ms, and a static frame for reduced motion. The parts are MitraChat's own SVG, not a third-party avatar set (the licences of such sets differ for each style).
3. The avatar is customised in the agent editor, General tab: a "Customize" popover with the four part pickers and "Shuffle".
4. "Data tables" is a MitraChat menu in group AI & automation, after Workflows. It is a native MitraChat page on the KilasFlow datastore API (list, rows, CSV import and export), not an iframe. Workflows and agent tools read and write the same tables.
5. Column types on the board: Text, Number, Yes / no, Date. The exact set depends on FEAT-z90r5a.
6. The harder scenario is a stock waitlist: an agent tool writes to a data table; a second workflow reads the table when stock returns, sends messages, waits one day, and follows up. It includes a waiting run and a failed step.

## Research (web, 2026-12-07)

- Assistant avatars commonly use a state set of idle, listening, thinking, speaking and asleep, with success and error states that are easy to tell apart, driven by a state machine (Rive is the common tool).
- Idle variety (blink, small smile) is what makes an avatar feel present. Hover and click reactions are used for play.
- A parts-based avatar (faces, mouths, antennas, side units) with a seed for a default and a randomise control is an established pattern (DiceBear "Bottts").
- Requests for such avatars ask for a reduced-motion setting.

## Code facts (KilasFlow node catalogue)

- `kilasflow.datastore`: `operation` insert, get, update, upsert, increment, delete, ifExists, ifNotExists; `dataTableId`; `columns` (automatic or manual mapping); `filters` with `match` any / all; `returnAll`.
- `kilasflow.wait`: `resume` (time interval, date, webhook, form), `amount`, `unit` (seconds to days). A wait of days is normal.
- `kilasflow.googleSheetsTrigger` exists. KilasFlow has no loop node in the catalogue: each row is an item and the next nodes run for each item.
- Datastore API scopes: `datastore:read` (rows, CSV export), `datastore:write` (insert, upsert, update, delete, CSV import).

## Scenarios

| Id | Title (Indonesian) | Starts from | Ends with |
| --- | --- | --- | --- |
| A | Avatar agent yang hidup dan bisa diatur | W10 | Budi changes the avatar of Toko Mitra Support |
| D | Data tables sebagai menu | End of W | An empty table "Waitlist" with four columns |
| X | Daftar tunggu stok (skenario sulit) | End of D | Customers on the waitlist get a restock message; one run waits, one step fails |

## Screens

| Id | Frame title | Type | Content |
| --- | --- | --- | --- |
| A1 | Avatar states and motion | Reference sheet, not a product screen (say so on the frame) | The three avatars redrawn more playful (bigger eyes, small antenna or ears, cheeks). A grid: rows = Bot, Dots, Buddy; columns = Idle, Thinking, Talking, Sleeping, Needs attention, Hover. Under each column one short motion note in English (for example "Blink every 4 to 6 s"). One line: "Reduced motion: static idle frame." A parts strip: 3 shapes, 6 colours, 4 faces, 4 accessories |
| A2 | Agent, General (customize avatar) | Clone of the agent editor General tab (resolve by name; same source family as W7) | Only the delta: a 64 px avatar next to the agent name with a "Customize" link; the popover is open: preview 96 px, rows Shape, Colour, Face, Accessory (chips), "Shuffle" (secondary), "Done" (primary) |
| D1 | Data tables (list) | Shell + table | Sidebar entry "Data tables" after Workflows. Columns Name, Rows, Used by, Updated. One row: Waitlist · 0 rows · Not used yet · Today 15:05. Primary "Create table" |
| D2 | Create table | D1 without the row + dialog | Name: Waitlist. Columns (compact rows): contact_name · Text / phone · Text / product · Text / notified · Yes / no. "Add column". Buttons Cancel, "Create table" |
| D3 | Table detail (three rows) | Shell + grid | Title Waitlist, meta "3 rows · Used by 2 workflows". Toolbar: search, "Import CSV", "Export", primary "Add row". Grid with typed headers and 3 rows: Sari · 0812-5550-101 · Kemeja Flanel M · No / Dewi · 0812-5550-118 · Kemeja Flanel M · No / Andi · 0812-5550-127 · Tas Kanvas · No, plus Created column |
| X1 | Join waitlist (data table settings) | Editor, node selected | Canvas: Agent calls this workflow -> Data table (If row does not exist) -> Data table (Insert row) -> Return to agent. Selected: Insert row. Inspector: Table: Waitlist · Action: Insert row · Columns (rows): contact_name = {{ contact.name }} · phone = {{ contact.phone }} · product = {{ product }} · notified = No |
| X2 | Agent adds a customer to the waitlist (simulator) | Clone of T5 | Chat: Sari: "Kak, Kemeja Flanel ukuran M masih ada?" · chip "Used Check stock" is NOT drawn (no such tool); Agent: "Maaf kak, ukuran M sedang habis. Mau saya kabari kalau sudah ada lagi?" · Sari: "Boleh kak" · chip "Used Join waitlist" · Agent: "Siap, nanti saya kabari lewat WhatsApp ini ya kak." |
| X3 | Table detail after the chat | D3 | Same as D3 (this is where the three rows get their cause: Sari from X2, Dewi and Andi the same way). Draw D3 once and use it here: D3 is placed in scenario X as X3, and scenario D ends with the empty table instead |
| X4 | Restock alert (whole workflow) | Editor, canvas zoomed out, no inspector | Google Sheets trigger (Row updated · Stok) -> If (stock above 0) -> Data table (Get rows · product matches, notified is No) -> Send message -> Data table (Update row · notified = Yes) -> Wait (1 day) -> If (Ordered?) with false -> Add tag (restock-follow-up). True output of the last If is free |
| X5 | Get rows settings | X4 with the inspector | Selected: Data table (Get rows). Table: Waitlist · Action: Get rows · Match: All conditions · Conditions: product · equals · {{ $json.product }} / notified · equals · No · Return all rows: on |
| X6 | Wait settings | X4 with the inspector | Selected: Wait. Resume: After a time · Amount: 1 · Unit: Days |
| X7 | Runs: a waiting run | Runs tab (W6 pattern) | Run "Today 09:12 · Waiting". Steps with status: trigger Succeeded (Kemeja Flanel M, stock 12) · If Succeeded · Get rows Succeeded (2 rows) · Send message Succeeded (2 sent) · Update row Succeeded · Wait: Waiting, "Resumes tomorrow 09:12". The steps after Wait show as not started |
| X8 | Runs: a failed step | Runs tab | Run "Today 11:40 · Failed" (Tas Kanvas, 1 row: Andi). Send message: Failed. Message: "Message not sent. WhatsApp · Toko Mitra is disconnected. Reconnect the channel, then retry." Actions: "Open Channels" (link), "Retry run" (secondary) |

Scenario D frames are therefore D1 (list, empty state replaced by: no rows yet + primary), D2 (dialog), D3e "Table detail (empty)" with the four columns and an empty grid line "No rows yet. Add a row, import a CSV, or let a workflow write here." Name them D1, D2, D3. The three-row grid is X3.

Values and causes: Waitlist is created in D2. The rows come from X2. "Used by 2 workflows" = Join waitlist and Restock alert. Stock 12 comes from the Google Sheet "Stok Toko Mitra" (R2). Two messages = Sari and Dewi (Kemeja Flanel M). Andi waits for Tas Kanvas (X8).

## Rule notes (Indonesian)

- A: "Avatar punya keadaan: diam, berpikir, bicara, tidur, perlu perhatian. Gerak kecil dan cepat; ada versi tanpa gerak." / "Bagian avatar buatan MitraChat sendiri."
- D: "Data tables = fitur KilasFlow, tampil sebagai halaman MitraChat lewat API." / "Tabel yang sama dipakai workflow dan tool agent."
- X: "Dua workflow, satu tabel: agent menulis, workflow lain membaca." / "Tiap baris tabel diproses satu per satu, tanpa node loop." / "Wait menahan run berhari-hari tanpa memakai server."

# Design v4 (verified 2026-12-07 with a read-only script)

Page `1295:2`: 37 full-size frames in `1295:3`, 37 thumbnails, audit `count: 0`. New board sections: A `1333:6758`, D `1333:6999`, X `1333:7131`.

| Screen | Frame | | Screen | Frame |
| --- | --- | --- | --- | --- |
| A1 - Avatar states and motion | `1330:4551` | | X3 - Table detail after the chat | `1331:5961` |
| A2 - Agent, General (customize avatar) | `1330:4896` | | X4 - Restock alert (whole workflow) | `1332:6235` |
| D1 - Data tables (list) | `1331:5079` | | X5 - Get rows settings | `1332:6384` |
| D2 - Create table | `1331:5349` | | X6 - Wait settings | `1332:6632` |
| D3 - Table detail (empty) | `1331:5677` | | X7 - Runs: a waiting run | `1332:6835` |
| X1 - Join waitlist (data table settings) | `1332:6039` | | X8 - Runs: a failed step | `1332:6973` |
| X2 - Agent adds a customer to the waitlist | `1332:7136` | | | |

Avatar component sets with `State=` variants (local): Bot `1328:4361`, Dots `1328:4437`, Buddy `1328:4507`.

Open items for the owner:
- The PO decisions of Spec v4 need the owner's review.
- A2: the General tab fields (Agent name, Description, Agent status) are an assumption; the file has no revamped General tab frame. The popover has no "Done" button: changes apply at once.
- The agent header in W7, T5 and X2 still shows the old "AI" tile, not the living avatar (A2 shows it). Batch this with the next change.
- The board order of scenario D is D2, D1, D3.
- "Waiting" uses the warning tone (no tone for it in the design system).
- The orchestrator read A1, A2, X2, X3, X5 and X8. The designer read the other frames and the board sections.
- MitraChat work with no MitraChat ticket yet: the agents list refresh (W10), the avatar system and customiser (A1, A2), the Data tables menu (D, X3).

# Spec v5 (owner, 2026-12-07, fifth round): avatar direction changed

The owner said that the round-four avatars (faces with a mouth, cheeks, antenna, ears) are too childish, and gave the reference https://bloub.vercel.app/ (MIT code, github.com/jeremy-prt/bloub). This is what "grokbot" meant.

## What the reference does (read on 2026-12-07)

- One solid shape with two small light eye marks. No mouth, no outline, no accessory.
- Customise: Shape (8: circle, pebble, squircle, capsule, triangle, hexagon, cloud, droplet), Expression (16, made only with the two eye marks), Colour (12, ink is the default).
- Animations: short loops of 1.6 to 3.4 s (idle, thinking, sleep, wink, wide eyes, alert, notification, orbit and more). The shape morphs between states.

## PO decisions (orchestrator, for owner review)

1. The avatar is one solid shape with two eye marks only. The mouth, cheeks, antenna, ears, outline style and accessories of round four are removed.
2. Parts: Shape (8), Colour (12, default Ink = the foreground token), Expression (8 to start: Neutral, Attentive, Happy, Curious, Proud, Shy, Unimpressed, Sleepy). "Face" and "Accessory" are removed from the customiser.
3. States use the eye marks and a small shape change: Idle (blink, slow breathing), Thinking (eyes up, one dot in orbit), Talking (shape pulses with the reply), Sleeping (eyes as two short lines, muted colour), Needs attention (wide eyes and a small alert dot), Hover (eyes follow the pointer).
4. The reference code is MIT, but its look recreates another company's bot avatar. MitraChat does not copy that look: MitraChat draws its own eye marks (upright, centred, slightly below the middle; not the tilted marks in the top right of the reference) and its own shape set. The principle (one shape, two marks, morph between states) is general.
5. The agent header in the agent editor (W7, T5, X2, A2) shows the avatar, not the "AI" tile.

## Screens that change

- Avatar component sets: redraw in place so that all instances update (W8, W10, R1 to R4, A1, A2).
- A1: grid rows = three example agents (Circle Ink, Squircle Teal, Pebble Orange), columns = the six states. Parts strip: 8 shapes, 12 colours, 8 expressions.
- A2: popover rows Shape (8 tiles), Expression (8 tiles), Colour (12 swatches), "Shuffle".
- W7, T5, X2: header avatar.

# Design v5 (2026-12-07, avatar round five)

Redrawn in place after the owner refused round four as too childish (reference: bloub, one solid shape with two eye marks):

- Avatar sets: Circle `1328:4361` (Ink), Squircle `1328:4437` (Teal), Pebble `1328:4507` (Orange).
- Shape parts `1339:9135` to `1339:9229`; expression parts `1339:9242` to `1339:9333`.
- Not yet done: the orchestrator's own read-only audit of round five (only the designer's count of 0 exists), and a full-size check of R1 to R4.

# Storyboard changes that the dogfood needs (2026-12-07, EPIC-vyjv20)

Not drawn yet. Each one waits for the ticket that decides it.

- A Publish step, or a "publish on save" model: the storyboard has only "Save" and "Active" (FEAT-7qyqv4).
- Editor frames in the MitraChat dark theme and with MitraChat neutrals: the frames are light only (FEAT-2yrjm2).
- The node settings in the storyboard are cleaner than the real editor; they are the target for FEAT-vyh8r4 and FEAT-9t0bgz.
- The MitraChat build tickets that use these frames: `FEAT-rj6218`, `FEAT-x2efas`, `FEAT-d71wjh` in the MitraChat repository.
