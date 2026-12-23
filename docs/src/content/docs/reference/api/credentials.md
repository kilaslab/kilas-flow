---
title: Credentials
description: "Credential types and stored credentials. Reads never return values. Generated from the live OpenAPI document."
sidebar:
  order: 3
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Credential types and stored credentials. Reads never return values.

## List credential types (`list-credential-types`)

`GET /api/v1/credential-types`

Returns the server-defined credential types and their editor field metadata.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/credential-types" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `workflow:read` (every other workflow scope carries it). Schemas, never values: the editor reads it on every load to render a node’s credential field.

## Test an unsaved credential (`test-credential-payload`)

`POST /api/v1/credential-types/{type}/test`

Runs a credential type's probe against a payload that has not been saved. Send credentialId alongside the redaction placeholder to test an edit against stored secrets. A placeholder is filled only while host, port, baseUrl and url match the stored values, and a test that uses a stored secret runs under the stored allowedDomains narrowed by the ones sent. A tenant runs at most four tests at once; one more is answered 429.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `type` | path | yes | string | Credential type ID |

Request body: `application/json` — `TestPayloadBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `allowedDomains` | no | `array or null` | Hosts the probe may reach. Empty means the type's default scope, or any host for a type that has none, unless a stored secret was used: the stored credential's effective scope then applies, narrowed by these. |
| `credentialId` | no | `string` | Stored credential the redaction placeholder resolves against. It must name a credential of this type in the caller's tenant. |
| `fields` | yes | `object` | Field values to test. Send the redaction placeholder to use a stored secret. |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `TestCredentialResource` |
| `default` | Error | `application/problem+json` |

Fields of the `TestCredentialResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `detail` | no | `string` | — |
| `ok` | yes | `boolean` | — |
| `resolvedFromStorage` | no | `array or null` | — |
| `untestable` | no | `boolean` | — |

Request (minimal — required fields only):

```json
{
  "fields": {}
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "detail": "string",
  "ok": false,
  "resolvedFromStorage": [
    "string"
  ],
  "untestable": false
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credential-types/{type}/test" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"fields":{}}'
```

Embed: Deny — `403` “This embed session cannot use this endpoint.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).

## List credentials (`list-credentials`)

`GET /api/v1/credentials`

Returns stored credentials without any secret value.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | no | integer | Maximum credentials to return (default 100) |
| `cursor` | query | no | string | Opaque cursor from a previous listing's X-Next-Cursor header |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/credentials" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const credentials = await client.listCredentials(); // names only; values never leave the server
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/credentials")
```

:::

Embed: Allow with `workflow:read` (every other workflow scope carries it). Names only, to render a credential picker; values are never returned. The handler narrows the list to the credentials the session’s confinement allows.

## Create a credential (`create-credential`)

`POST /api/v1/credentials`

Stores an encrypted credential payload.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail |

Request body: `application/json` — `CredentialBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `allowedDomains` | no | `array or null` | Hosts this credential may be sent to. An empty list means the type's default scope, or any host for a type that has none. On update, leaving this out keeps the stored scope and an explicit empty list resets it to that default. |
| `fields` | yes | `object` | Field values for the credential type. On create, every value is stored as sent and the redaction placeholder is refused. On update, a field left out, or sent as the redaction placeholder, keeps its stored value; send an empty string to clear one. |
| `name` | yes | `string` | Display name, trimmed of surrounding whitespace and at most 120 characters. An update that sends back a credential's current name is accepted even if that name is longer, so credentials saved before the limit keep working. |
| `type` | no | `string` | Credential type ID; immutable after creation |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `CredentialResource` |
| `default` | Error | `application/problem+json` |

Fields of the `CredentialResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `allowedDomains` | yes | `array or null` | Hosts this credential may be sent to, including its type's default when none were saved. Empty means any host. |
| `connected` | no | `boolean` | For an OAuth credential, whether an account is connected: a refresh token is stored. Left out for a type that does not sign in through OAuth. |
| `connectedAs` | no | `string` | Email address of the connected account, recorded when Connect finished. Left out for a credential that is not connected, one connected before the address was recorded, and one whose provider did not name the account. |
| `createdAt` | yes | `string` | — |
| `fields` | yes | `object` | — |
| `id` | yes | `string` | — |
| `name` | yes | `string` | — |
| `type` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |
| `usedBy` | no | `array or null` | Workflows whose draft or published version attaches this credential. Returned by a single read only, and left out when nothing uses it or the caller's API key is scoped. |

Request (minimal — required fields only):

```json
{
  "fields": {},
  "name": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "allowedDomains": [
    "string"
  ],
  "connected": false,
  "connectedAs": "string",
  "createdAt": "2026-01-02T15:04:05Z",
  "fields": {},
  "id": "string",
  "name": "string",
  "type": "string",
  "updatedAt": "2026-01-02T15:04:05Z",
  "usedBy": [
    {
      "active": false,
      "name": "string",
      "nodes": [
        "string"
      ],
      "workflowId": "string"
    }
  ]
}
```

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/credentials" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"fields":{},"name":"string"}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const credential = await client.createCredential({
  name: "Acme production", type: "httpHeaderAuth",
  fields: { name: "X-Api-Key", value: apiKey },
});
```

```go title="Go"
payload, _ := json.Marshal(map[string]any{"name": "Acme production", "type": "httpHeaderAuth", "fields": map[string]string{"name": "X-Api-Key", "value": apiKey}})
resp, err := http.Post(baseURL+"/api/v1/credentials", "application/json", bytes.NewReader(payload))
```

:::

Embed: Deny — `403` “This embed session cannot manage credentials.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).

## Get a credential (`get-credential`)

`GET /api/v1/credentials/{id}`

Returns one credential without any secret value.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Credential identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `CredentialResource` |
| `default` | Error | `application/problem+json` |

Fields of the `CredentialResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `allowedDomains` | yes | `array or null` | Hosts this credential may be sent to, including its type's default when none were saved. Empty means any host. |
| `connected` | no | `boolean` | For an OAuth credential, whether an account is connected: a refresh token is stored. Left out for a type that does not sign in through OAuth. |
| `connectedAs` | no | `string` | Email address of the connected account, recorded when Connect finished. Left out for a credential that is not connected, one connected before the address was recorded, and one whose provider did not name the account. |
| `createdAt` | yes | `string` | — |
| `fields` | yes | `object` | — |
| `id` | yes | `string` | — |
| `name` | yes | `string` | — |
| `type` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |
| `usedBy` | no | `array or null` | Workflows whose draft or published version attaches this credential. Returned by a single read only, and left out when nothing uses it or the caller's API key is scoped. |

Response (skeleton — every field, placeholder values):

```json
{
  "allowedDomains": [
    "string"
  ],
  "connected": false,
  "connectedAs": "string",
  "createdAt": "2026-01-02T15:04:05Z",
  "fields": {},
  "id": "string",
  "name": "string",
  "type": "string",
  "updatedAt": "2026-01-02T15:04:05Z",
  "usedBy": [
    {
      "active": false,
      "name": "string",
      "nodes": [
        "string"
      ],
      "workflowId": "string"
    }
  ]
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/credentials/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot use this endpoint.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).

## Update a credential (`update-credential`)

`PUT /api/v1/credentials/{id}`

Replaces the name, and the scope and fields the request sends. A field or scope the request leaves out keeps its stored value. An update that moves where the stored secrets are sent must send every stored secret again in the same request (typed again, or cleared with an empty string), or it is refused with 422 and one error on each fields.<key> not sent: a stored secret is not sent where it was not saved for. It moves them when a field the type declares as its address (its defaultDomainsFrom field, url, baseUrl, host, port, or a field its test URL builds the host from; for oAuth2Api, accessTokenUrl and authUrl) points at another origin (scheme, host or port), or when allowedDomains admits a host the stored scope did not. Such a move clears the tokens Connect stored for a Google or OAuth2 credential.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Credential identifier |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail |

Request body: `application/json` — `CredentialBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `allowedDomains` | no | `array or null` | Hosts this credential may be sent to. An empty list means the type's default scope, or any host for a type that has none. On update, leaving this out keeps the stored scope and an explicit empty list resets it to that default. |
| `fields` | yes | `object` | Field values for the credential type. On create, every value is stored as sent and the redaction placeholder is refused. On update, a field left out, or sent as the redaction placeholder, keeps its stored value; send an empty string to clear one. |
| `name` | yes | `string` | Display name, trimmed of surrounding whitespace and at most 120 characters. An update that sends back a credential's current name is accepted even if that name is longer, so credentials saved before the limit keep working. |
| `type` | no | `string` | Credential type ID; immutable after creation |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `CredentialResource` |
| `default` | Error | `application/problem+json` |

Fields of the `CredentialResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `allowedDomains` | yes | `array or null` | Hosts this credential may be sent to, including its type's default when none were saved. Empty means any host. |
| `connected` | no | `boolean` | For an OAuth credential, whether an account is connected: a refresh token is stored. Left out for a type that does not sign in through OAuth. |
| `connectedAs` | no | `string` | Email address of the connected account, recorded when Connect finished. Left out for a credential that is not connected, one connected before the address was recorded, and one whose provider did not name the account. |
| `createdAt` | yes | `string` | — |
| `fields` | yes | `object` | — |
| `id` | yes | `string` | — |
| `name` | yes | `string` | — |
| `type` | yes | `string` | — |
| `updatedAt` | yes | `string` | — |
| `usedBy` | no | `array or null` | Workflows whose draft or published version attaches this credential. Returned by a single read only, and left out when nothing uses it or the caller's API key is scoped. |

Request (minimal — required fields only):

```json
{
  "fields": {},
  "name": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "allowedDomains": [
    "string"
  ],
  "connected": false,
  "connectedAs": "string",
  "createdAt": "2026-01-02T15:04:05Z",
  "fields": {},
  "id": "string",
  "name": "string",
  "type": "string",
  "updatedAt": "2026-01-02T15:04:05Z",
  "usedBy": [
    {
      "active": false,
      "name": "string",
      "nodes": [
        "string"
      ],
      "workflowId": "string"
    }
  ]
}
```

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/credentials/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"fields":{},"name":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage credentials.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).

## Delete a credential (`delete-credential`)

`DELETE /api/v1/credentials/{id}`

Permanently removes a stored credential. A credential that a workflow's draft or published version attaches is not deleted: the request is refused with 409, one error per workflow, unless force=true is sent.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Credential identifier |
| `force` | query | no | boolean | Delete the credential even though workflows attach it. Without it, deleting a credential in use is refused with 409 and the workflows named. |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/credentials/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage credentials.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).

## Test a credential (`test-credential`)

`POST /api/v1/credentials/{id}/test`

Runs the credential type's declared probe and reports pass or fail. No secret and no remote response body is returned.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string |  |
| `X-KilasFlow-Skills-Used` | header | no | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `TestCredentialResource` |
| `default` | Error | `application/problem+json` |

Fields of the `TestCredentialResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `detail` | no | `string` | — |
| `ok` | yes | `boolean` | — |
| `resolvedFromStorage` | no | `array or null` | — |
| `untestable` | no | `boolean` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "detail": "string",
  "ok": false,
  "resolvedFromStorage": [
    "string"
  ],
  "untestable": false
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credentials/{id}/test" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage credentials.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).

## Start OAuth Connect (`start-credential-oauth`)

`POST /api/v1/credentials/{id}/oauth/start`

Returns the authorization URL for this credential: Google's for a Google type, the tenant's Microsoft identity platform endpoint for a Microsoft type, Reddit's for the Reddit type, Slack's for the Slack OAuth2 type, Supabase's for the Supabase OAuth2 type, the credential's own Authorization URL for a generic OAuth2 credential (oAuth2Api) whose grant is authorization code or PKCE. Open it in a popup (window.open), not an iframe: providers block OAuth inside frames. The response also sets an HttpOnly cookie that binds the sign-in to this browser: the callback completes only in the browser that made this request, and only once. The authorization request uses PKCE (S256), except Reddit's, which documents none, and Slack's, which offers PKCE only to apps declared public clients; both codes are useless without the client secret only the server holds.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Credential identifier |
| `Origin` | header | no | string |  |
| `Referer` | header | no | string |  |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `OauthStartResource` |
| `default` | Error | `application/problem+json` |

Fields of the `OauthStartResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `authorizeUrl` | yes | `string` | The provider's authorization URL: Google's, the Microsoft tenant's, Reddit's, Slack's, Supabase's, or the generic OAuth2 credential's own. Open it with window.open, never in an iframe. |

Response (skeleton — every field, placeholder values):

```json
{
  "authorizeUrl": "https://flows.example"
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credentials/{id}/oauth/start" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage credentials.” Creating, changing and testing credentials stays with the host’s own key. A confined session attaches only credentials its confinement already references or its host declared at mint — see [Embedding and multi-tenancy](/guides/embedding/).
