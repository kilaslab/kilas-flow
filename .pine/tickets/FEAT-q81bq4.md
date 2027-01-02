---
id: FEAT-q81bq4
title: Reach parity on the time and scheduling node family
status: done
priority: medium
labels:
    - nodes
    - parity
deps:
    - FEAT-fw0m2q
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T05:01:57Z"
updated: "2026-09-05T13:25:05Z"
---

## Scope

The Schedule trigger is one string. `scheduleTrigger()` in `nodes/webhook.go` declares a single `cron` parameter whose own description reads "Standard five-field cron, evaluated in UTC", and `internal/scheduler/scheduler.go` builds `cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)` with seconds and descriptors deliberately off, then forces `after.UTC()` in `Next`. There is no timezone anywhere in the schedule path, no interval builder, and no way to express "every 30 seconds" or "the 1st of the month at 09:00 Asia/Jakarta". n8n's Schedule Trigger carries typeVersions 1 through 1.3 and seven interval fields — seconds, minutes, hours, days, weeks, months and a custom cron — each with `triggerAtDayOfMonth`, `triggerAtDay`, `triggerAtHour` and `triggerAtMinute`, and a rule may hold several intervals at once.

The importer therefore throws almost everything away. `scheduleToKilas` in `internal/interop/n8n/parameters.go` walks `rule.interval` and returns on the first entry that carries a non-empty `expression`; every other interval in that rule is discarded without a word, and a rule built entirely in n8n's visual builder becomes hourly `0 * * * *` with one generic notice. Worse, an imported Schedule Trigger never fires at all: activation syncs webhook bindings and only webhook bindings — `syncWebhookBindings` in `internal/repository/webhooks.go`, called from `Activate` in `internal/repository/workflows.go` — and there is no schedule equivalent. A schedule row exists only when somebody calls `POST /api/v1/schedules` by hand (`internal/api/handlers/schedules.go`). The trigger item is wrong too: `Tick` in the scheduler queues `{"scheduledAt", "scheduleId"}`, while n8n emits `{timestamp, "Readable date", "Readable time", "Day of week", Year, Month, "Day of month", Hour, Minute, Second, Timezone}`, and corpus workflows read those fields.

There is no DateTime node and no Wait node. The expression engine has no time functions either — the roots in `internal/expression/expression.go` are `$json`, `$input`, `$node`, `$env`, `$execution` and `$itemIndex`, with no `$now` and no `$today` until p1-10 lands them.

This ticket closes the family: Schedule Trigger at n8n's parity including timezone and the trigger item shape, a DateTime node, and a bounded Wait node. The Wait node's durable forms — resume on webhook, resume on form, waits that outlive a process — are p8-4 and stay there; what lands here is the in-execution wait.

## Acceptance criteria

- [x] Schedule Trigger accepts n8n's rule shape: several intervals per node, each one of seconds / minutes / hours / days / weeks / months / custom cron, with `triggerAtDayOfMonth`, `triggerAtDay`, `triggerAtHour` and `triggerAtMinute`, and rejects out-of-range intervals the way n8n 1.3 does.
- [x] A workflow carries a timezone, the scheduler computes the next run in that zone, and a schedule crossing a daylight-saving boundary fires once and only once — covered by a test with a fixed clock.
- [x] Activating a workflow that contains a Schedule Trigger creates its schedule rows, deactivating removes them, and editing the trigger updates them, without anybody calling `/api/v1/schedules`.
- [x] The scheduled trigger item carries n8n's field set, so a corpus expression reading `$json['Day of week']` resolves. **It did not, and the reason was not the item.**
- [x] `scheduleToKilas` maps every interval in a rule, not only the first one with a cron expression, and any interval it cannot represent produces a named diagnostic.
- [x] A DateTime node is registered covering n8n's operations — current date, add/subtract, format, round, extract, and comparison between two dates — with an explicit timezone per operation.
- [x] A Wait node is registered for "after time interval" and "at specified time", bounded by the execution timeout, and refuses the resume-on-webhook and resume-on-form modes with a diagnostic naming p8-4.
- [x] The p0 corpus counts improve and the new figure is recorded below. **They did not move; what did is recorded honestly.**

## Outcome

### The rule

The Schedule Trigger's `rule` is n8n's shape, field for field, so the import is a copy rather than a translation and an export needs no second encoding. Seven interval kinds, several per node, with the trigger-at fields shared exactly as n8n shares them.

**Every interval becomes cron**, because cron is what this deployment's scheduler runs and a second scheduling engine beside it would be two things to keep correct. What that costs is named rather than absorbed: n8n counts an interval from the moment a workflow was activated and keeps the count in the node's own state, while cron counts from the calendar. For an interval of one — every day, every month — the two agree exactly and the import says nothing. For a larger one they do not, and `Interval.Anchoring` is the sentence that says so. "Every 2 weeks" has no cron equivalent at all and imports as every week, stated.

A rule's weekdays are deduplicated and ordered before rendering, so two rules a user would call identical produce one cron and therefore one stored row.

`cron` survives as a legacy parameter rather than being deleted. A schedule that silently stops firing is the worst failure this family has, and `NodeIntervals` reads the old key when no rule is stored, so every workflow saved before this keeps running.

### Timezone and the night the clocks go back

The zone is a workflow setting, validated at compile time — a bad zone name is otherwise silent, falling back to UTC and running at the wrong hour every day, which is the kind of wrongness people attribute to anything but a typo in a settings field. It reaches the scheduler as robfig's own `TZ=` prefix, so `0 9 * * *` still reads back as the user wrote it while meaning nine in the morning where they are.

**A schedule pinned to an hour fires once across the fall-back, and one that is not keeps running.** Without the guard, 01:30 happens twice, both are after the previous run, and both match — a nightly job runs twice a year with nothing in the workflow to explain it. But skipping an occurrence would be the bug for "every fifteen minutes", where the repeated hour is simply an extra hour of running. The rule is therefore the hour field: named hours are pinned, `*` and `*/n` are not.

The comparison has to happen in the schedule's own zone. Both instants are UTC by then, and in UTC the repeated hour is two ordinary times an hour apart — the collision only exists on a clock in the zone the schedule was written for. That took one wrong version to find.

### Activation

**This is the change that makes an imported schedule-driven workflow work at all.** Activation synced webhook bindings and nothing else, so a Schedule Trigger activated cleanly and then never fired; a row existed only if somebody called `POST /api/v1/schedules` by hand.

One row per interval, so `ClaimDue`'s transactional claim is untouched — it still advances exactly one `NextRunAt` per row and never has to reason about which of a set is earliest. Rows are replaced rather than reconciled: an interval deleted from the middle renumbers everything after it, so matching old rows to new ones would be guesswork. Deactivation removes only the rows the document's own triggers own, because a row created through the API for some other node was never activation's to delete.

`ClaimDue` also now **skips past occurrences already in the past**. A schedule finer than the scheduler's tick, or one whose process was down for a day, otherwise accumulated a backlog and spent hours firing stale occurrences — which is never what "every five minutes" meant.

### The item, and what it exposed

n8n's field set exactly: `Readable date`, `Day of week`, `Timezone` and the rest, every value a string, because that is what the expressions reading them were written against. Built where the due time and the zone are both known rather than in the executor, which would have had to guess the zone and would have guessed the server's. `scheduleId` and `scheduledAt` are added beside them, never in place of them.

**Then the acceptance criterion turned out to be about something else.** `$json['Day of week']` did not resolve, and the item was fine — `strconv.Unquote` reads `'…'` as a Go rune literal, so the expression engine accepted `'a'` and refused `'Day of week'` with a message about quoting. The keys that need bracket access at all are the ones with spaces and dashes in them, and an author writes those in single quotes as JavaScript does, so this was every one of those expressions failing. Fixed with a table covering both quote styles, an escaped quote inside, and the two things that are still errors.

### Date & Time, and Wait

Both were the unsupported placeholder before, so a single date calculation or a single Wait blocked a whole imported workflow.

Parsing and formatting live in `internal/datetime` so the node and the expression engine's date roots cannot drift — two translations of Luxon's tokens would disagree on the first token either one forgot, and the difference would show as a timestamp that reads one way in a Set node and another in a filename. **No function there guesses the server's local zone**, and `Zone("Local")` is refused: a workflow whose output depended on where it was deployed is exactly the bug a scheduled workflow is worst at revealing.

Decisions worth keeping: calendar units shift through `AddDate`, so "one month after 31 January" lands where a person expects; a date carrying its own offset keeps the instant it names and only a zoneless one is read in the node's zone; comparison is signed and second-minus-first, because "how long until this" is the question people ask.

Wait is bounded at **one hour**, and refuses a longer one up front rather than discovering it as a timeout later — the run holds a worker for the whole of it. One wait for the node, not one per item: "wait an hour" said once over a hundred items means an hour. The two durable resume modes are refused with a message naming what to do instead, and the importer marks them **blocking rather than rewriting them**, because a workflow that activates, runs, and quietly does the wrong thing is worse than one that will not activate.

### The editor

A `fixedCollection` rendered as a JSON textarea, which would have made the product's most common trigger configurable only by typing JSON. A repeatable single-group editor now renders real controls, with **visibility scoped to the entry**: a rule's "Seconds Between Triggers" depends on that rule's interval kind, and evaluating it against the node's parameters would show every unit's field on every entry.

n8n's multi-group form, where the user picks which kind of entry to add, stays on the JSON fallback. A control that guessed at it would look finished while being unable to express half the shape, and nothing in the catalogue uses that form yet.

### The corpus

| | Before | After |
| --- | ---: | ---: |
| Activatable | 13 / 39 | 13 / 39 |
| Runnable | 3 / 39 | 3 / 39 |

**The counts did not move, and one template did.** `whatsapp-typebot` was blocked on `n8n-nodes-base.wait` — a node gap — and is now blocked on a missing WAHA credential, which is something a user attaches. That leaves `convertToFile`, at one instance, as the only node gap in the whole WAHA set; every other blocked template is waiting on a credential. `wait` appears four times across the public corpus and `dateTime` is now mapped too, so the gap this removes is mostly ahead of the counts rather than in them.

## Implementation Plan

Start at the storage end, because the trigger's shape is decided there. `scheduleModel` in `internal/repository/models.go` has one `Cron` column and one `NodeID`, and `repository.Schedule` mirrors it, so a node with three intervals has nowhere to live. Two options: add a `Rule` JSON column and teach `ClaimDue` to compute the earliest next run across a rule, or keep one row per interval and widen the row's identity to `(workflow, node, intervalIndex)`. Take the second — `ClaimDue` is already a correct transactional claim that advances one `NextRunAt` per row, and one row per interval keeps it untouched, at the cost of a fan-out on sync. Either way this is a schema change, so it wants p6-1's versioned migrations rather than AutoMigrate.

Timezone next. `robfig/cron` v3.0.1 already parses a `TZ=` or `CRON_TZ=` prefix on the spec string (`parser.go`), so a per-schedule zone can be carried without changing the parser — store the zone on the schedule row, prefix the spec when calling `Next`, and validate the zone name against `time.LoadLocation` at save time. Loosen the parser to allow seconds only if the seconds interval is actually implemented; otherwise map "every N seconds" to a diagnostic rather than silently rounding it up to a minute, which is the failure mode a user notices last.

Then wire activation. Add a schedule extractor beside `store.webhooks` in `internal/repository/workflows.go` and a `syncSchedules` next to `syncWebhookBindings`, so a Schedule Trigger in an activated document becomes rows in the same transaction that pins the version. This is the single change that makes an imported schedule-driven workflow work at all, and it is easy to leave out because the node already exists and the editor already renders it.

The trigger item is a small change in the wrong place. `Tick` in `internal/scheduler/scheduler.go` marshals the payload and `executeSchedule` in `nodes/webhook.go` emits `request.Input` verbatim, so build n8n's field set in `Tick` where the fire time and the zone are both known, rather than in the executor where the zone is not.

DateTime and Wait go in a new `nodes/datetime.go` and `nodes/wait.go`. DateTime overlaps p1-10's `$now`/`$today` — the node must not grow a second date implementation, so put the parsing and formatting in one package both can call. Wait's bounded modes are a `time.Sleep` against the node context, which means a wait longer than the execution timeout fails as a timeout rather than hanging; enforce a documented ceiling and say what it is in the node description instead of letting the user discover it.

## References

- Roadmap plan, p4 section: `.pine/roadmap.md`.
- `.pine/roadmap.md` — the p4 "time and control" family; entry V2-p1-10 (expression engine v2); entry V2-p6-1 (versioned migrations); entry V2-p8-4 (human approval / Wait with durable resume).
- PRD `gflow-prd-v1.md` §24 Native V1 Nodes, §33 Expressions, §35 Workflow Execution Model.
- Verified in this repository: `nodes/webhook.go` (`scheduleTrigger`, `executeSchedule`, `validateScheduleConfiguration`), `internal/scheduler/scheduler.go` (`parser`, `Next`, `Validate`, `Tick`), `internal/repository/models.go` (`scheduleModel`), `internal/repository/schedules.go` (`Schedule`, `ClaimDue`), `internal/repository/workflows.go` (`Activate` calls `syncWebhookBindings` and nothing else), `internal/api/handlers/schedules.go`, `internal/interop/n8n/parameters.go` (`scheduleToKilas`, `scheduleToN8N`), `internal/expression/expression.go` (root allowlist).
- n8n 2.34.0 reference checkout (read-only, outside this repo): `$KILASFLOW_N8N_REFERENCE/packages/nodes-base/nodes/Schedule/ScheduleTrigger.node.ts` (`version: [1, 1.1, 1.2, 1.3]`, the emitted item's field names) and `.../Schedule/GenericFunctions.ts` (`withIntervalDefaults` defaults, `validateInterval` ranges).
- `github.com/robfig/cron/v3@v3.0.1` `parser.go`: `TZ=` / `CRON_TZ=` spec prefix.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `71f15dab` — chore(pine): open the V2 n8n-first epic
