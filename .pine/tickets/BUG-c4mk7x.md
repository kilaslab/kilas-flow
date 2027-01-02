---
id: BUG-c4mk7x
title: 'Gmail, Telegram and WhatsApp: the situations that n8n users meet'
status: done
priority: high
created: "2027-01-02T04:00:00Z"
updated: "2027-01-02T04:00:00Z"
---

# Description

The three services need a real account, so each situation that their users meet was gone through against a stand-in and the services' own documentation. What went wrong is fixed on this branch, one commit each:

- Gmail: a Reply-To without an address, answers without the sender, attachment rows at their default, mail scheduled for later, a clock that was set back, labels and headers by name, drafts and version 1 from n8n.
- Telegram: the trigger's restrictions written as a number or a list; options for protection, file names, audio and video.
- WhatsApp: Delete media from and to n8n.

Not here: WhatsApp's Send and Wait, Telegram's message drafts and rich messages.

# Acceptance Criteria
- [x] Every fix has a test that fails without it (`nodes/*_cases_test.go`, `packs/telegram/cases_test.go`, `internal/interop/n8n/*_cases_test.go`).
- [x] `go test ./nodes ./internal/interop/n8n ./packs/... ./internal/routing ./internal/nodepack ./internal/poller` passes.
