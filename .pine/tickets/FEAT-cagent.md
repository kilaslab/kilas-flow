---
id: FEAT-cagent
title: 'Coding Agent node: Claude Code or OpenCode, on the host or on a runner'
status: done
priority: high
labels:
    - ai
    - nodes
    - security
created: "2026-12-22T07:30:00Z"
updated: "2026-12-22T09:30:00Z"
---

# Description

A workflow should be able to hand a task to a coding agent, either in a container
of its own or, on a VM set aside for it, straight on the machine KilasFlow runs
on.

# Acceptance Criteria
- [x] One node for both agents: prompt, model, folder, permission, limits, session; answer, structured output, cost, changed files.
- [x] Off by default; `host` and `runner` modes chosen by the operator, never by a workflow. The runner needs no Docker socket.
- [x] API keys come from KilasFlow credentials and never reach the agent.
- [x] The agent is confined to its folder and ends with its run; tests attack both.
- [x] Embed sessions and scoped keys are refused.
- [x] CI runs both real programs in the container against a scripted model.

# Decisions
- **API keys only.** Anthropic does not allow another product to offer a Claude.ai login; the node's name and glyph are our own.
- **A runner process and not `docker run` from the server**: a server that can start containers is root on its host.
- **OpenCode is refused in a folder with its own configuration below `full`**: 1.19.6 runs that configuration's plugins whatever its flags say.
- **A system call filter**, where the JavaScript worker has none (FEAT-21h6xp, FEAT-0ynje5): landlock does not see MPTCP, UDP or Unix sockets, and a review reached all three. It is a list of refusals. A person should read `seccomp_linux.go`.
- **The network namespace is made by the supervisor and its listeners handed back**, so the proxies stay in the server's process. The user maps itself from inside: the server is undumpable, and its child's `uid_map` is root's to write.

# Not done
- Never run against a real model.
- Private repositories, pushing, Windows.
- A sub-workflow recovered after a crash is a new execution and may start its agent again.
