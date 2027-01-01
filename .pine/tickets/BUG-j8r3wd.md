---
id: BUG-j8r3wd
title: What a database or an HTTP call answers does not come out as it does in n8n
status: done
priority: high
labels:
    - nodes
created: "2027-01-01T08:20:00Z"
updated: "2027-01-01T08:20:00Z"
---

# Description

PostgreSQL's `json`, `jsonb` and array columns, and MySQL's JSON, were text in the version 2 steps, so `{{ $json.meta.name }}` was empty. An HTTP Request that got a file put out the file without the item's fields, and sent `null` for a body field whose expression found nothing.

# Decision

New steps give objects and lists, keep the item beside the file, and leave the field out. Saved steps go on as they were, by the setting of BUG-n6v4qe.

- Columns are read in `internal/sqlnode`, after the row is otherwise ready, so both ways a query is sent give the same. An integer past 2^53 stays exact, as it does in items. An array's `bigint` and `numeric` follow *Output large-format numbers as*.
- An array of an enum has no name that the driver knows, and stays text, as in n8n.
- Lists go back into array columns of any depth, and into text columns as JSON.
- On MySQL a list as a query parameter is refused with what to write, because it may be meant for an `IN` and would then find nothing.
- An agent's HTTP Request tool still sends `null`: a saved agent has no setting for it.

10,000 rows with an object of 180 bytes: 12 ms as text, 29 ms as objects, 12 MB held for 5 MB. With two arrays 8 and 19 ms. Without such a column nothing changes.

# Acceptance Criteria
- [x] `TestJSONAndArrayColumnsComeOutAsObjectsAndLists` (six operations, three batching modes, old steps)
- [x] `TestReadsAnswerTheSameBothWays`, `TestTheTextOfAnArrayIsReadAsAList`, `TestAMySQLColumnOfJSONIsRead`
- [x] `TestMySQLTakesAnObjectAsJSON`
- [x] `TestAFileAnswerKeepsWhatTheItemHad`, `TestABodyFieldWithoutAValueIsNotSent`

# Related Files
internal/sqlnode/nested.go
internal/plainjson/exact.go
nodes/postgres_v2.go
nodes/http.go
