---
id: FEAT-0ynje5
title: 'Code-node JavaScript workers: an optional seccomp profile authored and reviewed by a person'
status: todo
priority: low
created: "2026-09-24T13:51:58Z"
updated: "2026-12-22T05:30:00Z"
---

# Description

FEAT-21h6xp confines Code-node JavaScript workers on Linux with namespaces
(user, PID, network, IPC), an optional configured worker user, landlock and
PR_SET_DUMPABLE=0. It deliberately adds no seccomp filter: the controller
ruled (2026-09-24) that a system-call profile is left for a change authored
and reviewed by a person, not written by an agent.

A reviewed profile would add a layer where the others are missing or do not
reach: kernels without landlock, containers that refuse user namespaces
(where a worker could still change the server's resource limits), connecting
to Unix sockets by path, and kernel surface a worker never needs.

# Acceptance Criteria
- [ ] A person writes and reviews the profile, and records why each denied
      family is safe for the Go runtime of the worker.
- [ ] It is optional and logged with the other layers, like them.
- [ ] Workers keep passing internal/jsworker's Linux confinement tests.

# Notes

Not a child of EPIC-tjnr1z (2026-09-24): optional hardening beyond the epic's acceptance criteria, which FEAT-21h6xp met with namespaces and landlock. Tracked on its own.

# Related Files
- internal/jsworker/confine_linux.go
- docs/src/content/docs/concepts/safety-boundaries.md

# Preparation for the author (2026-12-22)

This note holds no profile and proposes none: which calls to allow or deny is the
author's decision, and the first criterion asks for a person.

Where a worker starts, and where a filter could go:

- The server starts it in `internal/jsworker/pool.go` (`defaultCommand`): its own
  binary again, `/proc/self/exe`, with the marker variable set.
  `startCommand` (`limits_linux.go`) starts every one from a single OS thread, and
  `spawnProfiles` (`confine_linux.go`) sets the user and the namespaces.
- `cmd/kilasflow/main.go` hands over to `jsworker.Serve` before anything else runs.
- `limitSelf` (`limits_linux.go`) then runs once, after the Go runtime is up and
  before the first job: address-space limit, `oom_score_adj`, `no_new_privs`, then
  `confineSelf`, which sets it undumpable and enters landlock. What it got goes to
  the server in the ready frame, and the server logs the active and missing layers
  once. The second criterion means a layer name there, like the others.

Questions the profile has to answer:

- Which system calls does a worker make, first from exec to the ready frame, and
  then while it runs jobs? The two sets differ: `limitSelf` and `confineSelf` make
  calls that no job needs. Measure both (`strace -f`) over the package's tests, a
  long run, memory pressure up to the limit, a time-limit stop and a killed worker,
  on amd64 and arm64, whose call numbers differ. The Go runtime starts threads and
  returns memory long after start, so a short trace misses calls.
- Installed where? After `confineSelf`, as a step of its own, it can leave out the
  setup calls. A filter belongs to a thread, and the runtime has several by then,
  so it must reach all of them; `restrictAllThreads` shows the same problem solved
  for landlock.
- What happens on a refused call: an error the runtime can handle, or a kill? A
  killed worker fails its job. `ranOutOfMemory` (`pool.go`) reads `signal: killed`
  as out of memory, so a refusal must not look like that to the user.
- What does a Go upgrade do? A new release may call something new. Decide who
  measures again, and which test fails first.
- Which setups must keep working: the distroless image under Docker's default
  profile (filters stack), a configured worker user, a kernel without landlock,
  and a kernel that refuses the filter. In the last, the layer is reported missing
  and the worker still starts.

Constraints: the released binary is built with `CGO_ENABLED=0`, so no libseccomp;
`golang.org/x/sys/unix` is already a dependency. Non-Linux builds must be
unaffected.

What the reviewer needs: the traces and how they were taken, the reason for each
denied family, the Linux confinement tests (`internal/jsworker/confine_linux_test.go`)
passing on both architectures with the filter on, and a test that a denied call is
refused. The four gaps the profile is for are in the description above; the page
to update is `docs/src/content/docs/concepts/safety-boundaries.md`, which says today
that there is deliberately no filter.
