---
id: BUG-pxev0m
title: The OpenAI and Gemini nodes ignore expressions in Model and Options
status: done
priority: medium
created: "2027-01-01T18:07:24Z"
updated: "2027-01-01T18:07:26Z"
---

# Description

On the OpenAI and the Google Gemini node, an expression in Model, Base URL or an option is never read. The provider gets the stored form of the expression as the model's name and temperature 0; Maximum tokens and Timeout are dropped.

# Expected

They are read for each item, as the chat models do. An empty model, or a value out of range, fails the item and names the setting.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestOpenAIAppReadsTheExpressionsInItsModelAndOptions`

# Related Files
- nodes/openai_app.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `e9700471` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `0845e932` — fix(nodes): read expressions in the OpenAI and Gemini node's model and options
- Files changed (base → working tree):

```
 nodes/openai_app.go      | 32 +++++++++++++++++++++++++++++---
 nodes/openai_app_test.go | 44 ++++++++++++++++++++++++++++++++++++++++++++
 2 files changed, 73 insertions(+), 3 deletions(-)
```
