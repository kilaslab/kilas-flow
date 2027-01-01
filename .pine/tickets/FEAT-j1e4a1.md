---
id: FEAT-j1e4a1
title: Keep the editor's test chat across a page reload
status: done
priority: medium
labels:
    - editor
    - chat
created: "2027-01-01T07:26:03Z"
updated: "2027-01-01T07:42:03Z"
---

# Description

The Chat dock started a new session on every reload: a new session id and no messages, while the
agent's memory of the old session was still on the server.

# Decisions (owner, 2027-01-01)

1. The session id is kept in sessionStorage, per workflow: it survives a reload, not a new tab.
2. The messages are rebuilt from the session's runs on the server. The browser keeps ids only.
3. Memory past its age: the old messages stay, with a line that the agent no longer remembers them.

# Acceptance Criteria
- [x] After a reload the same session id and messages are shown, and the next message continues the agent's memory.
- [x] Reset session starts a new empty session and cancels a waiting run.
- [x] Two workflows keep separate sessions.
- [x] A question left open by the reload is not shown as open, and its run is cancelled as before.
- [x] No message text in the browser's storage.

# Notes

- `loadPreviousSession` is not reused. It is the public chat's own route: it needs an active workflow and
  the trigger's option set to load from memory, and it returns text turns only, so tool steps, failures,
  the logs and expired messages would be lost.
- No new endpoint: `GET /executions/{id}` has the message (input), the replies, the tool calls and the failure.
- Not rebuilt: a message refused before its run was queued (there is no run), a run that was deleted or that
  its workflow does not save, and the text of a question a Respond to Chat node waited on. A run's record
  keeps the answer and not the question. The chat says so in the last two cases.
- Memory expiry is judged from each run's age and Simple Memory's maxAgeMinutes. For Postgres or Redis
  memory, or an age set by an expression, nothing is said.
- The kept ids are per signed-in person as well as per workflow. A tab's sessionStorage outlives a sign-out,
  and a second person of the same workspace may read the first one's runs, so a key with only the workflow
  handed them the first one's chat. Found with sign-in on, before the merge.
- The embedded editor is unchanged: it gives the editor no workflow id and no person, so nothing is kept.
- Run on the real app at :5173 in WebKitGTK 2.52 with a stand-in model server.

# Related Files
- web/src/lib/workflow-editor/chat-session.svelte.ts
- web/src/lib/workflow-editor/chat-kept.ts
- web/src/lib/workflow-editor/chat.ts
- web/src/lib/workflow-editor/chat-stream.ts
- web/src/lib/components/workflow-editor/logs-dock.svelte

## Work Evidence

Recorded from commits by `pine close --evidence --commit` on 2027-01-01.

- Commits (1):
  - `a8790a7d` — feat(editor): keep the test chat across a page reload (FEAT-j1e4a1)
- Files changed:

```
a8790a7d feat(editor): keep the test chat across a page reload (FEAT-j1e4a1)

 .pine/memory/web-editor.md                         |   2 +-
 .pine/tickets/FEAT-j1e4a1.md                       |  50 ++++
 docs/src/content/docs/concepts/chat-trigger.md     |   4 +
 web/messages/en/editor.json                        |   5 +
 web/messages/id/editor.json                        |   5 +
 .../components/workflow-editor/chat-column.svelte  |   6 +-
 .../components/workflow-editor/logs-dock.svelte    |  37 ++-
 .../workflow-editor/workflow-editor.svelte         |  38 ++-
 web/src/lib/workflow-editor/chat-kept.ts           |  50 ++++
 web/src/lib/workflow-editor/chat-session.svelte.ts | 210 +++++++++++++---
 web/src/lib/workflow-editor/chat-session.test.ts   | 277 +++++++++++++++++++++
 web/src/lib/workflow-editor/chat-stream.ts         |  31 +++
 web/src/lib/workflow-editor/chat.test.ts           |  19 +-
 web/src/lib/workflow-editor/chat.ts                |  76 ++++++
 .../(dashboard)/app/workflows/[id]/+page.svelte    |  13 +-
 15 files changed, 764 insertions(+), 59 deletions(-)
```
