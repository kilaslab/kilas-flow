---
id: BUG-k8sr2v
title: Respond to Webhook answers 200 or nothing when an expression finds nothing
status: done
priority: medium
created: "2027-01-01T17:33:21Z"
updated: "2027-01-01T17:36:33Z"
---

# Description

Respond to Webhook told the caller that all was well when a field of its own gave nothing:

- Status code as an expression that finds nothing, or gives a text: `200`.
- Redirect to as an expression that finds nothing: a redirect to an empty address.
- Redirect with the status 200 the form starts with: a `200` with a `Location`, so a browser stayed on a blank page.
- JSON as an expression that finds nothing: the text still in the hidden Body field from before Respond with was changed.
- A fixed JSON body with a mistake, such as a comma too many, went out as `text/html`.

# Expected

The node fails and names the field. Redirect with a 200 is a 307. Only the JSON field is sent. A fixed body that is no JSON is refused when the workflow is saved for use.

# Acceptance Criteria
- [x] Failing tests first: `TestRespondDoesNotAnswerWithAnotherSettingThanItsOwn`, `TestRespondRefusesAnAnswerThatWouldGoOutAsAnother`

# Related Files
- nodes/webhook.go
- docs/src/content/docs/concepts/webhooks.md
- docs/src/content/docs/operate/upgrades.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `2a60b191` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `a846ca34` — fix(nodes): Respond to Webhook fails when its own expression finds nothing
- Files changed (base → working tree):

```
 docs/src/content/docs/concepts/webhooks.md |   7 +-
 docs/src/content/docs/operate/upgrades.md  |   2 +
 internal/webhook/response_headers.go       |  33 ++++--
 internal/webhook/webhook.go                |   5 +
 internal/webhook/webhook_test.go           |   5 +-
 nodes/access_settings_test.go              |  63 +++++++++++
 nodes/apiendpoint.go                       |   4 +-
 nodes/respond_headers_test.go              |  66 ++++++++++++
 nodes/webhook.go                           | 166 ++++++++++++++++++++++++-----
 9 files changed, 310 insertions(+), 41 deletions(-)
```
