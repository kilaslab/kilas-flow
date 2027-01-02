---
id: FEAT-pycode
title: 'Code (Python): n8n''s Python Code node, as an experiment'
status: done
priority: medium
labels:
    - nodes
    - code
    - n8n-import
created: "2027-01-02T03:35:00Z"
updated: "2027-01-02T05:00:00Z"
---

# Description

An n8n Code node in Python stopped at a placeholder. The owner of a server can now run it, behind
one switch, without a second program to install.

# Acceptance Criteria
- [x] `code.python_enabled` is off by default, and off it costs no memory and no time at the start.
- [x] Only the server's own workspace has the node. No grant, allow list or embed session gives it to anyone else.
- [x] A worker that cannot be confined wholly does not start; the server does, and says why on the node.
- [x] n8n's Python imports as `kilasflow.pyCode` where it runs and goes back byte for byte. The import names each package the code would miss.
- [x] Time, memory, output and console limits, each with an error that names its key.
- [x] The editor marks it an experiment, and a search for Python says how to switch it on. `node describe` and `node search` say both to an agent.

# Decisions
- **CPython through goccy/go-python**, compiled ahead of time to Go: one binary, no interpreter to install. The changed copy is `third_party/go-python`; its `PROVENANCE.md` says what changed and how to update.
- **One image, copied for each job.** The interpreter boots once in a worker, and each job runs on a copy-on-write map of that memory, so nothing of one job is there for the next.
- **The process is the boundary**, as for Node.js: every namespace and Landlock, or no Python. There is no system call filter (FEAT-0ynje5 leaves that to a person).
- **A node type of its own (`Trial`)**, not a language of the JavaScript node, so that what is being tried out is switched, hidden and marked by itself.
- **No helpers.** Code gets its items and asks the server for nothing.

# Not done
- pip, network, files, threads, `asyncio`, `zlib` and `ssl`.
- An agent's Code Tool in Python.
- amd64 builds with `GOAMD64=v2` or higher, cgo builds and race builds have no Python: they refuse it, saying so.
