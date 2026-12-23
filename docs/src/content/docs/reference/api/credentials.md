---
title: Credentials
description: "Credential types and stored credentials. No operation returns a secret."
sidebar:
  order: 3
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List credential types

`GET /api/v1/credential-types` (`list-credential-types`)

Returns the server-defined credential types and their editor field metadata.

```sh
curl "$KILASFLOW_HOST/api/v1/credential-types" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
[
  {
    "defaultDomainPatterns": [
      "string"
    ],
    "defaultDomains": [
      "string"
    ],
    "defaultDomainsFrom": "string",
    "description": "string",
    "displayName": "string",
    "fields": [
      {
        "default": "string",
        "description": "string",
        "key": "string",
        "kind": "string",
        "label": "string",
        "masked": false,
        "options": [
          {
            "label": "string",
            "value": "string",
            "visibleWhen": [
              {
                "equals": null,
                "key": "string"
              }
            ]
          }
        ],
        "required": false,
        "secret": false,
        "visibleWhen": [
          {
            "equals": null,
            "key": "string"
          }
        ]
      }
    ],
    "id": "string",
    "oauthRedirectUrl": "https://flows.example",
    "testable": false
  }
]
```

Can be missing: `defaultDomainPatterns`, `defaultDomains`, `defaultDomainsFrom`, `description`, `oauthRedirectUrl`.

| Field | Description |
| --- | --- |
| `defaultDomainPatterns` | Hosts of the default scope when the defaultDomainsFrom field holds one label of them rather than a URL, with {field} where its value goes, such as sts.{region}.amazonaws.com. |
| `defaultDomains` | Hosts a credential of this type is confined to when it is saved with no allowed domains. |
| `defaultDomainsFrom` | Field whose URL host is the default scope when the credential is saved with no allowed domains. |
| `oauthRedirectUrl` | Redirect URI to register with the OAuth provider for this type: server.public_url when set, otherwise the address this request arrived at. Present only for an OAuth type. |
| `testable` | Whether this server can test a credential of this type; one that cannot is answered untestable. |

**Embed sessions** need `workflow:read`.

## Test an unsaved credential

`POST /api/v1/credential-types/{type}/test` (`test-credential-payload`)

Runs a credential type's probe against a payload that has not been saved.

Send credentialId alongside the redaction placeholder to test an edit against stored secrets. A placeholder is filled only while host, port, baseUrl and url match the stored values, and a test that uses a stored secret runs under the stored allowedDomains narrowed by the ones sent. A tenant runs at most four tests at once; one more is answered 429.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credential-types/{type}/test" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"fields":{"apiKey":"sk-..."}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `type` | path | string, required | Credential type ID. |

| Body field | Type | Description |
| --- | --- | --- |
| `allowedDomains` | array of string | Hosts the probe may reach. Empty means the type's default scope, or any host for a type that has none, unless a stored secret was used: the stored credential's effective scope then applies, narrowed by these. |
| `credentialId` | string | Stored credential the redaction placeholder resolves against. It must name a credential of this type in the caller's tenant. |
| `fields` | object, required | Field values to test. Send the redaction placeholder to use a stored secret. |

**Answers** `200`:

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

Can be missing: `detail`, `resolvedFromStorage`, `untestable`.

## List credentials

`GET /api/v1/credentials` (`list-credentials`)

Returns stored credentials without any secret value.

```sh
curl "$KILASFLOW_HOST/api/v1/credentials" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `limit` | query | integer | Maximum credentials to return (default 100). |
| `cursor` | query | string | Opaque cursor from a previous listing's X-Next-Cursor header. |

**Answers** `200`:

```json
[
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
]
```

Can be missing: `connected`, `connectedAs`, `usedBy`.

| Field | Description |
| --- | --- |
| `allowedDomains` | Hosts this credential may be sent to, including its type's default when none were saved. Empty means any host. |
| `connected` | For an OAuth credential, whether an account is connected: a refresh token is stored. Left out for a type that does not sign in through OAuth. |
| `connectedAs` | Email address of the connected account, recorded when Connect finished. Left out for a credential that is not connected, one connected before the address was recorded, and one whose provider did not name the account. |
| `usedBy` | Workflows whose draft or published version attaches this credential. Returned by a single read only, and left out when nothing uses it or the caller's API key is scoped. |

**Embed sessions** need `workflow:read`. The list holds only the credentials the session’s [confinement](/guides/embed-sessions/#confinement) allows.

## Create a credential

`POST /api/v1/credentials` (`create-credential`)

Stores an encrypted credential payload.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credentials" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "name": "Acme",
  "type": "httpHeaderAuth",
  "fields": {
    "name": "X-Api-Key",
    "value": "secret"
  },
  "allowedDomains": [
    "api.acme.example"
  ]
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail. |

| Body field | Type | Description |
| --- | --- | --- |
| `allowedDomains` | array of string | Hosts this credential may be sent to. An empty list means the type's default scope, or any host for a type that has none. On update, leaving this out keeps the stored scope and an explicit empty list resets it to that default. |
| `fields` | object, required | Field values for the credential type. On create, every value is stored as sent and the redaction placeholder is refused. On update, a field left out, or sent as the redaction placeholder, keeps its stored value; send an empty string to clear one. |
| `name` | string, required | Display name, trimmed of surrounding whitespace and at most 120 characters. An update that sends back a credential's current name is accepted even if that name is longer, so credentials saved before the limit keep working. |
| `type` | string | Credential type ID; immutable after creation. |

**Answers** `201` with one object of the list that [List credentials](#list-credentials) answers.

## Get a credential

`GET /api/v1/credentials/{id}` (`get-credential`)

Returns one credential without any secret value.

```sh
curl "$KILASFLOW_HOST/api/v1/credentials/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Credential identifier. |

**Answers** `200` with one object of the list that [List credentials](#list-credentials) answers.

## Update a credential

`PUT /api/v1/credentials/{id}` (`update-credential`)

Replaces the name, and the scope and fields the request sends.

A field or scope the request leaves out keeps its stored value. An update that moves where the stored secrets are sent must send every stored secret again in the same request (typed again, or cleared with an empty string), or it is refused with 422 and one error on each fields.\<key> not sent: a stored secret is not sent where it was not saved for. It moves them when a field the type declares as its address (its defaultDomainsFrom field, url, baseUrl, host, port, or a field its test URL builds the host from; for oAuth2Api, accessTokenUrl and authUrl) points at another origin (scheme, host or port), or when allowedDomains admits a host the stored scope did not. Such a move clears the tokens Connect stored for a Google or OAuth2 credential.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/credentials/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"Acme","fields":{"value":"new-secret"}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Credential identifier. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail. |

| Body field | Type | Description |
| --- | --- | --- |
| `allowedDomains` | array of string | Hosts this credential may be sent to. An empty list means the type's default scope, or any host for a type that has none. On update, leaving this out keeps the stored scope and an explicit empty list resets it to that default. |
| `fields` | object, required | Field values for the credential type. On create, every value is stored as sent and the redaction placeholder is refused. On update, a field left out, or sent as the redaction placeholder, keeps its stored value; send an empty string to clear one. |
| `name` | string, required | Display name, trimmed of surrounding whitespace and at most 120 characters. An update that sends back a credential's current name is accepted even if that name is longer, so credentials saved before the limit keep working. |
| `type` | string | Credential type ID; immutable after creation. |

**Answers** `200` with one object of the list that [List credentials](#list-credentials) answers.

## Delete a credential

`DELETE /api/v1/credentials/{id}` (`delete-credential`)

Permanently removes a stored credential. A credential that a workflow's draft or published version attaches is not deleted: the request is refused with 409, one error per workflow, unless force=true is sent.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/credentials/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Credential identifier. |
| `force` | query | boolean | Delete the credential even though workflows attach it. Without it, deleting a credential in use is refused with 409 and the workflows named. |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail. |

**Answers** `204` with no body.

## Test a credential

`POST /api/v1/credentials/{id}/test` (`test-credential`)

Runs the credential type's declared probe and reports pass or fail. No secret and no remote response body is returned.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credentials/{id}/test" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required |  |
| `X-KilasFlow-Skills-Used` | header | string | Comma-separated names of the skills an agent used to make this call, recorded on the credential's audit trail. |

**Answers** `200` with the same body as [Test an unsaved credential](#test-an-unsaved-credential).

## Start OAuth Connect

`POST /api/v1/credentials/{id}/oauth/start` (`start-credential-oauth`)

Returns the authorization URL for this credential: Google's for a Google type, the tenant's Microsoft identity platform endpoint for a Microsoft type, Reddit's for the Reddit type, Slack's for the Slack OAuth2 type, Supabase's for the Supabase OAuth2 type, the credential's own Authorization URL for a generic OAuth2 credential (oAuth2Api) whose grant is authorization code or PKCE.

Open it in a popup (window.open), not an iframe: providers block OAuth inside frames. The response also sets an HttpOnly cookie that binds the sign-in to this browser: the callback completes only in the browser that made this request, and only once. The authorization request uses PKCE (S256), except Reddit's, which documents none, and Slack's, which offers PKCE only to apps declared public clients; both codes are useless without the client secret only the server holds.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/credentials/{id}/oauth/start" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Credential identifier. |
| `Origin` | header | string |  |
| `Referer` | header | string |  |

**Answers** `200`:

```json
{
  "authorizeUrl": "https://flows.example"
}
```

| Field | Description |
| --- | --- |
| `authorizeUrl` | The provider's authorization URL: Google's, the Microsoft tenant's, Reddit's, Slack's, Supabase's, or the generic OAuth2 credential's own. Open it with window.open, never in an iframe. |
