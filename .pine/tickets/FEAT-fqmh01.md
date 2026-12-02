---
id: FEAT-fqmh01
title: 'Google OAuth credentials: show the redirect URI, connected state; don''t mark absent secrets ''Stored''; dialog overflow'
status: done
priority: medium
labels:
    - credentials
    - oauth
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:34:44Z"
updated: "2026-12-02T18:10:04Z"
---

# Description

A user cannot finish Google OAuth setup without reading the source to find the redirect URI, and cannot tell whether an account is connected.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-ops; finding ids: OPS-9, OPS-10). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## OPS-9: Google OAuth credentials never show the redirect URI to register, and never-connected accounts look "Stored"

*ux · medium · credentials / oauth*

**n8n:** The OAuth2 credential modal shows "OAuth Redirect URL" with a copy button (docs: "From your n8n credential, copy the OAuth Redirect URL. Paste it into the Authorized redirect URIs in Google Console") and an "Account connected" / "Reconnect" state.

**Steps to reproduce:**

1. New credential → Gmail OAuth2 (the default type in the list), name only, click "Connect with Google". 2. Set a client id and secret and call POST /credentials/{id}/oauth/start. 3. Reopen the credential with Edit. 4. Create a Drive credential with only a client id via the API.

**Actual:**

(a) Step 1 saves the credential, then shows "Google authorization failed: 422 — set a Google Cloud client id and secret on this credential, or configure the platform client (KILASFLOW_GOOGLE_CLIENT_ID)". (b) The redirect URI Google must be given is `http://127.0.0.1:18080/oauth/callback` (from the authorizeUrl), and nothing in the UI shows it. With no public URL configured it is derived from the Host header, which is also never explained. (c) GET returns `access_token`, `refresh_token` and `clientSecret` as "••••••••" even though none was ever set, so Edit shows "Stored — type to replace" for a secret that doesn't exist. Neither the list nor the dialog can say whether the Google account is connected.

**Expected:**

A read-only "OAuth redirect URL" row with a copy button, a hint when it is a loopback or private address, and a "Connected as … / Not connected" badge in the list and the dialog. Redact only secrets that are present.

**Suggested fix:**

Expose `redirectUrl` from GET /credential-types (or a new /oauth/redirect-url) and render it for OAuth types. In Redacted, return "" for absent optional secrets. Add a `connected` flag (refresh_token present) to CredentialResource.

**Evidence:**

agents/ux-ops/09-cred-google-connect-noclient.png, agents/ux-ops/10-cred-list-gmail.png; internal/credentials/credentials.go:146-170 (`Redacted` marks absent optional secrets as stored); internal/api/handlers/oauth.go:110-113 (redirect = public URL or request host).

**Related:**

none


## OPS-10: The Google credential dialog's contents overflow its panel

*bug · low · credentials*

**Steps to reproduce:**

1. /credentials → New credential. The type defaults to Gmail OAuth2. 2. Look at the right edge of the dialog.

**Actual:**

The dialog is 384 px wide (sm:max-w-sm) but its content is 455 px (scrollWidth), because the footer carries 4 buttons ("Connect with Google", "Test", "Cancel", "Save credential"). Inputs and buttons stick out past the card onto the blurred backdrop. Only the two Google types trigger it; header, Telegram and JWT stay at 384/384.

**Expected:**

The content fits the dialog, or the dialog is wider.

**Suggested fix:**

Give this Dialog.Content `sm:max-w-lg` and let Dialog.Footer wrap (`flex-wrap`), or move "Connect with Google" into the form body.

**Evidence:**

agents/ux-ops/08-cred-new-dialog.png; measured via eval (dialog 528–912 px, inputs 544–967 px).

**Related:**

none


# Acceptance Criteria
- [x] The OAuth types show a read-only "OAuth redirect URL" with a copy button, plus a hint when it is a loopback or private address
- [x] The list and the dialog show "Connected as … / Not connected" (a `connected` flag on CredentialResource)
- [x] `Redacted` returns empty for optional secrets that are absent
- [x] The Google credential dialog content fits its panel (wider dialog, or a wrapping footer)

# Implementation Plan

See each finding's suggested fix above.

# Notes

## Progress 2026-12-03 (branch work-credential-form)

- `GET /credential-types` reports `oauthRedirectUrl` for the four Google types, built by the function Connect sends to Google with. The form shows it with a copy button and a note for a loopback or private address.
- Found on the way: without `server.public_url`, Connect always sent `redirect_uri=http://localhost/oauth/callback` (no port). The start input read the host from a `header:"Host"` parameter, which is always empty because the server moves Host out of the header map. Both the catalogue and Connect now read the request's own host and TLS state, as the callback does. Checked against a running binary before and after.
- `CredentialResource.connected` (OAuth types only): true when the store recorded a refresh token as set. It reads the set-secrets record, decrypts nothing and returns no token. A row from before that record existed falls back to the non-secret `expiry` Connect writes.
- The list and the dialog show "Connected" or "Not connected". **Criterion 2 is left open:** there is no "Connected as <account>", because no account identity is stored. Showing one needs a new non-secret field and an identity call to Google after the code exchange (the Gmail profile or Drive about endpoint, by type). That is a product decision.
- `Redacted` now treats its input as the whole payload: an optional secret that is absent or empty reads as empty. `RedactedRecord`, its only caller and the one the API uses, no longer depends on it for secrets; a row with no set-secrets record still masks every secret. The API case in OPS-9 (c) was already fixed for saved rows by BUG-49vf3j.
- The credential dialog is `sm:max-w-lg`, the footer wraps, and Connect with Google moved into the form beside the connection state. No control leaves the panel at 1280 or 390 px in either theme.

## Progress 2026-12-03 (branch work-credential-finish): criterion 2

- After the code exchange the callback asks Google which account signed in, with the scopes each type already has and no new one: Gmail `users/me/profile` for `gmailOAuth2`; Drive `about?fields=user(emailAddress)` for `googleDriveOAuth2Api`, `googleSheetsOAuth2Api` and `googleSheetsTriggerOAuth2Api` (the Sheets defaults include `drive.metadata.readonly`). All four types can yield an identity under their default scope. One whose scope was edited to drop the Gmail or Drive scope cannot, and stays at "Connected".
- The address is stored as the non-secret field `account` and returned as `connectedAs`. The call goes through the same guarded client as the token exchange, held to the host it is sent to, with a 5 second limit. A failed call does not fail the connection: it stores an empty account, so a reconnect never keeps the previous address.
- Only Connect writes `account`: create and update drop a value a client sends. The store clears it when the refresh token is cleared or the client ID changes.
- The list and the dialog show the badge "Connected" followed by "as <address>", cut short with the full address in the title when it does not fit; "Connected" alone for a row with no address; "Not connected" otherwise.
- Not verified against Google itself: the two identity endpoints are exercised against a stub (`internal/api/oauth_test.go`, `internal/credentials/oauth_test.go`), and the e2e check of the label answers the listing from the test, because the suite cannot sign in to Google.
- Also from the review: the JWT form shows Secret for a passphrase and the two PEM fields for a PEM key. `Field.visibleWhen` carries the rule the type already declared.

# Related Files

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (5):
  - `28533a26` — merge: credential refusals under their field, Connected as, JWT fields by key type (FEAT-tjcr13, FEAT-fqmh01)
  - `054d3907` — FEAT-tjcr13, FEAT-fqmh01: located credential errors, "Connected as", JWT field visibility
  - `34e4bc6a` — merge: typed credential inputs, OAuth redirect URL and connected state (FEAT-wcr6en, FEAT-fqmh01)
  - `680841c9` — FEAT-wcr6en, FEAT-fqmh01: typed credential inputs, OAuth redirect URL and connected state
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    5 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    7 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 ...
 1799 files changed, 308183 insertions(+), 9034 deletions(-)
```
