---
id: BUG-xkz7qx
title: An embed guest or a narrowed agent token can re-point a granted credential to another host and read its secret
status: done
priority: high
labels:
    - security
    - credentials
    - embedding
    - tenancy
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T14:09:37Z"
---

# Description

Confinement checks only which credential ids a document attaches. It never checks which node uses a credential or where the request goes.

- **Embed:** nodes/embedscope.go:72-98 checks only the attached credential ids.
- **Scoped API keys:** they get no document check at all. `embedDocumentProblem` runs only for embed sessions (internal/api/handlers/embedscope.go:42-53).
- **Compiler:** it never checks a credential's type against the node's declared types (internal/workflow/compiler.go:309-316). An HTTP Request node can carry `{"openAiApi": id}`, and `ResolveNodeCredential` applies it (internal/engine/authenticate.go:121-137).
- **Default scopes:** `openAiApi`, `openRouterApi` and `telegramApi` have no default domain scope (internal/credentials/builtin.go:164-243). An empty list allows every host. Only Google has defaults.
- **AI model node:** its user-editable `baseUrl` (nodes/ai.go:265) passes the scope check when the scope is empty (:1158).

**Exploit:** an embed guest with `workflow:write` edits the workflow so the key goes to an attacker's host, for example an HTTP node with `url=https://attacker/…` or an AI node with `baseUrl=https://attacker/v1`, and runs it. The key arrives at the attacker. safety-boundaries.md accepts this risk for tenant writers, but embed guests and narrowed tokens are exactly the principals confinement exists to hold back.

# Acceptance Criteria
- [x] Default domain scopes: `openAiApi` → api.openai.com; `openRouterApi` → openrouter.ai; `telegramApi` → api.telegram.org. Check for other fixed-host types too.
- [x] The compiler refuses a credential type the node does not declare.
- [x] Embed sessions and scoped keys may not run a document that attaches an unscoped credential, or document confinement is bound to the node type and target host. `EmbedScopeIssues` applies to scoped keys as well.
- [x] Tests cover each exploit path.

## Fix (2026-09-25)

Merged (branch commits 292a76e, 698c3eb, 8d053eb). Credential types declare DefaultDomains / DefaultDomainsFrom / NeverSentOverHTTP (internal/credentials/scope.go): openAiApi → api.openai.com, openRouterApi → openrouter.ai, Google keeps its list, telegramApi and wahaApi follow their own stored baseUrl host (fallback api.telegram.org); defaults apply at check time, so existing empty-list credentials are covered, and `RedirectScope().Unbounded` follows the effective domains. The compiler refuses a credential type a node does not declare (disabled nodes exempt). Embed sessions and scoped API keys may not create/save/publish/restore/run/retry a document attaching an unscoped credential to a node that calls out (database/SQLite/JWT and webhook/form inbound-auth credentials exempt; disabled nodes exempt; the embed grant check still applies to disabled nodes); the test endpoint's stored-scope intersection uses the effective scope. Behaviour change documented: an OpenAI/OpenRouter key used through a gateway baseUrl needs the gateway host added. Tests: scope_test.go, authenticate_test.go, ai_scope_test.go, credentialscope_test.go, compiler_test.go, credential_confinement_test.go. Review round 1 found disabled nodes not exempt (fixed); round 2 (merge with main): clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (5):
  - `351fed4c` — merge: a granted credential cannot be sent to a host its holder chooses, and an embed listing names only granted credentials (BUG-xkz7qx, BUG-a7p6c8)
  - `8d053eb1` — BUG-xkz7qx: an unscoped credential on a disabled node no longer blocks an embed session or a scoped key
  - `698c3ebf` — merge: main into BUG-xkz7qx and BUG-a7p6c8
  - `292a76e1` — BUG-xkz7qx: an embed guest or a narrowed agent token can no longer send a granted credential to a host of its own
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
