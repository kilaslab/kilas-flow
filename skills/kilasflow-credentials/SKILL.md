---
name: kilasflow-credentials
description: Use when a workflow needs an API key, token, password or a database connection, when a stored credential must be listed, inspected, tested or replaced, or when a new agent key must be minted. Triggers on "credential", "secret", "token", "auth", "api key".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow credential list
  - kilasflow credential get
  - kilasflow credential test
  - kilasflow credential test-payload
  - kilasflow credential types
  - kilasflow credential create
  - kilasflow credential update
  - kilasflow credential delete
  - kilasflow credential import-n8n
  - kilasflow api-key list
  - kilasflow api-key create
  - kilasflow api-key revoke
  - kilasflow workflow get
  - kilasflow api
kilasflow_operations:
  - list-credentials
  - get-credential
  - test-credential
  - list-credential-types
  - test-credential-payload
  - create-credential
  - update-credential
  - delete-credential
  - list-api-keys
  - create-api-key
  - revoke-api-key
  - get-workflow
kilasflow_nodes:
  - kilasflow.httpRequest
kilasflow_expression_roots: []
kilasflow_not_shipped: []
---

## Non-negotiables

1. A credential is referenced by id: it never appears in a workflow document, a CLI argument or chat. A node names one by its credential *type* — `credentials: {"<credentialType>": "<credentialId>"}` — the document stores that id and nothing else, and a credential entry that is an empty string is refused as a missing reference.
2. A Read returns the public half only. `kilasflow credential get <credentialId>` (`get-credential`) and `kilasflow credential list` (`list-credentials`) never return a secret: secret fields come back as the redaction placeholder, and a stored secret is never returned after it is written, not even to the caller that wrote it.
3. Storing, replacing or deleting a credential is a guarded verb: `kilasflow credential create`, `credential update` and `credential delete` refuse without `--yes`, exiting 3 with `confirmation_required`. Confirm with the user before passing it, and read every workflow that names the id first.
4. A write is not a check. `kilasflow credential test <credentialId>` (`test-credential`) runs the type's own probe; a 2xx from a create or an update runs nothing.

## Strong defaults

- Start from the validated example: `kilasflow skills show kilasflow-credentials --reference EXAMPLE.md` has the `create-credential` body, with placeholders where the secret goes, and the HTTP Request node that names the stored credential by id.
- Find before you create. `kilasflow credential list` (`list-credentials`, with `--limit` and `--cursor`) is names, types and stamps only — a credential that already exists and works is a credential nobody has to store again.
- Read one with `kilasflow credential get <credentialId>` (`get-credential`); the response carries the non-secret fields as stored, `allowedDomains`, and the placeholder for what is secret.
- The catalogue is served, not guessed. `kilasflow credential types` (`list-credential-types`) returns every type and each type's editor fields, so a field name or option is read from the server rather than recalled.
- Test before saving and after saving. `kilasflow credential test <credentialId>` (`test-credential`) probes a stored one without sending the secret back; `kilasflow credential test-payload <credentialType> --file payload.json` (`test-credential-payload`) probes one that has not been saved, and a redacted field plus `credentialId` in that body resolves the stored secret so an edit is tested against what is actually held. A type with no probe answers `untestable`, which is not a failure.
- A type that signs in through OAuth, such as Google or Supabase, needs a person. Storing it takes the client id and secret; then somebody presses **Connect** on the Credentials page and allows access. Until then `kilasflow credential get` says `connected: false`, `kilasflow workflow validate` warns of it, and a run fails at that node. Ask the user for that step: no command does it. The Google nodes (Sheets, Drive, Docs, Calendar, Gmail, Tasks) also take a service account, which needs no Connect: a `googleApi` credential, and `authentication: "serviceAccount"` on the node.
- Writes are guarded verbs. `kilasflow credential create --file cred.json --yes` (`create-credential`) stores the body `{name, type, fields}` once, `kilasflow credential update <credentialId> --file cred.json --yes` (`update-credential`) replaces it, where the type is immutable after creation and a field left at the placeholder keeps its stored value, and `kilasflow credential delete <credentialId> --yes` (`delete-credential`) removes it, except that a credential a workflow still attaches is refused with `409` naming every such workflow (`kilasflow credential get <credentialId>` lists them under `usedBy`), and `--force` deletes it anyway, only after the user has seen that list; `--file -` reads the body from stdin. `kilasflow api create-credential --body @cred.json` and its siblings `update-credential --path id=<credentialId>` and `delete-credential --path id=<credentialId>` are the same operations without the verb, and they ask for the same `--yes`. The value is supplied once, by whoever owns it, and read from their own tooling or environment rather than echoed into a transcript; every value in `fields` is a `<placeholder>` in a skill. Read the request schema first with `kilasflow api create-credential --schema`. The type catalogue is served, not listed here: `kilasflow credential types` prints every type and its fields.
- Moving from n8n, the user brings the credentials with `kilasflow credential import-n8n --file credentials.json --yes` (`create-credential`), in a terminal of their own: the file holds every secret in plain text, so never read it, and never ask for it. `--preview` lists names and types, and a second run leaves what is there alone. Most moved header, bearer and basic credentials have no allowed hosts: a scoped key gets a `403` for a workflow that uses one, until the user fills them in. Afterwards `workflow import-all --connect-by-name` attaches them.
- Scope where it may be sent. `allowedDomains` holds the hosts a credential may reach; an exact entry matches one host, and a `*.` entry matches subdomains but never the bare parent (docs: concepts/credentials). An empty list means the type's default: `api.openai.com` for `openAiApi`, `openrouter.ai` for `openRouterApi`, Google's hosts for the Google types, and the host of the credential's own `baseUrl` for `telegramApi` and `wahaApi`; only the generic HTTP types are unrestricted when empty. A typed list replaces the default. An agent token may not save or run a workflow that attaches an unscoped credential to a node that calls out, so scope a generic HTTP credential before a narrowed token builds with it. This narrows the instance egress policy, never replaces it.
- Read the reference before editing a workflow. `kilasflow workflow get <workflowId>` (`get-workflow`) shows `nodes[].credentials`, and the compiler requires a non-empty reference for every credential a node type declares — `config.required` with the path `/nodes/N/credentials/<type>` when it is missing. `kilasflow.httpRequest` is the shape to have in mind: it declares `httpBasicAuth`, `httpHeaderAuth`, `httpBearerAuth`, `httpQueryAuth` and `httpCustomAuth`.
- The agent keys are the tenant's own way in. `kilasflow api-key create --label <label> --yes` (`create-api-key`) mints a key and returns it in full exactly once (`--quiet` prints the key alone); `--scope`, repeated, narrows it to `workflow:read`, `workflow:write`, `workflow:run`, `workflow:activate` (only the workflows that key made), `datastore:read` and `datastore:write`, `--workflow` binds it to one workflow and `--expires-at` retires it; leave `--scope` out for the tenant-wide key. `kilasflow api-key list` (`list-api-keys`) never includes a secret, and `kilasflow api-key revoke <keyId> --yes` (`revoke-api-key`) stops a key immediately and permanently. Both writes are guarded: mint or revoke one only when the user asked for it. A key minted with scopes is an agent token, and it cannot mint another key: that refusal is `403` with the code `scope_denied`.
- The operator key is registered at boot, not minted: it is read from the environment variable named by `auth.operator_key_env` (default `KILASFLOW_AUTH_OPERATOR_KEY`), registered in the operator tenant, and it is the credential that may provision customers. It never comes from the configuration file.
- The CLI's own credential is the one it stores for itself: `kilasflow auth login` reads the token from stdin when the flag's value is a dash, and refuses a token written on the command line at all, because it would land in shell history and the process listing. That is an identity for the CLI, not something a workflow carries.
- Credentials are optional at boot: an installation with no encryption key still starts and runs workflows, and only credential operations report that storage is unconfigured (docs: concepts/credentials).

## Decision tree

```
what are you doing?
|
+-- a workflow needs to call an API or a database
|     -> kilasflow credential list, find an id, attach it to the node
|        in the document as credentials: {"<type>": "<credentialId>"}
|        then kilasflow workflow get <workflowId> to confirm it was saved
|
+-- is this stored credential still good?
|     -> kilasflow credential test <credentialId>
|        untestable means the type has no probe, not that it failed
|
+-- check a credential before storing it
|     -> kilasflow credential test-payload <credentialType> \
|          --file payload.json
|
+-- store a new one
|     -> whoever owns the value supplies it once, into a body file
|        kilasflow credential create --file cred.json --yes
|        then kilasflow credential get <credentialId> and credential test it
|
+-- change one
|     -> kilasflow credential get <credentialId> first
|        send only the fields that change; leave the rest at the placeholder
|        kilasflow credential update <credentialId> --file cred.json --yes
|
+-- remove one
|     -> which workflows name it? kilasflow workflow get <workflowId>
|        ask the user, then kilasflow credential delete <credentialId> --yes
|
+-- which fields does a type have, and where does it go in a request?
|     -> references/CREDENTIAL_TYPES.md
|
+-- an agent needs its own way in
      -> kilasflow api-key create --label <label> --scope <scope> \
           --workflow <workflowId> --yes, then hand the key over once and record its id to revoke it later
```

## Anti-patterns

- "I'll put the value in the node's parameters" → the secret is then in the document, in every revision of it, and in every export; a credential is referenced by id → create or find the credential, attach its id in `credentials`, and leave the parameters to carry data.
- "Let me read the secret back to check it" → `get-credential` and `list-credentials` return the public half and a placeholder, and no surface returns a stored secret except the runtime's own resolution → prove it with `credential test`, or with a probe of the payload.
- "The credential test passed, so the run will" → the probe exercises the credential, not the node's parameters, the URL or the workflow's egress policy → pass the id to the node and run the workflow to a terminal status.
- "The name is the id" → a credential row is keyed by an id, and the document stores that id → take it from `credential list`, never from a name.
- "I'll scope it to the API host with a wildcard" → `*.example.com` does not match `example.com` itself → name both entries when both hosts must be reachable, and check what the node actually calls.
- "The credential type is wrong, so I'll update it" → a type is immutable after creation and an update that names a different one is refused outright → store a new credential of the type you need and point the node at it.
- "I'll delete the credential to revoke access" → the document keeps naming an id that no longer resolves, so the workflow fails at authentication → revoke the key at the provider or rotate the credential, and only delete it when nothing names it.
- "An agent key is just a key" → a key minted with `scopes` is an agent token, it cannot mint another, and it is bound to the workflow you named → mint the narrowest key for the task and record its id, because revoking it is the only way back.
- "The expired key will still work for this run" → an expired key stops authenticating, and expiry is a value the minter chose → set `expiresAt` when the task is bounded, and check `list-api-keys` before blaming the workflow.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you are storing a credential or attaching one to a node and need the request body and the `credentials` map written out |
| CREDENTIAL_TYPES.md | you need a credential type's id, its fields, which of them are secret, where its authentication is placed in a request, or whether it has a probe |
