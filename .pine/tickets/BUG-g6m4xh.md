---
id: BUG-g6m4xh
title: 'An automatic endpoint can answer before a run that still matters is saved'
status: done
priority: high
labels:
    - engine
    - stability
created: "2026-12-23T04:30:00Z"
updated: "2026-12-23T04:30:00Z"
---

# Description

A review of FEAT-n4k8vz by reading found three cases where a crash in the wrong millisecond lost something, all reproduced by a test on the released code:

1. Respond, then a node that fails, in a workflow with an error workflow: the answer went out before the run was saved, so the crash lost the error workflow.
2. Respond, then Code that puts a helper's name together: the source was searched for the word.
3. A SELECT from a view whose definition calls a function: a READ ONLY transaction refuses its writes, but not pg_notify, an advisory lock or an extension that calls out.

Writing the tests found a fourth: when the run could not be saved at such a query, the caller got 500 and a failed run, not 503.

# Acceptance Criteria
- [x] With an error workflow, any node left after the answer has the run saved first, and a failure is saved before its caller hears of it
- [x] Code and PostgreSQL after the answer always have the run saved first, whatever their text looks like
- [x] A query runs before the run is saved only if the server says that it names nothing but tables, without policies that apply
- [x] That check costs one round trip per query and connection every ten seconds; read throughput is unchanged
- [x] A run that could not be saved is told to come back as before
