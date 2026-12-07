---
id: FEAT-aj96x2
title: 'Host guides: correct the statements on embed theme and outbound notifications'
status: todo
priority: high
labels:
    - docs
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p1
created: "2026-12-07T05:18:57Z"
updated: "2026-12-07T07:57:32Z"
---

# Problem

Two host guides disagree with the code. A host developer who reads them builds the wrong thing. Found on 2026-12-07 when the orchestrator read the guides as a MitraChat developer (EPIC-g2xm4b).

1. `docs/src/content/docs/guides/white-label.md` says that the embedded editor is dark only and that `branding.theme` is "planned, not shipped". The SDK has `theme?: 'light' | 'dark' | 'system'` (`sdk/src/server.ts`) and the embed page applies it (`web/src/routes/embed/[id]/+page.svelte`, FEAT-yrnkz0).
2. `docs/src/content/docs/guides/saas-playbook.md` (section 11 and the go-live checklist) says "There are no outbound execution webhooks yet" and "the server will not tell you". `docs/src/content/docs/operate/notifications.md` documents signed outbound notifications for `execution.failed` and `workflow.deactivated`.

# Acceptance Criteria

- [ ] `white-label.md` documents `branding.theme` and removes it from "Not shipped yet".
- [ ] `saas-playbook.md` and `get-notified.md` point to tenant notifications as the first choice.
- [ ] A search of `docs/` for "not shipped", "planned" and "yet" finds no other statement that the code contradicts. List each one that was corrected.
- [ ] `make docs-build` passes.

# Related Files
- docs/src/content/docs/guides/white-label.md
- docs/src/content/docs/guides/saas-playbook.md
- docs/src/content/docs/guides/get-notified.md
