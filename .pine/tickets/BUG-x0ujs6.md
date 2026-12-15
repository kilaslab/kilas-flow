---
id: BUG-x0ujs6
title: 'MCP over HTTP: path arguments lend the server''s filesystem to the token holder, and a positional argument can be parsed as a flag'
status: done
priority: high
labels:
    - mcp
    - security
    - cli
parent: EPIC-8rbys7
created: "2026-12-15T10:02:13Z"
updated: "2026-12-15T10:02:13Z"
---

# Description

`kilasflow mcp serve --http` (FEAT-qf0hsa) serves the same tools as stdio, and every tool is a CLI verb. Over stdio the caller is the operator, so a tool argument that names a path is theirs to name. Over HTTP the caller is whoever holds the bearer token, possibly on another machine, and those arguments open files on the server's machine with the operator's rights: `workflow_create file=/etc/passwd` sends a file to the API, `api body_file=<key>` and `run input=@<file>` read any file, `api out`, `datastore_export out`, `workflow_export out|out_dir` and `skills_export out` write anywhere the operator can, `skills_install` writes into a directory, `pack_validate` reports the keys of any JSON file, and `skills_check` lists a directory.

Found while inventorying the path arguments: a positional argument was appended to argv bare, and the CLI parses flags anywhere after the verb, so `workflow_get workflow_id="--url=http://elsewhere"`, `--token-file=<path>`, `--config=<path>` or `credential_delete credential_id="--yes"` were read as global flags — pointing the server's credential at another endpoint, reading a file into it, or bypassing `confirm`. That one affects stdio too.

# Steps to Reproduce

1. `KILASFLOW_MCP_TOKEN=… kilasflow mcp serve --http 8765`
2. POST `tools/call` `workflow_validate` with `{"file": "/etc/passwd"}`, or `api` with `{"operation_id": "…", "body": "{}", "out": "/tmp/x"}`.
3. Over stdio or HTTP, call `workflow_get` with `{"workflow_id": "--config=/etc/passwd"}`.

# Expected

Over HTTP no tool argument opens a file on the server's machine unless the operator lends a directory, and then only inside it. A positional argument is always the argument.

# Actual

The file is read (and sent to the API, or its parse error returned) or written; the positional is parsed as `--config`.

# Acceptance Criteria
- [x] Every caller-named path a verb opens goes through one filesystem the MCP adapter chooses per call: the OS (CLI, stdio), refuse-all (HTTP default) or an `os.Root` on one directory (HTTP with `--http-allow-paths <dir>`); the operator's own config and token files stay outside it, and a lent directory that holds the configuration file, `--config`, `--token-file` or `--http-token-file` is refused at start (test)
- [x] Over HTTP without the opt-in, each path argument (`file`, `dir`, `out`, `out_dir`, `body_file`, `input_file`, `@<file>` in `body`/`input`/`parameters`) is refused before the verb runs with an `isError` envelope saying what to pass inline instead; nothing is read, sent or written (test per tool over the HTTP harness)
- [x] The HTTP tool list leaves those properties out (an `@<file>` property stays and says `@<file>` is unavailable), does not list `pack_validate`, `skills_install`, `skills_check`, and never lists `auth_logout` (test)
- [x] With `--http-allow-paths`, a path inside the directory works for every path tool, and `..`, an absolute path outside and a symlink pointing outside are refused with nothing read, sent or written outside (test per tool); relative paths resolve against the directory, and the skills project scope is the directory
- [x] Over stdio paths are opened exactly as before: absolute, climbing out of the working directory, through a symlink (test)
- [x] `--http-allow-paths` without `--http`, empty, missing or not a directory is a usage error (test)
- [x] A drift guard calls every HTTP tool with every string argument set to a path, `@path` and `dir:path`, and fails when the filesystem layer sees a path the declarations do not cover
- [x] Positional arguments reach the verb after `--`, so a value that starts with a dash is never a flag (test: `--url=`, `--token-file=`, `--config=`, `--yes`)
- [x] reference/cli.md and CHANGELOG.md (Security) describe the behaviour

# Implementation Plan

`internal/cli/files.go`: a `localFiles` interface (`ReadFile`, `WriteFile`, `MkdirAll`, `ReadDir`, `Stat`, `Lstat`, `Abs`, `WorkingDir`) with `osFiles`, `deniedFiles` and `rootedFiles` (`os.OpenRoot`, lexical mapping of an absolute path inside the root, symlinks left to `os.Root`). `Env.files` carries it; every verb site that opened a caller-named path with the `os` package uses `ctx.Env.localFS()`; `nodepack` gains `ValidateFileFrom`/`ValidateDirFrom` taking a read function. `internal/cli/mcp_paths.go`: the declarations (path argument → use and what to pass instead), the HTTP catalogue (`overHTTP`), the pre-run refusal. `mcp_http.go`: the flag and the policy. `mcp.go`: `--` before each positional.

# Notes

Design choice: refuse by default with a single-directory opt-in rather than no opt-in at all — an operator who serves a trusted local client over HTTP (KilasFlow's own MCP Client Tool) can still let it export into one directory, and the confinement is enforced by `os.Root`, not by string checks. `context` over HTTP cannot look in the server's skills directories and reports no installed bundle; that is accurate for a caller on another machine.

# Related Files
- internal/cli/files.go — the filesystem a verb opens caller-named paths through
- internal/cli/mcp_paths.go — declarations, HTTP catalogue, pre-run refusal
- internal/cli/mcp_http.go — `--http-allow-paths`, the path policy
- internal/cli/mcp.go — per-call filesystem, `--` before positionals
- internal/cli/verbs_api.go, verbs_workflow.go, verbs_skills.go, verbs_pack.go, verbs_datastore.go, verbs_run.go, verbs_node.go, verbs_credential.go, context.go — routed through localFS
- internal/nodepack/validate.go — ValidateFileFrom, ValidateDirFrom
- internal/cli/mcp_paths_test.go, mcp_http_test.go — tests
