---
id: BUG-g7cmw4
title: Google Calendar, Gmail, Tasks and Outlook do something other than asked
status: done
priority: high
labels:
    - nodes
    - n8n-parity
created: "2027-01-01T06:33:42Z"
updated: "2027-01-01T06:33:42Z"
---

# Description

Found by running the nodes as popular workflows use them, against a stand-in that refuses what Google and Microsoft refuse. The worst: a rate limit that Google answers with a 403 ended a step in the middle of its items; a Gmail date filter that cannot be read was left out, so the next step got all mail; "Next occurrence" filled its limit with one daily series; a model that books a day made an event of no length; an imported workflow that reads `$json.From` got nothing.

# Acceptance Criteria
- [x] A 403 for Google's rate is waited out as a 429 is: `TestAGoogleRateLimitAnsweredWith403IsWaitedOut`
- [x] Test works for a Gmail and a Drive sign-in: `TestAGoogleCredentialIsTestedUnderItsOwnScope`
- [x] Calendar: next occurrence, all day and back, the last day of a series, whole days from a model, a list to choose from, nothing from before the trigger was on
- [x] Gmail: dates it cannot read, drafts in a thread, replies to oneself, lists of addresses, long lines, the text of HTML mail, what deleting needs, n8n's names for the parts of a mail
- [x] Tasks are filtered by the day they are due, on either side of Greenwich: `TestGoogleTasksFiltersDueDatesByTheDayAsWritten`
- [x] Outlook filters by `{{ $now }}`; a limit that an expression works out to 0 or a word is refused in Gmail, Calendar and Tasks

# Related Files
nodes/google.go, nodes/google_calendar.go, nodes/google_calendar_trigger.go, nodes/gmail.go, nodes/gmail_ops.go, nodes/google_tasks.go, nodes/microsoft_outlook_exec.go, internal/credentials/oauth.go, internal/interop/n8n/tool_forms.go
