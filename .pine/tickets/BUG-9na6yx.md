---
id: BUG-9na6yx
title: A trigger ignores settings that it cannot read
status: done
priority: medium
created: "2027-01-01T17:33:21Z"
updated: "2027-01-01T17:36:34Z"
---

# Description

The settings of a Webhook, Form trigger or API Endpoint are read before a run exists. One that could not be read counted as not set, without a word:

- Response code, method, response mode, response headers or body as an expression: the webhook answered `200`, answered `GET` only, or left the header out.
- A response code of 99, 700 or `"201"` as text: `200`. One of 102 sent an interim answer and then a `200`.
- A header written as a number over the API: left out.
- A filter under *Only run when* with an operator that does not exist: every event was answered as filtered out, and the workflow never ran.

# Expected

Saving for use names the setting. Numbers as text and numeric headers work. A workflow that is active with such a setting goes on as it was.

# Acceptance Criteria
- [x] Failing tests first: `TestATriggerRefusesSettingsItWouldOnlyIgnore`, `TestWebhookImmediateAcknowledgementCarriesTheConfiguredAnswer`
- [x] Settings that the form does not show are not checked

# Related Files
- nodes/webhook.go
- nodes/apiendpoint.go
- internal/webhook/response_headers.go
- internal/webhook/webhook.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `2a60b191` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `6236207f` — fix(nodes): a trigger refuses the settings that it could only ignore
- Files changed (base → working tree):

```
 .pine/tickets/BUG-k8sr2v.md                |  52 +++++++++
 docs/src/content/docs/concepts/webhooks.md |   7 +-
 docs/src/content/docs/operate/upgrades.md  |   2 +
 internal/webhook/response_headers.go       |  33 ++++--
 internal/webhook/webhook.go                |   5 +
 internal/webhook/webhook_test.go           |   5 +-
 nodes/access_settings_test.go              |  63 +++++++++++
 nodes/apiendpoint.go                       |   4 +-
 nodes/respond_headers_test.go              |  66 ++++++++++++
 nodes/webhook.go                           | 166 ++++++++++++++++++++++++-----
 10 files changed, 362 insertions(+), 41 deletions(-)
```
