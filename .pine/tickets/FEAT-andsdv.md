---
id: FEAT-andsdv
title: 'Triage the major front-end dependency upgrades'
status: todo
priority: medium
labels:
    - deps
    - stability
    - web
created: "2026-12-14T18:07:21Z"
updated: "2026-12-14T18:07:21Z"
---
# Description

On 2026-12-14 thirteen dependabot PRs were red. The minor and patch ones that passed CI were merged; the rest are major versions that need code changes, one at a time: SvelteKit 3, Vitest 5, TypeScript 6, @types/node 26, and the web group (#72), which fails on generated-client drift.

# Acceptance Criteria
- [ ] Each major bump lands as its own PR with the code changes it needs, CI green, or is closed with the reason written here.
- [ ] The web group's generated-client drift is fixed by regenerating, not by pinning.
- [ ] No dependabot PR stays red for more than a week without a note on this ticket.
- 2026-12-14: SDK majors landed together: typescript 6.0.3 and vitest 5.0.1 in sdk/ (dependabot #6 and #7) needed no code change; build, typecheck, 188 tests, package and example checks pass.
