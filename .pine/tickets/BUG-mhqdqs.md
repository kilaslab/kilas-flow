---
id: BUG-mhqdqs
title: Pack picker fails when the base URL is on the credential (loadOptions ignores requestDefaults.baseURL)
status: todo
priority: high
labels:
    - packs
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p1
created: "2026-12-07T07:57:16Z"
updated: "2026-12-07T07:57:16Z"
---

# Problem

A pack that keeps the service address on its credential cannot feed a dynamic picker. This is the pattern that `build-nodes-for-your-api.md` recommends (`requestDefaults.baseURL: "{{ $credentials.baseUrl }}"`, with `baseUrl` a readable field of the pack credential type).

Found in the host dogfood of 2026-12-07 with a MitraChat pack: the "Channel" field (`loadOptions` with `source: "http"`, `endpoint: "/api/v1/providers"`, `credentialType: "pack.mitrachat.api"`) answered 502 "this field's option source is not a valid URL". The field then showed the raw id `prov_wa1`. The same pack sent the message correctly at run time, so only the picker path fails.

# Cause (read in code on 2026-12-07, not yet proved with a test)

`internal/loadoptions/loadoptions.go`, `buildEndpoint`: the endpoint is `loader.Endpoint`, with a prefix only from `baseUrlParameter` (a node parameter). The loader does not apply the pack's `requestDefaults.baseURL` and does not resolve `{{ $credentials.<field> }}`. A relative endpoint has no scheme and no host, so the URL check refuses it.

Today a pack has two ways out, and each is bad for a host: a literal base URL in the pack (one pack file for each environment), or a "Base URL" node parameter that the end user must fill in.

# Acceptance Criteria

- [ ] A failing test reproduces the 502 with a pack credential type that has a readable `baseUrl` and a relative `loadOptions.endpoint`.
- [ ] The loader builds the URL the same way as the run-time request: `requestDefaults.baseURL` first, with non-secret `$credentials` fields resolved from the selected credential.
- [ ] A secret field can never reach the URL. A test covers it.
- [ ] The outbound policy check (`CheckURL`) and the credential's allowed domains apply to the resolved URL.
- [ ] `nodepackgen validate` refuses a relative `loadOptions.endpoint` in a pack that has no base URL source, and names the path.
- [ ] The guide shows one complete picker example that uses the credential's base URL, and CI boots it.

# Related Files
- internal/loadoptions/loadoptions.go
- internal/nodepack/nodepack.go
- internal/property/loader.go
- docs/src/content/docs/guides/build-nodes-for-your-api.md
