---
title: Credentials
description: Store the keys and sign-ins your workflows use, and decide where each one may be sent.
sidebar:
  order: 6
---

A **credential** holds what a workflow needs to sign in to another service: an API
key, a password or an OAuth sign-in. You store it once, and nodes refer to it by its
ID. The workflow itself never contains the secret, so you can export it and hand it to
somebody.

## Add a credential

1. Open **Credentials** in the dashboard and press **New credential**, or choose
   **New … credential** at the end of a node's credential picker.
2. Pick the type and fill in the fields. [Credential
   types](/reference/credential-types/) says where to find each key.
3. Press **Test**. It calls the service with what you typed.
4. Press **Save credential**.

![The Credentials page: 1, Credentials in the menu. 2, New credential](../../../assets/guides/credentials-light.webp)

![A new Bearer credential: 1, Allowed hosts. 2, Save credential](../../../assets/guides/credential-form-light.webp)

![A Telegram node: 1, the credential picker. 2, New Telegram credential at the end of its list](../../../assets/guides/credential-picker-light.webp)

:::caution[Fill in Allowed hosts]
A generic HTTP or OAuth2 credential goes to any host a workflow names. Anyone who can
edit a workflow could then send it to their own server and read it. [List the
hosts](#where-a-credential-may-be-sent) before you let other people edit workflows.
:::

Over the API it is one request, and the answer holds the `id`:

```bash
curl -X POST "$KILASFLOW_HOST/api/v1/credentials" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name": "OpenAI", "type": "openAiApi", "fields": {"apiKey": "sk-…"}}'
```

In a workflow document, a node names it by type and ID:
`"credentials": {"openAiApi": "cred_…"}`.

### An API that has no node of its own

On the HTTP Request node, set **Authentication** to *A service’s own credential* and
pick the service under **Credential type**. The list has every type that can sign a
request. A Notion or GitHub credential also works here, for the calls their nodes don't
make.

![The settings of an HTTP Request node: 1, Authentication. 2, Credential type, here Notion](../../../assets/guides/credential-predefined-light.webp)

For any other service pick Basic, Header, Bearer, Query, Custom or OAuth2 in the same
list, and fill in **Allowed hosts** on the credential.

## Connect an account

Google, Microsoft, Slack, Reddit, Supabase and generic OAuth2 credentials sign in through
an app that you register with the provider. The steps are the same for each:

1. Set [`server.public_url`](/operate/configuration-reference/#serverpublic_url) to the
   address people open KilasFlow at. Providers accept a public `https` address. Google,
   Microsoft and Reddit also take `localhost`, for a browser on the same machine.
2. Start a new credential. The form shows an **OAuth redirect URL**, which is that
   address with `/oauth/callback`.
3. Register an app with the provider, give it that URL, and copy its client ID and
   secret into the form.
4. Press **Connect**. The form saves the credential and opens the provider's sign-in in
   a popup. Afterwards it reads **Connected**.

When you change the scopes, the client ID or the tenant, save first and then press
**Reconnect**. New scopes hold only after that. KilasFlow renews the token by itself.

If Connect fails:

- **No popup opens.** Allow popups for the site.
- **The popup returns and is refused.** Finish the sign-in within ten minutes, in the
  browser that started it. Each sign-in works once. Behind a proxy that rewrites `Host`,
  set `server.public_url`.
- **It "cannot stay connected".** The provider sent no refresh token for this account.
  Allow offline access and press **Connect** again.
- **`outbound.allowed_hosts` is set.** It must name the provider's sign-in and API hosts
  too.

### Google Connect

At Google, once for all your Google credentials:

1. In the [Google Cloud console](https://console.cloud.google.com/), create a project.
2. Enable the APIs of the services you need, from the table below.
3. Set up the consent screen. While it is in *Testing*, add your own address as a test
   user.
4. Create an OAuth client of the type **Web application**. Under its authorized redirect
   URIs, add the **OAuth redirect URL** that the KilasFlow form shows. Google then gives
   you a client ID and a client secret.

In KilasFlow, for each credential:

1. Choose the type, such as *Google Sheets OAuth2*. **Copy** next to the redirect URL
   copies it for the step above.
2. Paste the client ID and the client secret. One client serves every Google type.
3. Press **Connect with Google** and choose your account in the popup.

![A new Google Sheets credential: 1, the OAuth redirect URL to give to Google. 2, the client ID and secret that Google gives you. 3, Connect with Google](../../../assets/guides/credential-google-light.webp)

Once it has worked, the form names the account:

![The Google account of a credential: Connected, with the address it signed in as](../../../assets/guides/credential-connected-light.webp)

| Credential | Enable in the project | Scopes it asks for |
| --- | --- | --- |
| Gmail OAuth2 | Gmail API | `gmail.modify`. Add `https://mail.google.com/` to delete messages or threads for good, past the trash. |
| Google Drive OAuth2 | Google Drive API | `drive` |
| Google Sheets OAuth2 | Google Sheets API, Google Drive API | `spreadsheets`, `drive.metadata.readonly`, `drive.file` |
| Google Sheets Trigger OAuth2 | Google Sheets API, Google Drive API | `spreadsheets.readonly`, `drive.metadata.readonly` |
| Google Calendar OAuth2 | Google Calendar API | `calendar` |
| Google Docs OAuth2 | Google Docs API, Google Drive API | `documents`, `drive.file` |
| Google Tasks OAuth2 | Google Tasks API | `tasks` |
| Google Analytics OAuth2 | Google Analytics Data API, Google Analytics Admin API | `analytics.readonly` |
| YouTube OAuth2 | YouTube Data API v3 | `youtube`. Add `youtube.force-ssl` to call captions or comments with HTTP Request. |
| Google Ads OAuth2 | Google Ads API | `adwords`. Also needs the **Developer token** of your manager account. |
| Google OAuth2 API | The API you call | The ones you write in **Scope** |

While the consent screen is in *Testing*, only the test users you list can sign in, and
Google ends each sign-in after seven days. Publish the app, or make it *Internal* in a
Google Workspace, before you rely on it.

An operator can register one client for everybody and set
[`google.client_id`](/operate/configuration-reference/#googleclient_id) and its secret.
Client ID and secret may then stay empty on a credential.

### Microsoft

Register an app in Microsoft Entra ID, add the redirect URL as a **Web** redirect URI,
and create a client secret. Copy its *value*, not its ID. The secret expires on the date
you chose, so make a new one before then.

| Credential | Scopes it asks for | What it reaches |
| --- | --- | --- |
| Microsoft Outlook OAuth2 | `Mail.ReadWrite`, `Mail.Send` | The signed-in mailbox, or a shared one |
| Microsoft Excel OAuth2 | `Files.ReadWrite` | Workbooks in the account's own OneDrive |

Both also ask for `openid`, `offline_access` and `User.Read`. Leave **Tenant** at
`common` for work and personal accounts. Use `organizations`, `consumers` or your
directory's ID or domain to narrow it.

For a shared mailbox, turn on **Use shared mailbox** and fill in its address. Add
`Mail.ReadWrite.Shared` and `Mail.Send.Shared` to **Scope** before you connect.

### Slack Connect

For one workspace of your own, the plain *Slack* type (`slackApi`) is less work: install
your app and paste its bot token. The Slack Trigger takes only that type, with the app's
signing secret.

To let people sign in, use *Slack OAuth2 API* (`slackOAuth2Api`):

1. Create an app at `api.slack.com/apps`.
2. Add the redirect URL under **OAuth & Permissions**. Slack accepts only `https`.
3. Copy the client ID and secret from **Basic Information**.

- **Bot scopes** start as what the Slack node needs: `chat:write`,
  `chat:write.customize`, `channels:read`, `channels:history`, `groups:read`,
  `groups:history`, `im:history`, `mpim:history`, `users:read` and `users.profile:read`.
- **User scopes** start as `search:read`. Message search needs it. Clear the field to ask
  for none.

Message search works only with a user token. With the plain *Slack* type, paste one
(`xoxp-…`) instead of the bot token.

If Slack refuses, the popup shows Slack's error code. If your app has token rotation on,
the server renews the tokens. Without it they don't expire.

### Reddit

Create an app of the type **web app** at `reddit.com/prefs/apps`. Its client ID stands
under the app's name. An installed or script app has no secret and cannot connect. Reddit
may ask you to request API access first. The credential asks for `identity`, `edit`,
`history`, `mysubreddits`, `read` and `submit`.

### Generic OAuth2

For any other provider, use *OAuth2 API* (`oAuth2Api`) with the provider's own URLs.

| Grant type | Use it when | How the token arrives |
| --- | --- | --- |
| Authorization code | A person signs in | Press **Connect** |
| PKCE | A person signs in, and the client may have no secret | Press **Connect** |
| Client credentials | Nobody signs in | The server fetches it when first used |

The token goes out as `Authorization: Bearer …`. Fill in **Allowed hosts** with the API's
host. The list does not cover the token request, so you need not add the sign-in host.

- `authentication` says how the client reaches the token URL. `header` sends HTTP Basic
  and is the default. `body` sends form fields.
- `authQueryParameters` adds to the sign-in URL, for example `access_type=offline`. It
  can't set `client_id`, `redirect_uri`, `response_type`, `state`, `scope` or the PKCE
  parameters.
- Both URLs pass the server's [outbound rules](/concepts/safety-boundaries/#outbound-http),
  private addresses included.
- Changing the grant, either URL, the client ID or the scope drops the tokens. Connect
  again.
- A token without `expires_in` is kept until the credential changes.
- A credential nobody has connected fails the node and says to press **Connect**.

If several servers share a database, keep their clocks synchronised. Clocks more than
about a minute and a half apart can spend the same refresh token twice, and some
providers then end the sign-in.

## Services with a key

For most services you copy a key into the form. The [list
below](#the-built-in-catalogue) names each one. These need more than a key.

### Google service accounts

A service account signs in as itself, with no person and no Connect. Use *Google Service
Account* (`googleApi`) for Embeddings Google Vertex, and for Google Sheets, Drive, Docs, Calendar,
Gmail and Google Tasks with their triggers and agent tools. YouTube, Google Analytics and the HTTP
Request node don't take it.

1. Create the account in Google Cloud and download a JSON key.
2. Add a *Google Service Account* credential and paste the whole file into **Private key**.
   **Service account email** fills itself in. If you paste only the file's `private_key`,
   type the address too: it is `client_email` in the file. An encrypted key is refused.
3. Give it access, as below. To share a file, a folder or a calendar, press **Share** and
   add that address, as you would a person. Without that, Google answers that the caller
   has no permission, or that the file does not exist.

![A Google Service Account credential: 1, the address to share the spreadsheet with. 2, the key file](../../../assets/guides/credential-service-account-light.webp)

In each of these nodes, **Authentication** decides which credential it takes:

![A Google Sheets node: 1, Authentication, set to Service account. 2, the credential](../../../assets/guides/sheets-service-account-light.webp)

| For | What to do |
| --- | --- |
| Google Sheets | Enable the Google Sheets API and share each spreadsheet with the account's address. |
| Google Drive, Google Docs | Enable their APIs and share the files and folders. The account has no storage of its own, and Google refuses an upload to its My Drive. Put new files in a folder of a shared drive that it is a member of. |
| Google Calendar | Enable the Google Calendar API, share the calendar and give its ID in the node. Google doesn't list a calendar that is only shared, and `primary` would be the account's own. |
| Gmail, Google Tasks | They work only as a Workspace user, as in the next row. |
| A Workspace user's files, calendars and mail | Set **Impersonate a user**. A Workspace admin authorizes the client ID for the scopes below. |
| Vertex AI | Enable the Vertex AI API and grant `roles/aiplatform.user`. **Region** is `us-central1` when empty. |

An admin authorizes these scopes, with `https://www.googleapis.com/auth/` in front:

| Node | Scopes it asks for |
| --- | --- |
| Google Sheets | `spreadsheets` (the trigger `spreadsheets.readonly`), `drive.metadata.readonly` for the spreadsheet picker, `drive.file` to delete a document |
| Google Drive | `drive` |
| Google Docs | `documents`, and `drive` to create a document in a folder |
| Google Calendar | `calendar` |
| Gmail | `gmail.modify`. Deleting for good asks for `https://mail.google.com/`, written just so |
| Google Tasks | `tasks` |

Vertex AI asks for `cloud-platform`, and always sees the account itself, not the
impersonated user.

**Test** checks the key against the Sheets API. A `403` usually means that API is off in
the project, which does not matter if you use the key only for other Google services. If `outbound.allowed_hosts`
is set, add `oauth2.googleapis.com`.

### AWS access keys

*AWS* (`aws`) holds an IAM access key for Embeddings AWS Bedrock, which needs
`bedrock:InvokeModel` on the model. The HTTP Request node refuses it.

- **Region** is `us-east-1` when empty. China's and AWS's isolated regions are refused. A
  model whose ARN names another region needs that region's `bedrock-runtime` host in
  **Allowed hosts**.
- A temporary key from AWS STS also needs its **Session token**. Nothing renews it.
- Requests are signed with the time, so the server's clock has to be right.
- **Test** proves the key, not what the key may do.
- Assumed roles and the server's own AWS identity are not supported.

### LinkedIn

You paste an access token. In LinkedIn's developer portal, create an app and add the
products *Sign In with LinkedIn using OpenID Connect* and *Share on LinkedIn*. Then make
a token in the portal's OAuth token tool with the scopes `openid`, `profile` and
`w_member_social`. Posting as a page needs `w_organization_social` too.

The token lasts 60 days and nothing renews it. Paste a new one when posting starts to
fail.

### Notion

Create an internal integration at `notion.so/my-integrations` and paste its secret. It
sees only the pages and databases you share with it, under **⋯ → Connections** in Notion.

The Notion node sends `Notion-Version: 2026-03-11`. An HTTP Request sends `2022-02-22`
unless you set the header yourself.

### Supabase

For one project, use *Supabase* (`supabaseApi`). Paste the project URL and its service role key
or a secret key (`sb_secret_…`).

To work in every project of an account, use [Supabase OAuth2
API](/reference/credential-types/#supabase-oauth2-api) (`supabaseOAuth2Api`). Only the Supabase node and
its agent tool take it.

1. In the Supabase dashboard, open your organization's settings, then **OAuth Apps**, and press
   **Publish OAuth app**.
2. Enter the redirect URL from the credential's form. Give the app **Read** access to **Projects**
   and **Secrets**, and nothing else.
3. Copy the client ID and secret into the credential, save it and press **Connect**. After you
   change what the app may do, press **Reconnect**.
4. In the Supabase node, set *Authentication* to **OAuth2** and choose the *Project*.

The node reads the project's key from Supabase. It takes the secret key named `kilasflow`, then
`default`, then the first secret key, then the legacy `service_role` key. It never creates one, so
a project needs a key first. Name one `kilasflow` to be able to revoke it alone.

:::caution[The key opens every table]
Both credentials bypass row-level security. With a connected account, whoever edits a workflow
that uses it can read and write every table of every project the account can see. In an embedded
workspace, use `supabaseApi`.
:::

After you revoke the app in Supabase, KilasFlow can use a key it already read for up to five
minutes. Delete the key itself to stop that at once.

If `outbound.allowed_hosts` is set, add `api.supabase.com` and `<project>.supabase.co`.

### WhatsApp

Sending and receiving take two credentials:

- **WhatsApp Business Cloud** (`whatsAppApi`) sends. It needs a system-user or app token
  with `whatsapp_business_messaging`, and the business account ID.
- **WhatsApp Trigger** (`whatsAppTriggerApi`) receives. It needs the Meta app's **App
  secret**, and a **Verify token** you make up and also type into Meta's webhook form.

### Databases

PostgreSQL and MySQL check the server's certificate and host name by default. If yours
has a private certificate, change **SSL mode** or **TLS**. A host on a private network
needs [`outbound.allowed_private_endpoints`](/concepts/safety-boundaries/#which-setting-to-use).

### SQLite files

A `sqlite` credential names a file on the server's disk. Each tenant has its own folder
under `sql.sqlite_root` (default `./data/sqlite`), and the path is read inside it. For
tenant `acme`, `orders.db` is `./data/sqlite/acme/orders.db`. The file is created when
missing, folders are not.

Refused are absolute paths, paths that leave the folder through `..`, symbolic links, and
anything that is not a regular file.

- Set `sql.sqlite_root` to an empty string to switch SQLite credentials off.
- `sql.sqlite_unconfined: true` reads paths as the server would. Use it only on a server
  with one tenant: every tenant could open every file the server can. The server warns at
  each start while it is on.

### Tokens and signatures you check yourself

**JWT Auth** signs and verifies tokens for the Webhook, the API Endpoint and the JWT node.

- For tokens your own workflows make, set **Key type** to Passphrase, **Algorithm** to
  HS256, and **Secret** to at least 32 random characters. [Sign up and log
  in](/guides/sign-up-and-log-in/) builds a login with it.
- To accept another system's tokens, set **Key type** to PEM key, paste its **Public key**
  and pick its algorithm. Signing takes the **Private key** as well.

**HMAC Signature** checks requests to an API Endpoint. [HMAC
signatures](/concepts/api-endpoints/#hmac-signatures) shows how a caller signs one.

## Where a credential may be sent

**Allowed hosts** (`allowedDomains` in the API) lists the hosts a credential may go to. It
is checked against each request before the secret is added, so a request to any other host
fails.

- `api.example.com` matches that host only, on any port.
- `*.example.com` matches every subdomain, and not `example.com` itself.
- A list you type replaces the default. It does not add to it.

An empty list means the service's own address, where the type has one:

| Type | An empty list means |
| --- | --- |
| `openAiApi` | the host of its **Base URL**, `api.openai.com` unless you set another |
| `anthropicApi`, `cohereApi`, `telegramApi`, `wahaApi`, `wordpressApi`, `wooCommerceApi`, `githubApi`, `qdrantApi`, `supabaseApi` | the host of the address you typed, or the service's own |
| `zendeskApi`, `aws` | the hosts of its **Subdomain** or **Region** |
| `httpBasicAuth`, `httpHeaderAuth`, `httpBearerAuth`, `httpQueryAuth`, `httpCustomAuth`, `oAuth2Api` | **any host** |
| `postgres`, `mysql`, `redis`, `rabbitmq`, `smtp`, `imap` | the server named in the credential |
| `kafka` | **every broker the cluster names**, not only the ones in the credential |
| any other service | that service's fixed hosts, listed in [Credential types](/reference/credential-types/) |

A Kafka cluster tells its clients which brokers to connect to, and each of them gets the
login. Fill in **Allowed hosts** with your brokers' names, such as `*.kafka.example.com`.
Every broker still has to pass the server's rules for private networks.

Add the host yourself for an Azure OpenAI custom endpoint, a dedicated Hugging Face
Inference Endpoint, another **Host** for `googlePalmApi`, or a gateway that only a node's
own **Base URL** names.

Three more rules hold for every request:

- **Redirects.** A redirect is followed only to an allowed host, and never from `https` to
  `http`. A credential that may go to any host stays on the first request's host. A redirect
  that is not followed gives the node the `30x` answer.
- **Plain `http`.** These types are sent over `https` only, except to `localhost` or a
  loopback address: `apiTemplateIoApi`, `cloudflareApi`, `googlePalmApi`, `notionApi`,
  `redditOAuth2Api`, `slackOAuth2Api`, `supabaseApi`, `supabaseOAuth2Api`, `todoistApi`,
  `virusTotalApi`, `wooCommerceApi` and `zendeskApi`.
- **The server's own rules.** An allowed host still has to pass
  [`outbound.*`](/concepts/safety-boundaries/#outbound-http).

A node takes only the credential types it declares. Attach an OpenAI key to an HTTP Request
node any other way than under **Credential type**, and the workflow can't be activated or
run. [Embed sessions and scoped API
keys](/concepts/tenancy-and-embedding/#credentials-in-a-confined-callers-document) can't use
a credential that may go to any host.

## Change a credential

The API never returns a secret. A field that holds one comes back as a placeholder, and one
that was never set comes back empty. What you leave out, or send back as the placeholder,
keeps its value. Send an empty string to clear a field.

`allowedDomains` works the same way: leave it out and it stays, send an empty list and it
goes back to the type's default.

### Moving a credential needs its secrets again

An update that sends the stored secrets somewhere new must include them again, typed or
cleared. Otherwise the answer is `422`, with an error on each `fields.<key>` that is
missing, and nothing is stored. This holds when you change:

- the scheme, host or port of a base URL;
- the host or port of a database, mail, Redis or RabbitMQ server, or a new Kafka broker;
- a field that is part of the host, such as Azure's **Resource name** or the AWS region;
- the scheme, host or port of the access token URL or authorization URL of an `oAuth2Api`
  credential;
- `allowedDomains`, when the new list admits a host the old one did not.

Another path on the same server is not a move. A move also drops the tokens **Connect**
stored, so connect again.

## Test a credential

**Test** works before and after saving. To test an edit to a stored credential, type its
secrets again if you changed where they go.

| Answer | What it means |
| --- | --- |
| `untestable: true` | The type has no test: the generic types, `googleOAuth2Api`, `googleAdsOAuth2Api`, `wahaApi`, `jwtAuth`, `hmacAuth` and `whatsAppTriggerApi`. Run a node that uses it. |
| `409` | A test of this credential is still running. |
| `429` | Four tests of this tenant are running, which is the most at once. |

A test stops after [`credential.test_timeout`](/operate/configuration-reference/#credentialtest_timeout),
10 seconds by default.

## Delete a credential

The dashboard lists the workflows that use it first. The API answers `409` with those
workflows in `errors`, and deletes anyway with `?force=true`. Without the credential, a
workflow can't be activated (`422`, `config.invalid`), and a run that reaches the node fails
with `credential "<id>" no longer exists in this workspace`.

## How secrets are stored

Secrets are encrypted with AES-256-GCM. The key is 32 bytes, as base64, hex or raw text, in
`KILASFLOW_ENCRYPTION_KEY`:

```sh
export KILASFLOW_ENCRYPTION_KEY="$(openssl rand -base64 32)"
```

[`security.encryption_key_env`](/operate/configuration-reference/#securityencryption_key_env)
names another variable. The key never goes into the configuration file. Without a key the
server starts and runs workflows, and refuses to store a credential. Keep a copy: nobody can
read the credentials without it. [Key rotation](/operate/key-rotation/) replaces it.

Fields that are not secret, such as a user name, a base URL or a header name, are stored as
plain text and can be read back.

### Keeping a secret out of error text

A failed request's error names the scheme and host, never the path or query. A node's error
has the secrets of its credentials replaced with `[redacted]`. A secret shorter than four
characters is not replaced.

## Credential types from node packs

A [node pack](/reference/node-packs/) in the packs directory can declare its own types:

```json
{
  "type": "pack.acme",
  "credentialType": "pack.acme.api",
  "credentialTypes": [{
    "id": "pack.acme.api",
    "displayName": "Acme API",
    "fields": [
      {"key": "baseUrl", "label": "Base URL", "kind": "string", "required": true, "default": "https://api.acme.example"},
      {"key": "accountId", "label": "Account ID", "kind": "string", "typeOptions": {"password": true}},
      {"key": "apiKey", "label": "API key", "kind": "string", "required": true, "secret": true}
    ],
    "authenticate": {"placement": "header", "name": "X-Api-Key", "value": "{{ apiKey }}"},
    "test": {"method": "GET", "url": "{{ baseUrl }}/v1/me"},
    "defaultDomainsFrom": "baseUrl"
  }]
}
```

[Credential types](/reference/node-packs/#credential-types) in the pack reference has every
key. The rules that `nodepackgen validate` and the server check:

- **The ID** is the pack's `type`, a dot, and one word of letters and digits, 64 characters
  at most. A node pack may name another pack's type.
- **Fields** need unique keys without `$` at the start or a comma. A `default` is a string.
- **What signs must be secret.** Mark every field that `authenticate.value`, the basic-auth
  `password` or a trigger's `hmac.secretCredential` reads as `secret`. Any other field is
  stored as plain text and returned by the API.
- **`defaultDomains`** entries are host names, or `*.` and at least two labels. No port,
  scheme or path. `defaultDomainsFrom` names a field that is not secret.
- **`test`** uses `GET`, `HEAD` or `POST`.
- `dial` and `neverSentOverHttp` are refused.

Without `defaultDomains` or `defaultDomainsFrom`, an empty list means any host, and embedded
editors can't use the credential. Name your base URL field.

:::caution[A released type never changes]
Stored credentials depend on the ID, the field keys and their `secret` flags. Never rename or
remove a field, or change its `secret` flag, in a later release. Declare a new ID, such as
`pack.acme.apiV2`.
:::

The server refuses to start when two packs declare one ID differently, or when a pack takes an
ID that exists. Every tenant sees every type, its fields and its default hosts, even when the
pack itself has `visibleTo`, so put nothing confidential in a declaration. After you remove a
pack, its credentials stay stored but cannot sign a request until the type is back.

## Over the API

The [credentials reference](/reference/api/credentials/) has every operation.

- `GET /api/v1/credential-types` lists the types, their fields and default hosts.
- `GET /api/v1/credentials/{id}` also answers `usedBy`, the workflows that use it. A scoped
  API key does not get it.
- An account you connect reads back with `connected`, and with `connectedAs` when the provider
  names it.
- `POST /api/v1/credentials/{id}/oauth/start` returns the sign-in address. Open it with
  `window.open`, never in an iframe.
- A refused credential is a `422` with `errors[].location`, such as `body.name` (120
  characters at most) or `body.fields.<key>`.

The database table `credential_events` records who created, changed, deleted, tested or
connected each credential. No endpoint reads it.

## The built-in catalogue

<!-- generated:credential-types -->
67 credential types ship.
<!-- /generated:credential-types -->

[Credential types](/reference/credential-types/) has the fields of each. *HTTP Request* means
that node only, with the predefined type.

| ID | Used by | What you need |
| --- | --- | --- |
| `airtableTokenApi` | Airtable | A personal access token with access to the bases you use |
| `anthropicApi` | Anthropic Chat Model, Coding Agent | An API key |
| `apiTemplateIoApi` | APITemplate.io | An API key |
| `aws` | Embeddings AWS Bedrock | An [IAM access key](#aws-access-keys) |
| `azureOpenAiApi` | Azure OpenAI Chat Model and Embeddings | A key, the resource name and the API version |
| `cloudflareApi` | HTTP Request | A user or account API token, not the Global API Key |
| `cohereApi` | Embeddings Cohere, Reranker Cohere | An API key |
| `discordBotApi` | Discord | A bot token |
| `discordWebhookApi` | Discord, one channel | The webhook URL, which is the secret |
| `facebookGraphApi` | Facebook Graph API | A user, page or system-user token |
| `githubApi` | GitHub | A personal access token, and the server for GitHub Enterprise |
| `gmailOAuth2` | Gmail | [Connect](#google-connect) |
| `googleAdsOAuth2Api` | HTTP Request | [Connect](#google-connect) and a developer token |
| `googleAnalyticsOAuth2Api` | Google Analytics | [Connect](#google-connect) |
| `googleApi` | Google Sheets, Drive, Docs, Calendar, Gmail and Tasks, Embeddings Google Vertex | A [service account](#google-service-accounts) |
| `googleCalendarOAuth2Api` | Google Calendar and its trigger | [Connect](#google-connect) |
| `googleDocsOAuth2Api` | Google Docs | [Connect](#google-connect) |
| `googleDriveOAuth2Api` | Google Drive | [Connect](#google-connect) |
| `googleGeminiApi` | Google Gemini, OpenAI-compatible endpoint | A Google AI Studio key |
| `googleOAuth2Api` | HTTP Request | [Connect](#google-connect), with your own scopes |
| `googlePalmApi` | HTTP Request, Gemini's native API | A Google AI Studio key |
| `googleSheetsOAuth2Api` | Google Sheets | [Connect](#google-connect) |
| `googleSheetsTriggerOAuth2Api` | Google Sheets Trigger | [Connect](#google-connect) |
| `googleTasksOAuth2Api` | Google Tasks | [Connect](#google-connect) |
| `hmacAuth` | API Endpoint | A [shared secret](#tokens-and-signatures-you-check-yourself) |
| `httpBasicAuth` | HTTP Request and others | A user name and password |
| `httpBearerAuth` | HTTP Request and others | A token |
| `httpCustomAuth` | HTTP Request and others | JSON with several `headers` and `qs` values |
| `httpHeaderAuth` | HTTP Request and others | A header name and value |
| `httpQueryAuth` | HTTP Request and others | A query parameter name and value |
| `huggingFaceApi` | Hugging Face models and embeddings | A token allowed to call Inference Providers |
| `imap` | IMAP Email Trigger | A host, user and password |
| `jwtAuth` | Webhook, API Endpoint, JWT | A [passphrase or PEM key](#tokens-and-signatures-you-check-yourself) |
| `kafka` | Kafka Trigger | The brokers as `host:port`, and a user and password if the cluster asks for a login |
| `linkedInOAuth2Api` | LinkedIn | An [access token](#linkedin) |
| `microsoftExcelOAuth2Api` | Microsoft Excel 365 | [Connect](#microsoft) |
| `microsoftOutlookOAuth2Api` | Microsoft Outlook | [Connect](#microsoft) |
| `mistralCloudApi` | Embeddings Mistral Cloud | An API key |
| `mysql` | MySQL, for MariaDB too | A host, database, user and password |
| `notionApi` | Notion | An [integration secret](#notion) |
| `oAuth2Api` | HTTP Request | The provider's URLs and [a client](#generic-oauth2) |
| `openAiApi` | OpenAI and compatible servers | An API key, and a **Base URL** for a gateway or Ollama |
| `openRouterApi` | OpenRouter | An API key |
| `openWeatherMapApi` | OpenWeatherMap | An API key |
| `pineconeApi` | Pinecone Vector Store | An API key |
| `postgres` | PostgreSQL | A host, database, user and password |
| `qdrantApi` | Qdrant Vector Store | The server's URL, and a key if it has one |
| `rabbitmq` | RabbitMQ Trigger | A host, user, password and virtual host |
| `redditOAuth2Api` | Reddit | [Connect](#reddit) |
| `redis` | Redis | A host, and a password if it has one |
| `serpApi` | SerpAPI tool | An API key |
| `slackApi` | Slack, Slack Trigger | A bot token, and the signing secret for the trigger |
| `slackOAuth2Api` | Slack | [Connect](#slack-connect) |
| `smtp` | Send Email | A host, and a login if the server wants one |
| `sqlite` | SQLite | A [file path](#sqlite-files) |
| `supabaseApi` | Supabase, Supabase Vector Store | The [project URL and a key](#supabase) |
| `supabaseOAuth2Api` | Supabase | [Connect](#supabase) |
| `telegramApi` | Telegram and its trigger | The token from BotFather |
| `todoistApi` | HTTP Request | An API token |
| `virusTotalApi` | HTTP Request | An API key |
| `wahaApi` | WAHA and its trigger | The server's URL and API key |
| `whatsAppApi` | WhatsApp Business Cloud | A [token and account ID](#whatsapp) |
| `whatsAppTriggerApi` | WhatsApp Trigger | The [app secret and verify token](#whatsapp) |
| `wooCommerceApi` | HTTP Request | The store's URL, consumer key and secret |
| `wordpressApi` | WordPress | The site's URL, a user name and an application password |
| `youTubeOAuth2Api` | YouTube | [Connect](#google-connect) |
| `zendeskApi` | HTTP Request | The subdomain, an agent's email and an API token |
