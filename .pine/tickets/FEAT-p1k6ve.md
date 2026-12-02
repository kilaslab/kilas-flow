---
id: FEAT-p1k6ve
title: 'Run status follow-ups: multi-output counts, no-output warning rule, narrow and embedded views, stale badges'
status: todo
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T16:58:50Z"
updated: "2026-12-02T16:58:50Z"
---

# Description

Left over from FEAT-ktasef and FEAT-4bvcrb (merged 2026-12-02). Each item was a deliberate stop, not a bug in what shipped.

# Acceptance Criteria
- [ ] A node with several outputs shows a count a user can trust: a Loop over 5 items reads 10 today because the badge totals every port and run
- [ ] "No output data" is not raised as a warning on nodes where zero items is a normal result (Filter, IF branches); decide the rule and test it
- [ ] The run selector does not count a loop body's pruned bookkeeping row ("Run 3 of 4" beside "3 runs")
- [ ] The "Last run" input/output section is reachable under 1024 px (the properties dialog has none)
- [ ] The embedded editor shows live run state (it polls today and shows only the finished run)
- [ ] The canvas marks the last run's badges as stale once the graph is edited, or clears them
- [ ] Linux visual baselines for the run-state fixture are committed so CI compares screenshots
