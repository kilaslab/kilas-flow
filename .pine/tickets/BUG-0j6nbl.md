---
id: BUG-0j6nbl
title: Packs, the OpenAPI generator, OAuth sign-in and agent tools send and say what they mean
status: done
priority: medium
labels:
    - nodepacks
    - credentials
    - ai
created: "2026-12-26T15:00:00Z"
updated: "2026-12-26T17:30:00Z"
---

# Description

The second round of the bug hunt, on the fixes of the first round merged together, found eight problems outside the areas of the first round:

- `nodepackgen` left out the parameters an OpenAPI document shares between operations or names with `$ref`, so `{id}` stayed in the address of a request, and its report did not say so.
- The filters of the WAHA messages operations were sent as one value called `filter`, which WAHA ignores.
- A JSON field of a pack whose value is text, as every n8n import writes it, was sent as text and not as the list or object it spells.
- A run whose Google sign-in was over failed with `invalid_grant` and no word on what to do.
- The editor said nothing after a sign-in was refused or cancelled at the provider.
- The Gmail trigger ran for spam and trash with "Include spam and trash" off, and the option had no effect beside another filter.
- A polling trigger whose service did not answer held up every other polling trigger of the server.
- The arguments of an agent's tool changed their order from call to call, so a provider could not reuse its prompt cache.

# Acceptance Criteria
- [x] A generated operation has the parameters of its path and its references, and one with an address that cannot be filled is left out with a note: the tests in `cmd/nodepackgen/generate_test.go`
- [x] WAHA gets the message filters under its own names, and a JSON field as the value it spells: the tests in `packs/waha/waha_test.go`
- [x] A sign-in that is over says to connect the credential again: `internal/repository/refresh_oauth2_test.go`
- [x] The editor gets the reason of a refused sign-in: `internal/api/oauth2_connect_test.go`
- [x] Spam starts a workflow only when included: `TestGmailTriggerLeavesSpamOutUnlessIncluded`
- [x] A slow poll does not hold up the others, and polls beside each other have a bound that follows the memory, one claim each and room for every workspace: `TestASlowPollDoesNotHoldUpTheOthers`, `internal/poller/places_test.go`
- [x] A tool's arguments keep one order: `internal/ai/fromai_test.go`

# Notes

- A workflow whose WAHA message filter was set before now gets the filtered messages.
- A list in the query of a pack's request is still sent as JSON text.

# Related Files
cmd/nodepackgen/openapi.go, cmd/nodepackgen/generate.go, packs/waha/pack-202502.json, internal/routing/request.go, internal/credentials/oauth2.go, internal/repository/refresh.go, internal/api/handlers/oauth.go, internal/ai/fromai.go, internal/poller/poller.go, internal/repository/polls.go, cmd/kilasflow/memory.go, nodes/gmail.go
