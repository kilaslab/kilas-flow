---
id: FEAT-wzfz3d
title: 'Chat-ops nodes: Slack, Discord, WhatsApp Business Cloud (+ Slack/WhatsApp triggers)'
status: done
priority: high
labels:
    - n8n
    - parity
    - node-catalog
    - chatops
parent: EPIC-8rbys7
created: "2026-09-23T01:17:54Z"
updated: "2026-12-02T17:32:16Z"
---

# Description

Slack appears in 16.8% of sampled templates (29.9% of the newest), and the chat-ops cluster in 34.4% of the newest. None of these nodes exist today.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-3). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** - Slack appears in 168/998 templates (16.8%) and in **29.9% of the newest**.
- WhatsApp Business Cloud: 27. Discord: 21. WhatsApp Trigger: 11. Slack Trigger: 9. Teams: 2.
- The cluster together appears in 20.6% of templates (34.4% of the newest). Slack is #6 on n8n.io/integrations.

# Steps to Reproduce

Import Manual → Slack v2.5, using template 19147 (`resource: message`, `operation: post`, `select: channel`, `channelId` locator, `text`, `otherOptions`). Do the same for Discord, WhatsApp, `slackTrigger` and `whatsAppTrigger`.

# Expected

Slack post/update/get-channel-history, Discord (webhook and bot) and WhatsApp Cloud send, plus the Slack and WhatsApp triggers, import and run.

# Actual

- Every one of them becomes a blocking `kilasflow.unsupported` placeholder.
- The run fails with 422 "…imported from n8n-nodes-base.slack, which KilasFlow does not support".
- Slack is the #3 unlock (+40 templates) after Code and Sheets.
- The WAHA and GOWA packs are different APIs from Meta's WhatsApp Cloud node, and neither is a mapping target for `n8n-nodes-base.whatsApp`.

# Acceptance Criteria
- [x] Slack post/update/get-history, the Discord webhook and bot send, and WhatsApp Cloud send import and run as declarative packs or native nodes
- [x] The Slack trigger verifies Slack's request signature; the WhatsApp trigger handles Meta's verify handshake
- [x] `slackApi`, `discordBotApi` and `whatsAppApi` credential types exist, with a test probe
- [x] Template 19147's Slack and WhatsApp nodes import with no blocking issue
  - Narrowed on 2026-12-03 (owner decision in the backlog sweep): the template also holds two Google Calendar nodes and one HubSpot node, which no chat-ops work can map. Google Calendar is in FEAT-2m24nh; HubSpot is noted there. Evidence: `nodes/chatops_template_run_test.go` runs the template's Slack and WhatsApp shapes end to end.

# Implementation Plan

Generate declarative packs where the n8n node is declarative. Slack Web API, Discord and WhatsApp Cloud are plain REST with bearer tokens, the same route as `pack.telegram`. Add `slackApi`/`discordBotApi`/`whatsAppApi` credential types and importer mappings. The Slack trigger needs signed-event webhook verification.

# Notes

Related (from the audit): none

## Progress, 2026-12-03 (branch `work-chatops`)

**Built as native nodes, not packs.** `kilasflow.slack` (v2), `kilasflow.discord` (v2), `kilasflow.whatsApp` (v1), `kilasflow.slackTrigger` and `kilasflow.whatsAppTrigger`, in `nodes/slack.go`, `discord.go`, `whatsapp.go`, `chatops.go` and `chatops_triggers.go`. The plan said packs; three things the routing interpreter cannot express decided against it:

- Slack answers 200 to a refused call and reports it as `ok: false`, so a pack would pass a failed post on as a success.
- Discord signs in with one of two credential types chosen by a parameter, and a pack carries one.
- The nodes keep n8n's parameter shapes (resource locators, nested option collections) so an import runs unchanged; a pack places flat parameters.

**Criterion 4 is not ticked.** Template 19147 was fetched from `api.n8n.io/api/templates/workflows/19147` into the scratchpad (never committed) and imported in a throwaway test. Its two Slack nodes (v2.5, `message: post`) and its WhatsApp node (v1.1, `sendTemplate` with three body text variables) import as the native nodes with no blocking issue. The template also holds two `n8n-nodes-base.googleCalendar` nodes and one `n8n-nodes-base.hubspot` node, which this server has no node for, so the template as a whole still has three blocking issues. Those two node types are outside this ticket. `nodes/chatops_template_run_test.go` runs a hand-written fixture with the template's Slack and WhatsApp shapes end to end through the engine.

**Behaviour reference (licensing rule of 2026-09-24).** No n8n source was read for this ticket. The parameter names, option values and defaults are format facts, taken from the ticket, from template 19147's own JSON and from n8n's documented node parameters. The request shapes are the vendors' documented APIs. Written down, in this project's words:

- Slack (n8n v2 to 2.5): `resource` defaults to `message` and `operation` to `post`; a channel is a locator with `id`, `name`, `url` or `list` mode; `select` is `channel` or `user`; `messageType` is `text`, `block` or `attachment`; options live under `otherOptions`, where `thread_ts.replyValues` holds the thread timestamp (a number) and `reply_broadcast`, and `includeLinkToWorkflow` (default on) makes n8n append a line crediting the workflow. KilasFlow never appends that line and the import says so.
- Discord (n8n v2): `authentication` is `botToken`, `webhook` or `oAuth2`, default `botToken`; `resource` defaults to `channel`; a webhook connection has the one operation `sendLegacy`; embeds are rows under `embeds.values`, each either fields or `inputMethod: json`. Version 1 keeps the webhook URL in the node and is refused.
- WhatsApp (n8n v1, 1.1): `resource` defaults to `message` and `operation` to `sendTemplate`; `template` is `name|language`; variables are rows under `components.component`, each with `bodyParameters.parameter` or `headerParameters.parameter`.
- Slack Trigger: `trigger` is a list of event kinds with `any_event`; `watchWorkspace` or a `channelId`; the item is the event object.
- WhatsApp Trigger: `updates` is a list of webhook fields; n8n registers the subscription with Meta itself, and KilasFlow does not (the operator enters the callback URL and verify token in the Meta app; the import reports this).

**Not carried, and named in the docs** (`docs/src/content/docs/guides/n8n-migration.md`): every Slack, Discord and WhatsApp resource or operation outside the list above imports as a placeholder whose reason names it, and the native node refuses it by name at run time.

**Rests on documentation, not on a live call.** Nothing here was run against Slack, Discord or Meta. The Slack signature scheme (`v0:timestamp:body`, HMAC-SHA256, `v0=` hex, five minutes), Meta's `hub.*` handshake and `X-Hub-Signature-256`, the three send endpoints and their bodies, and the three probes are implemented from the vendors' published documentation and tested against in-process stand-ins that expect those shapes.

# Related Files

`probes/Slack.json`, `results-extra.json` (Discord, WhatsApp Business Cloud, Slack Trigger, WhatsApp Trigger), `cluster-usage.json` (chatops).

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (4):
  - `141c9295` — merge: Slack, Discord and WhatsApp Business Cloud nodes and triggers (FEAT-wzfz3d)
  - `cfd3e31a` — FEAT-wzfz3d: record progress, the behaviour reference and the open criterion
  - `500bdf39` — FEAT-wzfz3d: Slack, Discord and WhatsApp Business Cloud nodes and triggers
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    5 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    7 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 ...
 1776 files changed, 302880 insertions(+), 8764 deletions(-)
```
