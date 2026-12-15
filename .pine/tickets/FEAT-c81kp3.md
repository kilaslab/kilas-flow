---
id: FEAT-c81kp3
title: 'HTTP Request: generic OAuth2 and predefined-credential authentication'
status: done
priority: medium
labels:
    - n8n
    - parity
    - credentials
    - http
parent: EPIC-8rbys7
created: "2026-09-23T01:17:55Z"
updated: "2026-12-15T06:10:00Z"
---

# Description

19.7% of the sampled HTTP Request instances authenticate with `predefinedCredentialType`. It is n8n's escape hatch for every service without a node, and KilasFlow's import advice ("attach a KilasFlow credential") cannot be followed for any OAuth2 service.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-19). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** - HTTP Request can authenticate with "Predefined Credential Type" (any node's credential, e.g. `googleSheetsOAuth2Api`, `openAiApi`, `anthropicApi`) or with generic OAuth2.
- In the cache, 299 of 1,520 HTTP Request instances (19.7%, across 117 templates) use `predefinedCredentialType`, and 30 use generic `oAuth2Api`.
- This is n8n's escape hatch for every service without a node.

# Steps to Reproduce

Import one workflow with four real HTTP Request instances: predefined `openAiApi` (18862), `anthropicApi` (18911), `googleSheetsOAuth2Api` (19067), and generic `oAuth2Api` (19099).

# Expected

HTTP Request accepts a generic OAuth2 credential (auth-code/client-credentials with refresh) and any stored credential type whose auth can be applied to a request. The import diagnostic names the credential type to create.

# Actual

- Each gets the lossy note "this HTTP Request used an n8n credential. Credentials are not imported; attach a KilasFlow credential before running the workflow."
- The imported node keeps `authentication: predefinedCredentialType`, but `kilasflow.httpRequest` has no `authentication` parameter and accepts only httpBasicAuth/httpHeaderAuth/httpBearerAuth/httpQueryAuth/httpCustomAuth.
- The only OAuth2 credential types (`gmailOAuth2`, `googleDriveOAuth2Api`) cannot be attached to HTTP Request, so the advice cannot be followed for any OAuth2 service.
- Separately, the openAiApi instance is blocked: "this node sends a multipart form body, which this server does not build".

# Acceptance Criteria
- [x] A generic `oAuth2Api` credential (authorization code and client credentials, with refresh). n8n's ID and fields (grantType authorizationCode/pkce/clientCredentials, authUrl, accessTokenUrl, clientId, clientSecret, scope, authQueryParameters, authentication header/body). Connect reuses the Google popup's signed, browser-bound, single-use state and PKCE (internal/api/handlers/oauth.go); refresh and client-credentials fetch/cache/renew in internal/repository/refresh.go. Both URLs pass policy.CheckURL; token calls use the guarded client. Tests: internal/credentials/oauth2_test.go, internal/repository/refresh_oauth2_test.go, internal/api/oauth2_connect_test.go.
- [x] HTTP Request can attach any OAuth2 credential, and any stored credential whose auth can be applied to a request. `authentication` none / genericCredentialType (+ genericAuthType incl. oAuth2Api) / predefinedCredentialType (+ nodeCredentialType, any registered type with a placement that is not NeverSentOverHTTP, Google OAuth2 and pack types included); the compiler admits exactly the named type (Definition.AcceptsCredential). Tests: nodes/http_auth_test.go.
- [x] The import diagnostic names the credential type to create. `credentialIssue` says `create a KilasFlow "<DisplayName>" credential (type <id>) and attach it` or `KilasFlow has no <id> credential type`; the HTTP Request's auth notes name the type, and unknown/unsignable types block. Tests: internal/interop/n8n/http_auth_import_test.go.
- [x] Multipart form bodies are supported. `bodyType: multipart` with `formParts` (formData / formBinaryData from an item's binary property), streamed from binary storage with a Content-Length and replayable on 307/308; imported from and exported to n8n's multipart-form-data. Tests: nodes/http_auth_test.go, internal/interop/n8n/http_auth_import_test.go.

# Implementation Plan

Add a generic `oAuth2Api` credential type (the refresh flow exists for Gmail/Drive) and let HTTP Request attach any OAuth2 credential. Translate `predefinedCredentialType` into a named "attach credential of type X" issue.

# Notes

Related (from the audit): none

# Related Files

`probes/http-predefined-auth.json` (wf_01a0cbcd-db87-7cc9-b278-35a92eaf8aeb). The catalog `kilasflow.httpRequest.credentials` has 5 types. `GET /api/v1/credential-types` lists 15.

## Progress (2026-12-15)

- Added the generic `oAuth2Api` credential (internal/credentials/oauth2.go) on the Google Connect machinery: generic authorize URL (reserved parameters protected, http/https only, egress check), code exchange, refresh and client-credentials token requests with header or body client auth. Token errors carry only the status and OAuth error code. Google's token exchange now shares the same request code. No default domain scope (like httpHeaderAuth). Changing grant, either URL, client ID or scope clears stored tokens.
- HTTP Request (and the HTTP tool) gained `authentication`, `genericAuthType`, `nodeCredentialType` (internal `httpCredentialTypes` loader) and the `multipart` body type with `formParts` (nodes/http_multipart.go).
- Importer/exporter carry auth modes (pre-v3 values mapped), multipart bodies and the credential type to create; digest, OAuth1 and missing predefined types block by name.
- Web: credentials page Connect for `oAuth2Api` (generic copy, token fields hidden, no Connect for client credentials); the editor's credential picker applies parameter defaults and offers the predefined type.
- Docs: concepts/credentials.md (catalogue, default-domains table, Generic OAuth2 section), operate/security.md, guides/n8n-migration.md; regenerated API client, SDK types, API reference, node catalogue and docs facts. The docs site build was not run (cannot install offline).

# Attachments
