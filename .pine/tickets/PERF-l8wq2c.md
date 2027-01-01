---
id: PERF-l8wq2c
title: A loop that waits for an answer each round keeps a copy of its run per round
status: done
priority: medium
labels:
    - engine
created: "2027-01-01T10:00:00Z"
updated: "2027-01-01T11:00:00Z"
---

# Description

Only a pause without a page was emptied once its run waited again. A loop with an approval, a form, a webhook or a chat question in each round stored the whole run once per round. Found beside it: a run that was cancelled just as it was to wait stayed "cancelling" until its lease ran out, and its link, like that of every cancelled run, said that somebody had answered.

# Acceptance Criteria
- [x] An answered wait keeps what its link shows and nothing of the run's data once the run waits again: `TestALoopWithAPauseKeepsOneCopyOfItsRun`, `TestAnAnsweredWaitKeepsWhatItsLinkShows`
- [x] A run that is cancelled before its wait is stored is over at once: `TestARunCancelledBeforeItWaitsIsOver`, `TestACancelledRunDoesNotWait`
- [x] The link of a cancelled run says that nobody waits any more (`wait.cancelled` at the resume URL): `TestTheLinkOfACancelledRunSaysThatNobodyWaits`, `TestResumeRefusalsAreDistinctAndStable`
- [x] A sweep passes a wait that somebody else settled meanwhile: `TestASweepPassesAWaitThatWasSettledMeanwhile`
- [x] Storing a wait does not stand in line behind clean-ups
- [x] PostgreSQL: a cancel isn't lost when its run is answered and waits again at that moment, and a cancel and an answer don't end each other as a deadlock: `TestACancelFindsARunThatWaitsAgain`, `TestACancelAndAnAnswerAtOnce`

# Related Files
internal/engine/wait_service.go
internal/engine/wait_head.go
internal/repository/waits.go
internal/api/handlers/resume.go
internal/webhook/send_and_wait.go
web/src/routes/approve/[token]/+page.svelte
