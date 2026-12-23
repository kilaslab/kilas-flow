---
title: Credentials
description: Where passwords and API keys are kept, how they are encrypted, and which nodes may use them.
sidebar:
  order: 6
---

A **credential** holds what a workflow needs to sign in to another service: an
API key, a password, an OAuth login. You store it once, and nodes refer to it by
its ID. The workflow document itself never contains a secret, so you can export
a workflow and hand it to somebody.

Secrets are encrypted in the database, and the API never returns them. What you
have to set yourself is where a credential may be sent. A generic HTTP
credential with no list of allowed domains can be sent to any host a workflow
names, so [give it one](#where-a-credential-may-be-sent) before you let other
people edit workflows.

## Add a credential

Open **Credentials** in the dashboard, press **New credential** and pick the
type, or choose **New … credential** at the end of a node's credential picker.
Fill in the fields and save. **Test** calls the service with what you typed,
before or after saving. Over the API it is one request, and the answer holds the
`id` a node refers to:

```bash
curl -X POST "$KILASFLOW_HOST/api/v1/credentials" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name": "OpenAI", "type": "openAiApi", "fields": {"apiKey": "sk-…"}}'
```

In a workflow document a node names it by type and ID:
`"credentials": {"openAiApi": "cred_…"}`. [Credential
types](/reference/credential-types/) lists every type with its fields.

Most types want a key you copy from the service. The sections below are for the
ones that need more.

### Types with a Connect button

Google, Microsoft, Slack, Reddit, Supabase and generic OAuth2 credentials sign in
through an app that you register with the provider. The steps are the same for each:

1. Set [`server.public_url`](/operate/configuration-reference/#serverpublic_url)
   to the address people open KilasFlow at. The providers accept a public `https`
   address. Google, Microsoft and Reddit also take `localhost`, for a browser on
   the same machine; Slack does not.
2. Start a new credential of the type you need. The form shows an **OAuth
   redirect URL**, which is that address with `/oauth/callback`.
3. Register an app with the provider, give it that redirect URL, and copy its
   client ID and secret into the form.
4. Press **Connect**. The form saves the credential and opens the provider's
   sign-in in a popup. Afterwards it reads **Connected**, with the account when
   the provider names it.

When you change the scopes, the client ID or the tenant of a saved credential,
save it first and then press **Reconnect**: the sign-in uses what is saved, and new
scopes hold only after it.

**Google.** In the [Google Cloud console](https://console.cloud.google.com/),
create a project, enable the APIs of the types you want, set up the consent
screen, and create an OAuth client of the type **Web application**. One client
serves every Google type. While the consent screen is in *Testing*, only the test
users you list can sign in, and Google ends each sign-in after seven days. Publish
the app, or make it *Internal* in a Google Workspace, before you rely on it.

| Credential | Enable in the project |
| --- | --- |
| Gmail OAuth2 | Gmail API |
| Google Drive OAuth2 | Google Drive API |
| Google Sheets OAuth2, Google Sheets Trigger OAuth2 | Google Sheets API, and Google Drive API for the list of spreadsheets |
| Google Calendar OAuth2 | Google Calendar API |
| Google Docs OAuth2 | Google Docs API and Google Drive API |
| Google Tasks OAuth2 | Google Tasks API |
| Google Analytics OAuth2 | Google Analytics Data API and Google Analytics Admin API |
| YouTube OAuth2 | YouTube Data API v3 |
| Google Ads OAuth2 | Google Ads API. It also needs the **Developer token** of your manager account. |
| Google OAuth2 API | The API you call. Write its scopes in **Scope**. |

An operator can register one client for everybody and set
[`google.client_id`](/operate/configuration-reference/#googleclient_id) and its
secret. Client ID and secret may then be left empty on a credential. To sign in as
a server rather than as a person, use a [service account](#google-service-accounts).

**Microsoft.** Register an app in Microsoft Entra ID, add the redirect URL as a
**Web** redirect URI, and create a client secret; copy its *value*, not its ID.
Leave **Tenant** at `common` for work and personal accounts, or name your
directory if the app serves only that one. For a shared mailbox, turn on **Use
shared mailbox**, fill in its address, and add `Mail.ReadWrite.Shared` and
`Mail.Send.Shared` to **Scope** before you connect. A client secret expires on the
date you chose: make a new one before then.

**Slack.** See [Slack Connect](#slack-connect). If all you need is one workspace of
your own, the plain *Slack* type is less work: install the app and paste its bot
token. The Slack Trigger takes that type only, with the app's signing secret.

**Reddit.** Create an app of the type **web app** at `reddit.com/prefs/apps`. Its
client ID stands under the app's name. Reddit may ask you to request API access
first.

**Any other OAuth2 provider.** Use the generic type and its own URLs: see [Generic
OAuth2](#generic-oauth2).

### LinkedIn

The LinkedIn type has no Connect button: you paste an access token. In LinkedIn's
developer portal, create an app, add the products *Sign In with LinkedIn using
OpenID Connect* and *Share on LinkedIn*, and make a token in the portal's OAuth
token tool with the scopes `openid`, `profile` and `w_member_social`. Posting as a
page needs `w_organization_social` too. The token expires and nothing renews it,
so paste a new one when posting starts to fail.

### An API that has no node of its own

On the HTTP Request node, set **Authentication** to *Predefined credential type*
and pick the service under **Credential type**. The list holds every type that can
sign a request, those with a node of their own included, so a Notion or GitHub
credential also reaches the calls their nodes don't make. For a service that is
not in the list, choose *Generic credential type* and one of Basic, Header, Bearer,
Query, Custom or OAuth2, and fill in **Allowed hosts**.

### Tokens and signatures you check yourself

**JWT Auth** both signs and verifies. For tokens your own workflows make, set *Key
Type* to Passphrase, *Algorithm* to HS256, and a *Secret* of at least 32 random
characters. To accept another system's tokens, set *Key Type* to PEM Key and paste
its **Public Key**, with the algorithm it signs with. Signing with a PEM key takes
the **Private Key** as well. A Webhook, an API Endpoint and the JWT node use it;
[Sign up and log in](/guides/sign-up-and-log-in/) builds a login with one.

**HMAC Signature** checks requests to an API Endpoint. [HMAC
signatures](/concepts/api-endpoints/#hmac-signatures) shows how a caller signs
one.

## Storage: the sealed half and the public half

A credential payload is split before it is written. `credentials.Split` walks the
credential *type's* declared fields and routes each one according to whether the
type marked it secret:

```go
func Split(typeID string, fields map[string]string) (secret, public map[string]string)
```

Only the secret half is encrypted. The rest is stored as plaintext JSON in its
own column. That way a listing can show a username, a header name or a base URL
without using the master key, which keeps the key on the smallest possible path
through the system.

Keys present in the payload but not declared by the type are silently dropped
here, because validation has already rejected them for any write that reaches
storage. Unknown keys are refused rather than stored, so a typo cannot silently
disable authentication.

The consequence for the API is a hard boundary that is easy to state:

- `List` and `Get` return the **public half only**. They deliberately cannot
  return plaintext. A secret field that holds a value comes back as a non-empty
  redaction placeholder, so an editor can tell "configured" from "empty"; one
  that was never set comes back empty. Which secrets are set is recorded beside
  the public half when the credential is written, so answering does not
  decrypt the payload. A row written before that record existed shows the
  placeholder for every secret until it is next saved.
- `Resolve` is the single path by which a plaintext secret leaves storage, and
  only the runtime calls it.

Editing a credential merges. A field the update leaves out keeps its stored
value, and so does a field sent as the redaction placeholder: the client was
never given the secret, so its silence about one is not a request to erase it.
Changing a name therefore never blanks a password, a JWT private key, or the
refresh token Connect stored. To clear a field, send it as an empty string.

The scope follows the same rule. An update that leaves `allowedDomains` out
keeps the stored scope; only an explicit empty list resets it to the type's
default, as at create: unrestricted for a generic HTTP type, the provider's
hosts for a fixed-host type (see [where a credential may be
sent](#where-a-credential-may-be-sent)). Reading an omitted scope as "reset"
would let any rename widen where the secret may be sent.

Creating a credential refuses the redaction placeholder as a value. There is no
stored value for it to stand for, so storing it would make eight bullet
characters the secret.

### Moving a credential needs its secrets again

Merging has a consequence: whoever edits a credential need not know its
secrets, yet they would follow the edit. Without a further rule, anyone allowed
to edit an OpenAI credential could point its **Base URL** at a server they run,
leave the key as the placeholder, and read it off the next run or credential
test. That would be a way to read a secret the API never shows. So an update
that **moves where the stored secrets are sent** must send them again in the
same request.

The update moves them when any of these changes:

- a URL that names the service (the field the type's default scope is read from,
  `defaultDomainsFrom`, or a field called `url` or `baseUrl`) now points at
  another **origin** (scheme, host or port);
- `host` or `port`, for a type that has a host field (PostgreSQL, MySQL, SMTP,
  IMAP, Redis), now names another server;
- the type's own test URL, built from the fields before and after the edit,
  points at another origin. This catches a field that is only part of the host,
  such as Azure OpenAI's **Resource name**, and ignores one that is only in the
  path, such as WhatsApp's business account ID;
- for the generic `oAuth2Api`, the access token URL or the authorization URL
  points at another origin (see [Generic OAuth2](#generic-oauth2));
- the scope widens: the allowed domains the credential will hold (its type's
  default when the list is empty) admit a host the stored scope did not. A
  stored scope that is already unrestricted cannot widen, and a database, mail,
  file or JWT credential, which is never placed on a request whose URL a node
  chooses, is not compared on its scope.

These are read from the type's own declaration, so a node pack's type is held
to the same rule through its `defaultDomainsFrom`, its test URL and any
`host`, `port`, `url` or `baseUrl` field, with no list to keep up to date. The
type's authentication descriptor adds nothing: it says how a secret is placed
on a request, never which host the request goes to.

Origins are compared the way a browser compares them: scheme, host and port,
host case and a trailing dot ignored, a port left out read as the scheme's
default. A field left empty reads as its declared default, so writing
`https://api.openai.com/v1` into an empty OpenAI Base URL, or `6379` into an
empty Redis port, moves nothing. A port with no declared default (PostgreSQL's,
MySQL's) is compared as written. A value that does not parse, or names no host,
is a move, and so is a URL cleared where it has no default. Another path,
query or fragment on the same origin is not: the same server answers it.

When the update moves the secrets, every secret field that would still be
stored must be in the request, typed again or cleared with an empty string.
Each one that is not is refused with `422` and its own error located on
`fields.<key>`, so the form shows the sentence under each input that has to be
filled, and nothing is stored. The tokens **Connect** wrote for a Google or
generic OAuth2 credential are not typed by anyone, so a move drops them instead
(and the account Connect recorded), and the credential must be connected again;
its client secret, which a person typed, is asked for like any other.

Changing `allowedDomains` alone is held to the rule because the scope, not the
credential's own address, is what binds where a run may send the secret. An
HTTP Request node with a predefined credential type, or an OpenAI Chat Model
with its own Base URL, sends the stored key to any host the scope admits, so
adding a host to it moves the key as surely as moving the Base URL. Narrowing
the scope, or sending back the default the form was shown, needs nothing.

## Encryption

AES-256-GCM, with a fresh random nonce per encryption, so two identical payloads
never produce identical bytes in storage. Decryption reports failure without
distinguishing tampering from a wrong key.

The master key is exactly 32 bytes, and it never seals anything itself:

- A payload is sealed under a key derived from the master key with
  HKDF-SHA256. It starts with a format marker and a 4-byte key id, so a server
  holding an old and a new key during a [rotation](/operate/key-rotation/) can
  pick the right one.
- A payload is bound to its tenant, credential id and type as GCM additional
  data. Copied into another row, even another credential of the same tenant, it
  does not open.
- The Google Connect state is signed with a separate key derived from the
  master key.

Payloads stored before this format still open, and carry no binding.
Running `kilasflow -reseal-credentials` once after upgrading binds the stored
rows. A copy of an old payload taken before that, from a dump or a backup,
still opens in any row until `security.legacy_seals` is set to `refuse` or the
key is rotated; see
[Key rotation](/operate/key-rotation/#after-upgrading-from-before-010).

The key is read from an environment variable whose **name** is configured by
`security.encryption_key_env`, defaulting to `KILASFLOW_ENCRYPTION_KEY`. Base64,
hex and raw bytes are all accepted, so an operator can paste whichever form
their secret manager emits. A raw 32-character string is accepted with a
warning at boot, because a typed passphrase is not 32 random bytes.

The key never comes from the configuration file, and the reason is written into
the code: a config file is routinely committed, copied between environments, and
included in support bundles.

```sh
export KILASFLOW_ENCRYPTION_KEY="$(openssl rand -base64 32)"
```

**Credentials are optional at boot.** An installation with no key still starts
and still runs workflows; only credential operations report that storage is
unconfigured. Failing startup instead would make the key mandatory for every
user, including the one evaluating the project for ten minutes. The store refuses
every operation rather than falling back to storing plaintext.

## Where a credential may be sent

Every credential carries `allowedDomains`. What an empty list means depends on
the type:

| Type | An empty list means |
| --- | --- |
| `openAiApi` | the host of the credential's own **Base URL**: `api.openai.com` by default, or the gateway or OpenAI-compatible endpoint you set |
| `openRouterApi` | `openrouter.ai` only |
| `anthropicApi` | the host of the credential's own **Base URL**: `api.anthropic.com` by default, or the gateway you set |
| `azureOpenAiApi` | `*.openai.azure.com` and `*.cognitiveservices.azure.com`; a custom endpoint elsewhere needs its host listed |
| `googleGeminiApi` | `generativelanguage.googleapis.com` only |
| `cohereApi` | the host of the credential's own **Base URL**: `api.cohere.com` by default, or the gateway you set |
| `mistralCloudApi` | `api.mistral.ai` only |
| `huggingFaceApi` | `huggingface.co` and `router.huggingface.co`; a dedicated Inference Endpoint needs its host listed, since anyone can run one |
| `aws` | `bedrock-runtime.<region>.amazonaws.com` and `sts.<region>.amazonaws.com` for the credential's own **Region**; a model whose ARN names another region needs that region's `bedrock-runtime` host listed |
| `googleDriveOAuth2Api`, `gmailOAuth2`, `googleSheetsOAuth2Api`, `googleSheetsTriggerOAuth2Api`, `googleCalendarOAuth2Api`, `googleDocsOAuth2Api`, `googleTasksOAuth2Api`, `googleAnalyticsOAuth2Api`, `youTubeOAuth2Api`, `googleOAuth2Api`, `googleAdsOAuth2Api`, `googleApi` | the Google API and sign-in hosts |
| `telegramApi` | the host of the credential's own **Base URL**: `api.telegram.org` by default, or your local Bot API server |
| `wahaApi` | the host of the credential's own **Base URL** |
| `wordpressApi` | the host of the credential's own **Site URL** |
| `microsoftOutlookOAuth2Api`, `microsoftExcelOAuth2Api` | `graph.microsoft.com` only |
| `redditOAuth2Api` | `oauth.reddit.com` only, over `https` only |
| `slackApi`, `slackOAuth2Api` | `slack.com` only |
| `discordBotApi` | `discord.com` only |
| `discordWebhookApi` | `discord.com` and `discordapp.com` |
| `whatsAppApi` | `graph.facebook.com`, and `lookaside.fbsbx.com`, where Meta serves the media a media ID resolves to |
| `airtableTokenApi` | `api.airtable.com` only |
| `facebookGraphApi` | `graph.facebook.com` and `graph-video.facebook.com` |
| `serpApi` | `serpapi.com` only |
| `qdrantApi` | the host of the credential's own **Qdrant URL**: your Qdrant server or Qdrant Cloud cluster |
| `pineconeApi` | `api.pinecone.io` and the index hosts under `pinecone.io`, over `https` only |
| `openWeatherMapApi` | `api.openweathermap.org` only |
| `apiTemplateIoApi` | `rest.apitemplate.io` only |
| `linkedInOAuth2Api` | `*.linkedin.com` and `*.licdn.com`, LinkedIn's API and its image upload hosts |
| `githubApi` | the host of the credential's own **GitHub server**: `api.github.com` by default, or your GitHub Enterprise Server |
| `todoistApi` | `api.todoist.com` only |
| `googlePalmApi` | `generativelanguage.googleapis.com` only; another **Host** needs its host listed |
| `virusTotalApi` | `www.virustotal.com` only |
| `supabaseApi` | the host of the credential's own **Host**: your project's `*.supabase.co` address or your self-hosted Supabase, so the service-role key never leaves it |
| `supabaseOAuth2Api` | `api.supabase.com` only, over `https` only: Supabase's Management API, never a project's own address |
| `zendeskApi` | `<subdomain>.zendesk.com` for the credential's own **Subdomain**, never another Zendesk account; a subdomain that is not one plain label (letters, digits, inner hyphens) admits no host at all |
| `notionApi` | `api.notion.com` only |
| `cloudflareApi` | `api.cloudflare.com` only |
| `wooCommerceApi` | the host of the credential's own **Store URL** |
| `httpBasicAuth`, `httpHeaderAuth`, `httpBearerAuth`, `httpQueryAuth`, `httpCustomAuth`, `oAuth2Api`, and any pack type with no default | any host |

A type whose service lives at one address declares it, and an empty list on that
type means that address rather than everywhere. `oAuth2Api` declares none: its
provider is whatever its own authorization and token URLs name, and the API its
token is for can be anywhere else, so no host can be assumed. Like
`httpHeaderAuth`, it is unscoped until you list its API's hosts. An [embed
session or a scoped API key](#google-connect) won't run a workflow that attaches
it before you do. Without a default like this, anyone who could edit a workflow
could point an OpenAI key at a server they run and read it off the wire. A type
whose address is part of the credential is held to the host its owner set, and a
workflow editor cannot edit a credential. A list you type always **replaces**
the default rather than adding to it.

A scope names hosts, not schemes. So `todoistApi`, `googlePalmApi`,
`virusTotalApi`, `supabaseApi`, `zendeskApi`, `notionApi`, `cloudflareApi`,
`apiTemplateIoApi` and `wooCommerceApi` also refuse to sign a request sent over plain `http://`, to any host but one on
this machine (exactly `localhost`, or a loopback address in `127.0.0.0/8` or `::1`, for a local Supabase; a name under `.localhost` is not one), and the
request is not sent: the secret would otherwise cross the network unencrypted.

An OpenAI credential's **Base URL** (n8n's `url`, default
`https://api.openai.com/v1`) is where its test goes and where an OpenAI Chat
Model sends its calls while the node's own Base URL is left at OpenAI's, so a
local Ollama or a gateway is configured once, on the credential. A node that
names a different Base URL still wins, and the call is still held to the
credential's scope.

The default is resolved **wherever the scope is checked**, not written into
stored rows, so a credential saved before its type had a default is held to it
from the moment the server upgrades. A fixed list is also stored when a
credential is saved with none, the way the Google types always did, so the row
and the form show it. A default derived from a field is never stored: a stored
copy would keep naming the old host after you moved the Base URL. The API reads
every credential back with the scope it enforces, default included, and
`GET /api/v1/credential-types` carries each type's `defaultDomains` or
`defaultDomainsFrom` (with `defaultDomainPatterns` where that field is one label
of the host, as an AWS region is) so an editor can say what leaving the field empty means.

Upgrading changes one behaviour on purpose. An existing OpenAI or OpenRouter
credential that a chat model node sends to a gateway or proxy through its
**Base URL**, with no allowed domains saved, is now refused at that host. Add the
gateway's host to the credential's allowed domains.

What it is compared against is the **host of the outbound request that is about
to carry the secret**. The workflow and the credential's own base URL play no
part. The port is stripped, the host is lowercased, a trailing dot is trimmed,
and:

- an exact entry matches that host and nothing else;
- a `*.`-prefixed entry matches any subdomain but **never the bare parent
  domain**, so scoping to `*.internal.test` does not silently authorize
  `internal.test` itself.

The check runs everywhere a credential is placed on a request, and in every one
it happens **before the secret touches the request**: the runtime's
`Request.Authenticate`, used by both the hand-written HTTP node and the
declarative routing interpreter; the AI chat model call; edit-time option
loading; the credential test endpoint; Telegram file downloads; and every
trigger lifecycle request (a pack's registration templates and the Telegram
trigger's registration and polling calls). A lifecycle request goes through the
runtime's own `Credential.CheckType` and `Credential.ScopeRequest` rather than a
copy, so it checks the credential's type, its domains against the target host,
and binds the redirect scope below, exactly as a node's request does.

### Redirects

The bound follows the request through redirects. Each hop is checked against the
credential's `allowedDomains` again, and a hop that fails stops the chain with
the last in-scope response rather than failing the call, so the node sees the
`30x`. Go drops only `Authorization` and `Cookie` when a redirect changes host,
so without this an `X-Api-Key`, a WAHA key or a custom template's headers would
follow a redirect anywhere. Two more rules apply while a credential is attached:

- **A credential that names no domains stays on the first host.** "Names no
  domains" is asked of the effective scope: an OpenAI key with an empty list is
  held to its default, `api.openai.com`, across a redirect as on the first
  request. For a generic type with an empty list, unrestricted means "wherever
  the node sends it", not "wherever a server redirects it", so a redirect may only go to the hostname of the first
  request. The port is not compared, as the domain check does not compare it, so
  a service moving between ports on the same host keeps working. A credential
  that names its domains is held to those instead, and a redirect to another
  host it names is followed.
- **No step down from `https` to `http`.** The secret would cross the network in
  the clear on the next hop. This matters even for `Authorization`, which Go
  keeps on a same-host redirect.

The redirect rules apply wherever the secret is placed on the request, not only
on the runtime's `Request.Authenticate` path: the AI chat model and embeddings
calls (which set their own `Authorization: Bearer` header), Telegram downloads,
trigger lifecycle requests and the community-node sidecar all bind the same
scope. Two operator-held secrets get the rule a credential with no domains gets,
where the request stays on its first host and never steps down to `http`. They
are the Vault token on external-secret reads, and the client secret and refresh
token a Google OAuth token exchange or refresh posts. A Google service account's
signed assertion is in the same position: it is posted only to Google's fixed
token endpoint, which no credential field can change.

That single shared implementation is deliberate. The check used to live beside
one node, and the comment on it now says why it moved: with two callers, a second
copy would be a second place for the host-scope test to be forgotten, and neither
caller is allowed its own version. A caller authenticating something that is not
an `*http.Request` goes through the exported `Credential.AllowsHost` rather than
reimplementing the wildcard matching.

This is a **narrowing on top of** the instance-wide egress policy, never a
replacement for it. A credential allowed to reach `example.com` still cannot
reach it if the deployment's outbound policy refuses the resolved address. See
[safety boundaries](/concepts/safety-boundaries/).

### A node carries only the credential types it declares

A node definition declares the credential types it uses: the HTTP Request node
the six generic HTTP types (the five above and `oAuth2Api`), a chat model node
its provider's type. The HTTP Request node also takes exactly one more type when
its **Authentication** is *A service's own credential*: the one its **Credential
type** names, and only a type that can sign a request (a database, mail or
trigger-only type cannot, nor can `supabaseOAuth2Api`, which only the Supabase
node uses). A type named by an expression is not known
until the run, so it is not admitted. The compiler refuses a node that attaches
any other type, naming the node, the type and what the node accepts. The runtime
resolves whatever a node attaches and checks it only against the key it was
attached under, so without this an HTTP Request node carrying
`{"openAiApi": "…"}` would sign its request with the OpenAI key and send it to
whatever URL the node names. The refusal is at compile time, which gates
activation and every run; a draft still saves, so a document that carries a
stray key can be opened and fixed. A disabled node is exempt, because nothing it
carries is ever applied.

## Authentication placement is data

A credential type declares *how* it authenticates a request, rather than the code
switching on the type ID:

```go
type Authentication struct {
	Placement Placement // header | query | basicAuth | bearer | path | custom
	Name      string    // a {{ field }} template
	Value     string    // a {{ field }} template
	User      string
	Password  string
}
```

The point is that how a type authenticates is *data*, not a switch on the
type ID somewhere in a request path: `wahaApi` is
`{header, "X-Api-Key", "{{ apiKey }}"}` and nothing else. A type that does not
authenticate an HTTP request at all (`postgres`, `mysql`, `sqlite`) declares no
descriptor, so application refuses it by *absence* rather than by falling
through a default branch, which is a better error anyway.

Because the descriptor is data, a credential type does not have to be Go. A
built-in type is a `Type` value in `internal/credentials/builtin.go`; a
directory node pack can declare its own in its manifest's `credentialTypes`
block, and the server registers it at boot beside the built-ins (see
[Credential types from node packs](#credential-types-from-node-packs)). A pack
that only needs a generic header, bearer, basic or query credential can still
name one of the generic HTTP types, and the choice is guided in
[Credentials for your API](/guides/build-nodes-for-your-api/#credentials-for-your-api).

The six placements:

| Placement | Effect |
| --- | --- |
| `header` | sets a named header; the name is itself a field template |
| `query` | sets a named query parameter |
| `basicAuth` | RFC 7617 basic auth from two named fields |
| `bearer` | `Authorization: Bearer …` |
| `path` | substitutes fields into the request path |
| `custom` | merges a JSON template's `headers` and `qs` objects into the request |

`path` exists for Telegram, whose Bot API puts the token in the URL, as
`/bot<token>/sendMessage`. No header or query placement can express that. The
request path carries the marker `{credential.accessToken}` (written into the
Telegram pack's JSON, not into Go), and the substitution happens inside the
package that already holds the secret. The alternative was exposing the token to
the expression evaluator through `$credentials`, which carries non-secret fields
only and is meant to keep carrying only those.

The `{{ field }}` templates in a descriptor are expanded from the credential's
**own fields only**, and deliberately not by the
[expression evaluator](/concepts/expressions/): a descriptor is written by
whoever declares the credential type, and the full grammar would let it read
run-time data while signing a request.

## Keeping a secret out of error text

Two credential types put their secret in the URL: `httpQueryAuth` in the query,
and `telegramApi` in the path as `/bot<token>/`. Go's transport error prints the
whole request URL, so a request to a closed port or an unreachable host used to
fail with the secret in its message, and that message became the execution's
error, the error item a "notify on failure" branch sends on, a log line and an
API answer.

Two rules keep it out, and they are independent so that either one alone holds:

- **Every outbound call cuts a transport error's URL to its scheme and host**
  before returning or logging it (`safehttp.RedactError`). The host and port
  stay, because they say which service failed; the path, the query and any
  userinfo are withheld. The HTTP node, the routing interpreter behind every
  declarative pack, edit-time option loading, WASM and JavaScript-sidecar
  packs, the AI model, MCP and embedding calls, Google, Telegram downloads,
  pack-trigger media downloads, Vault, and every trigger lifecycle request
  (registration, removal and Telegram's polling loop) all go through it.
- **A node's error is scrubbed of the secret values of every credential that
  node resolved** before the runner records it. The runner notes each
  credential the node's resolver hands out during an attempt and replaces
  those values with `[redacted]` in the error's text, in the trace row, in the
  execution's own error, and in every error item, including the per-item
  outcomes of a whole-batch node. Which values count is the type's declared
  secrets, in the forms a request writes them (as written, trimmed,
  query-escaped and path-escaped, and each string inside an `httpCustomAuth`
  template); a base URL or a header name is left alone, and a value shorter than
  four characters is not replaced. The error keeps its cause, so a timeout still
  reads as a timeout.

## Testing a credential

A type may also declare a test as data: a method, a URL and the status below
which the answer counts as success (default `GET` and 400). The response body is
drained and discarded, because returning it would turn a pass/fail probe into a
general-purpose fetch.

An edit can be tested before it is saved. The form sends the redaction
placeholder for a secret it was never shown, together with `credentialId`, and
the server fills the placeholder from the stored credential. Three rules keep
that from becoming a way to read a stored secret:

- **The target must not move.** A placeholder is filled only while the edit's
  target fields match the stored values exactly. Those are `host`, `port`,
  `baseUrl`, `url`, the type's `defaultDomainsFrom` field and every readable
  field its test URL reads, the same fields [an
  update](#moving-a-credential-needs-its-secrets-again) checks. An edit that
  changes one is refused with a 422 until the secret is typed again: otherwise
  the stored password would go to whatever host the caller just typed. (Saving
  the edit instead is held to the update rule, which compares where those fields
  point.)
- **The stored scope applies.** Once a stored secret is in the payload, the
  probe runs under the intersection of the stored credential's effective scope
  (its `allowedDomains`, or its type's default when none were saved) and the
  scope the request sends, so the request can narrow the scope but never widen
  it. Two scopes that share no host are refused rather than read as
  unrestricted. A payload with nothing taken from storage is the caller's own
  and runs under the scope it sends.
- **The credential is checked first.** `credentialId` must name a credential of
  the same type in the caller's tenant before anything uses it. It is also the
  key for the one-test-at-a-time slot, and an unchecked id let a random name
  per request buy a fresh slot per request.

Tests are also capped per tenant: at most four run at once across every
credential and type, and one more is answered `429`. The per-credential slot
answers `409` as before.

Not every type has a test. OpenAI (`GET {url}/models`), OpenRouter, Telegram
(`GET {baseUrl}/bot<token>/getMe`) and the Google types are probed over HTTP,
and the database types by connecting. A type with neither (the generic HTTP
types, `googleOAuth2Api`, `googleAdsOAuth2Api`, `wahaApi`, `jwtAuth` and
`hmacAuth`) answers `untestable: true` rather than a
failure, and `GET /api/v1/credential-types` marks each type `testable` so the
editor leaves Test off one it cannot probe. An optional field left empty is
probed at its declared default, so a Telegram credential with no Base URL tests
against `api.telegram.org`.

The chat types are probed with a call that reads and sends nothing: `slackApi`
with `POST https://slack.com/api/auth.test`, `discordBotApi` with
`GET https://discord.com/api/v10/users/@me`, `whatsAppApi` with a read of the
business account's phone numbers on the Graph API, and `discordWebhookApi` by
reading the webhook back. Slack answers `200` to a revoked token and reports it
in the body, so that test reads Slack's `ok` field and fails when it is not
true. `whatsAppTriggerApi` has no test: it checks requests arriving at the
WhatsApp Trigger and is never sent anywhere.

The tests that exist are chosen carefully. OpenRouter is probed at `/key` rather
than `/models`, because OpenRouter serves its model catalogue unauthenticated.
`/models` answers 200 for a key that is expired or revoked, so the test would
pass on a credential that cannot complete anything.

A test answers by its own deadline (`credential.test_timeout`) whatever its probe
does, and only one test of a credential runs at a time. That claim is released
when the test answers, even if the probe underneath is still stuck. It used to be
released only when the probe returned. A SQLite driver that blocked inside its
open therefore left every later test of that credential answering 409 for the
life of the process.

## SQLite files

A `sqlite` credential names a file on the server's own disk, so where that file
may be is an operator decision, not a tenant's. Each tenant gets one directory
under `sql.sqlite_root` (default `./data/sqlite`), created on first use, and the
credential's `path` is read relative to it. `orders.db` for tenant `acme` is
`<sqlite_root>/acme/orders.db`, and `reports/q1.db` works when `reports/` exists
there. The file is created if it does not exist, but missing directories are
not. The following are refused:

- an absolute path;
- a path that leaves the directory through `..`;
- a path through a symbolic link, wherever the link points;
- anything that is not a regular file: a directory, a device, a FIFO or a socket.

Two tenants that both name `orders.db` reach two different files.

An empty `sql.sqlite_root` turns the type off: a test or a node run using a
SQLite credential is refused with a message naming the key. A single-tenant
install whose credentials already name files elsewhere can set
`sql.sqlite_unconfined: true`. That brings back the old reading: absolute, or
relative to the working directory. KilasFlow's own database and non-regular
files stay refused, and the server logs a warning at every boot while it is on.
Do not use it where tenants do not trust each other: on an unconfined install,
every tenant can open every file the server can.

## The built-in catalogue

<!-- generated:credential-types -->
65 credential types ship.
<!-- /generated:credential-types -->

They are all declared in one place. The count covers the built-in types only:
a directory node pack can declare more (see
[Credential types from node packs](#credential-types-from-node-packs)), and
those are not in this table.

| ID | For |
| --- | --- |
| `httpBasicAuth` | generic basic auth |
| `httpHeaderAuth` | any fixed-header API; the header name is a field |
| `httpBearerAuth` | generic bearer token |
| `httpQueryAuth` | any fixed-query-parameter API; the parameter name is a field |
| `httpCustomAuth` | n8n's Custom Auth: a JSON template naming several headers and query parameters at once |
| `jwtAuth` | verifying JSON Web Tokens that arrive at a Webhook or an API Endpoint, and signing and verifying them in the JWT node: a passphrase for HS, a PEM key for RS, PS and ES |
| `hmacAuth` | verifying inbound HMAC-signed requests at an API endpoint: the shared secret, the signature and timestamp headers, the algorithm and the replay tolerance |
| `postgres` | PostgreSQL connections from a workflow |
| `mysql` | MySQL and MariaDB connections from a workflow |
| `sqlite` | a SQLite file in the tenant's own directory (see [SQLite files](#sqlite-files)) |
| `smtp` | sending email from a workflow over SMTP: host, port, SSL/TLS or STARTTLS, and a login when the relay wants one |
| `imap` | the IMAP Email Trigger's mailbox login: host, port, SSL/TLS, user and password; its test is the login itself |
| `redis` | Redis connections from a workflow: host, port, database number, an optional user and password, and TLS; its test is a login and a `PING`, and the host goes through the same outbound guard as a database host |
| `telegramApi` | Telegram Bot API |
| `wahaApi` | WAHA |
| `slackApi` | Slack: a bot token for the Slack node, and the app's signing secret, which the Slack Trigger checks every request against. A user token (`xoxp-`) works too, and message search needs one |
| `slackOAuth2Api` | the Slack node, signed in with Connect through Slack's OAuth v2: your Slack app's client ID and secret, the bot scopes, and optional user scopes (`search:read` by default). Connect stores the bot token, which the node posts and reads with, and the user token Slack grants for the user scopes, which message search is sent with. Both are sent only to `slack.com`. Its test calls `auth.test`. See [Slack Connect](#slack-connect) |
| `discordBotApi` | Discord, as a bot: the application's bot token |
| `discordWebhookApi` | Discord, through one channel's webhook: the webhook URL, which is the whole secret |
| `whatsAppApi` | WhatsApp Business Cloud: a Meta access token and the business account ID |
| `wordpressApi` | the WordPress node: the site's URL, a username and an application password, sent as HTTP basic auth; its test reads `GET {url}/wp-json/wp/v2/users/me`. The node refuses an `http://` site URL, which would send the password unencrypted, unless the site is on this machine (`localhost` or a loopback address). n8n's switch to skip certificate checks is not a field, so a credential carrying it is refused |
| `microsoftOutlookOAuth2Api` | the Microsoft Outlook node, signed in with Connect through the Microsoft identity platform: your own app registration's client ID and secret, and the tenant to sign in under (`common` by default, or `organizations`, `consumers`, a domain or a tenant ID). The token is sent only to Microsoft Graph; the node acts on the signed-in mailbox, or on the shared mailbox named in **User Principal Name** when **Use Shared Mailbox** is on. Its test reads `GET https://graph.microsoft.com/v1.0/me` |
| `microsoftExcelOAuth2Api` | the Microsoft Excel 365 node, signed in with Connect like the Outlook credential: your own app registration's client ID and secret and the tenant. Connect asks for `Files.ReadWrite`, so the node reaches the workbooks in the signed-in account's own OneDrive. The token is sent only to Microsoft Graph. Its test reads `GET https://graph.microsoft.com/v1.0/me/drive` |
| `redditOAuth2Api` | the Reddit node, signed in with Connect through Reddit's own sign-in: the client ID and secret of a **web app** you create at reddit.com/prefs/apps with this instance's redirect URL (an installed or script app has no secret and cannot connect). Connect asks for a permanent grant under `identity edit history mysubreddits read submit`, which is what the node's operations need. The token is sent only to `oauth.reddit.com`, and every request, the token requests included, carries the User-Agent `server:kilasflow-reddit:v1 (+https://github.com/kilaslab/kilas-flow)`, which names the software and nothing about who runs it; an HTTP Request signed with the credential gets it too unless it sets its own. Its test reads `GET https://oauth.reddit.com/api/v1/me` |
| `whatsAppTriggerApi` | the WhatsApp Trigger's checks on Meta's requests: the app secret that signs each delivery and the verify token of the callback handshake; never sent anywhere, so it has no test |
| `facebookGraphApi` | the Facebook Graph API node: a user, page or system-user access token, sent as the `access_token` query parameter; its test reads `GET https://graph.facebook.com/me` |
| `openAiApi` | OpenAI |
| `googleGeminiApi` | Google Gemini (the OpenAI-compatible `generativelanguage.googleapis.com/v1beta/openai` endpoint) |
| `openRouterApi` | OpenRouter |
| `anthropicApi` | Anthropic, for the Anthropic Chat Model and the Coding Agent: the API key, sent as `x-api-key` with `anthropic-version`, and an optional base URL for a gateway |
| `azureOpenAiApi` | Azure OpenAI, for the Azure OpenAI Chat Model and Embeddings Azure OpenAI: the resource's API key (sent as `api-key`), its resource name, the API version, and an optional custom endpoint |
| `cohereApi` | Cohere, for Embeddings Cohere and Reranker Cohere: the API key, sent as a bearer token, and an optional base URL for a gateway |
| `mistralCloudApi` | Mistral AI, for Embeddings Mistral Cloud: the API key, sent as a bearer token |
| `huggingFaceApi` | Hugging Face, for Embeddings Hugging Face Inference and the Hugging Face Inference Model: an access token allowed to call Inference Providers, sent as a bearer token |
| `aws` | an AWS IAM access key, for Embeddings AWS Bedrock: the region, the access key ID, the secret access key and, for a temporary key, its session token. See [AWS access keys](#aws-access-keys) |
| `serpApi` | SerpAPI, for the SerpAPI tool of an AI Agent: the account's API key, sent as the `api_key` query parameter |
| `qdrantApi` | Qdrant, for the Qdrant vector store: the server's URL and an optional API key, sent as the `api-key` header; its test lists the collections |
| `pineconeApi` | Pinecone, for the Pinecone vector store: the project's API key, sent as the `Api-Key` header only to `api.pinecone.io` and to `https` index hosts under `pinecone.io`; its test lists the project's indexes |
| `openWeatherMapApi` | the OpenWeatherMap node: the account's API key, sent as the `appid` query parameter; its test reads the current weather at 0,0 |
| `apiTemplateIoApi` | the APITemplate.io node: the account's API key, sent as the `X-API-KEY` header over `https` only; its test lists one template |
| `linkedInOAuth2Api` | the LinkedIn node: a pasted LinkedIn member access token (scopes `openid`, `profile`, `w_member_social`, and `w_organization_social` for organizations), sent as a bearer token; its test reads `GET https://api.linkedin.com/v2/userinfo`, and a 403 there passes with a note that the person ID must then be set |
| `googleDriveOAuth2Api` | Google Drive, signed in with OAuth2; the client ID and secret are your own Google Cloud project's or the platform app's |
| `gmailOAuth2` | Gmail, signed in with OAuth2; the client ID and secret are your own Google Cloud project's or the platform app's |
| `googleSheetsOAuth2Api` | the Google Sheets node, signed in with OAuth2; the client ID and secret are your own Google Cloud project's or the platform app's |
| `googleSheetsTriggerOAuth2Api` | the Google Sheets Trigger, signed in with OAuth2 under its own credential type, as n8n keeps it; same client ID and secret rules |
| `googleApi` | a Google service account, for the Google Sheets node and trigger (Authentication: Service Account): the account's email, its private key and, for domain-wide delegation, the Workspace user to act as. Embeddings Google Vertex uses it too, in the region it names. See [Google service accounts](#google-service-accounts) |
| `airtableTokenApi` | the Airtable node: a personal access token, sent as a bearer token; its test reads `GET https://api.airtable.com/v0/meta/whoami` |
| `googleCalendarOAuth2Api` | the Google Calendar node and Google Calendar Trigger, signed in with OAuth2 (scope `calendar`); same client ID and secret rules |
| `googleDocsOAuth2Api` | the Google Docs node, signed in with OAuth2 (scopes `documents` and `drive.file`); same client ID and secret rules |
| `googleTasksOAuth2Api` | the Google Tasks node and its tool, signed in with OAuth2 (scope `tasks`); same client ID and secret rules. Its test lists one of the account's task lists |
| `youTubeOAuth2Api` | the YouTube node, signed in with OAuth2 (scope `youtube`, which covers every call the node makes; add `youtube.force-ssl` for HTTP Request calls to captions or comments); same client ID and secret rules. Its test lists the signed-in account's own channel |
| `googleAnalyticsOAuth2Api` | the Google Analytics node, and an HTTP Request that signs in with it, for the Google Analytics APIs, signed in with OAuth2 (scope `analytics.readonly`); same client ID and secret rules; its test lists one Analytics account summary |
| `googleOAuth2Api` | an HTTP Request that signs in with it, for any Google API: you list the scopes, and Connect asks Google for exactly those (it refuses to start with none); same client ID and secret rules; it has no test, since no one call answers under every scope |
| `googleAdsOAuth2Api` | an HTTP Request that signs in with it, for the Google Ads API, signed in with OAuth2 (scope `adwords`) plus your **Developer token**, sent as the `developer-token` header unless the request sets its own; same client ID and secret rules; it has no test, since Google retires each Ads API version within about a year |
| `githubApi` | the GitHub node, and an HTTP Request that signs in with it, for GitHub's REST API: a personal access token sent as `Authorization: token …` to the **GitHub server** (`https://api.github.com` unless you run GitHub Enterprise Server); its test reads the signed-in user |
| `todoistApi` | an HTTP Request that signs in with it, for Todoist: the API token, sent as a bearer token; its test lists the account's labels |
| `googlePalmApi` | an HTTP Request that signs in with it, for Gemini's native REST API (n8n's *Google Gemini(PaLM)* credential): the **Host** (default `https://generativelanguage.googleapis.com`) and the API key, sent in the `x-goog-api-key` header rather than n8n's `key` query parameter, which Google reads the same way but which would put the key in the URL; its test reads one entry of `{host}/v1beta/models`. `googleGeminiApi` stays the type for the OpenAI-compatible endpoint, which takes the key as a bearer token the native endpoints refuse |
| `virusTotalApi` | an HTTP Request that signs in with it, for VirusTotal's v3 API: the API key, sent in the `x-apikey` header; its test reads the popular threat categories |
| `supabaseApi` | a Supabase project, for the Supabase node, the Supabase Vector Store and an HTTP Request that signs in with it: the project URL and its service role or secret key, sent as `apikey` and, only for a legacy JWT key, also as a bearer token (a secret key `sb_secret_…` is not a JWT and goes in `apikey` alone), so both sign exactly alike; the key bypasses row-level security, so it is held to the project's host on every call and every redirect, and is never sent over plain `http://` except to a Supabase on this machine; its test reads `{host}/rest/v1/` |
| `supabaseOAuth2Api` | the Supabase node, signed in with Connect to a Supabase account: the client ID and secret of an OAuth app you add to your Supabase organization. The node reads the chosen project's key with it; no other node can sign with it. Its test lists the account's projects and checks that it may read a project's keys. See [Supabase Connect](#supabase-connect) |
| `zendeskApi` | an HTTP Request that signs in with it, for Zendesk: the **Subdomain**, an agent's email and an API token, sent as basic auth with the user `<email>/token`; its test reads the signed-in user |
| `notionApi` | the Notion node, and an HTTP Request that signs in with it, for Notion: an internal integration secret, sent as a bearer token. The Notion node sends `Notion-Version: 2026-03-11` on every call. An HTTP Request gets `Notion-Version: 2022-02-22` only when it names no version of its own: that is the version n8n's Notion credential sends, so an imported raw call gets the response shapes it was built against, and a request that needs a newer version (data sources, 2025-09-03) sets the header itself. Its test reads the integration's bot user. The integration sees only the pages and databases shared with it in Notion (**⋯ → Connections**) |
| `cloudflareApi` | an HTTP Request that signs in with it, for Cloudflare's v4 API: a user or account-owned API token, sent as a bearer token; its test is Cloudflare's own token check, `GET /client/v4/user/tokens/verify`, and, because that check refuses an account-owned token, a 401 or 403 there is followed by `GET /client/v4/accounts?per_page=1`, whose answer decides |
| `wooCommerceApi` | an HTTP Request that signs in with it, for a WooCommerce store's REST API: the **Store URL** and a consumer key and secret, sent as basic auth over `https` only (n8n's option to put them in the query string is not offered, since it writes both secrets into every URL); its test reads one product |
| `oAuth2Api` | n8n's generic OAuth2 API, for the HTTP Request node: your own provider's authorization and token URLs, client ID and secret, scope, and grant, which is authorization code and PKCE through Connect, or client credentials fetched by the server (see [Generic OAuth2](#generic-oauth2)) |

Three details in that table are load-bearing rather than arbitrary. `wahaApi`'s
`baseUrl` is deliberately **not** marked secret, because a declarative pack reads
it as `{{ $credentials.baseUrl }}` to build every request and `$credentials`
exposes non-secret fields only. Marking it secret would leave the pack with no
address to call. `openAiApi`'s field is spelled `apiKey` rather than the generic
`token` because that is what n8n calls it, and an imported workflow names
`openAiApi`. And `jwtAuth` reads its key material by the algorithm's family: the
`secret` field is the shared passphrase an HS token was signed with, `publicKey`
the PEM key an RS, PS or ES token's signature is checked against, and the key
type has to agree with the algorithm: a credential that declares a PEM key while
naming an HMAC algorithm is refused rather than verified against a public key
used as a shared secret. `privateKey` is what the JWT node signs with; verifying
never reads it.

Every ID and every field key is byte-identical to what an earlier version of this
catalogue held, because a stored credential row is keyed by that ID and its
sealed payload by those keys. Changing one makes an existing credential stop
resolving with no way to recover it. [Credential
types](/reference/credential-types/) is the per-type field reference, generated
from the live catalogue: every field, which are secret, and what an empty
`allowedDomains` list means.

A `Registry` type holds them rather than a bare map, so the catalogue validates
its entries: a type marking an undeclared field as secret is refused, as is a
duplicate ID or an unknown property kind. Unlike the [node
registry](/concepts/node-registry/), though, it is not assembled in the
composition root: it is a package-level singleton built in a variable
initialiser, which panics if the built-in types are invalid. Composition extends
it exactly once at boot, before anything reads it: first with the
`credentialTypes` that directory node packs declare, then with a community
package's credential types when the JavaScript sidecar is on. Nothing writes to
it afterwards.

A type states what an empty `allowedDomains` means for it. `DefaultDomains` is a
fixed list, for a service at one address (`openAiApi`, `openRouterApi`, the
Google types). `DefaultDomainsFrom` names a field whose URL host is the default,
for a type that carries its own address (`telegramApi` and `wahaApi` name
`baseUrl`, `wordpressApi` names `url`). `NeverSentOverHTTP` marks a type the
host never places on a request whose URL a node chooses (the database types,
SQLite, `jwtAuth` and `hmacAuth`), so it is never counted as unscoped. A type
that sets none of them has no default, and an empty list means any host.

There is one masking subtlety worth knowing if you author a type. Whether a
field is *secret* (never returned by the API) is a separate flag from whether
the editor *masks* it. Conflating them would make a masked-but-readable field
start coming back as the redaction placeholder, and users would overwrite real
values with it.

## Credential types from node packs

A pack that calls a host's own API usually wants a credential shaped for that
API rather than a generic header credential: a base URL the pack reads, a key it
never shows, a test that proves the key works. A directory node pack declares
one in its manifest:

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

The declaration becomes exactly the `Type` a built-in is:

| Manifest | Registered type |
| --- | --- |
| `id`, `displayName`, `description` | the same fields |
| `fields[]` (`key`, `label`, `description`, `kind`, `required`, `default`, `options`, `typeOptions`) | `Properties`, in the shared property language. `kind` and `options` are validated and stored with the type, and pick the control the form shows. Whether a value is one of the options is not checked on save. |
| `fields[].secret: true` | the key is added to `Secrets`, and the field is also masked (`typeOptions.password`); `GET /credential-types` reports `secret: true, masked: true` |
| `fields[].typeOptions.password` without `secret` | `masked: true`: hidden in the editor while typed, still returned by the API |
| `authenticate` | the placement descriptor above, any of the six placements |
| `test` | the probe [Testing a credential](#testing-a-credential) runs |
| `defaultDomains` / `defaultDomainsFrom` | the default host scope (one or the other, not both) |

Rules the loader and `nodepackgen validate` both enforce, each reported at its
JSON path (`$.credentialTypes[0].authenticate.value` and so on):

- **Namespace.** The ID is the pack's own `type`, a dot, and one word of letters
  and digits: `pack.acme.api` for the pack `pack.acme`. No built-in ID contains
  a dot (a test holds that line), so a pack type can never shadow a built-in,
  and one pack cannot claim a name inside another's namespace. A
  `credentialType` one word inside the pack's namespace must be declared by the
  pack. A pack declaring types needs a `type` without surrounding spaces and
  outside the reserved `kilasflow.` namespace.
- **Length.** At most 64 characters, the width of the stored credential's type
  column.
- **Fields.** At least one; keys unique, not starting with `$` and without a
  comma (the store keeps its own bookkeeping under those). `kind` is `string`,
  `number`, `boolean` or `options`. A stored credential value is a string, so a
  `default` must be written as a string too. `options` is required on an options
  field and refused on any other.
- **Templates.** Every `{{ key }}` in `authenticate.name`, `authenticate.value`
  and `test.url` names a declared field; `basicAuth`'s `user` and `password`
  name declared fields; `header` and `query` need a name and a value, `bearer`
  and `custom` a value. A `custom` value, with its fields filled in, must be a
  JSON object holding only `headers` and `qs` objects of strings. A `test`
  method is `GET`, `HEAD` or `POST`. `defaultDomainsFrom` names a declared
  field that is not secret, because the scope is read back and shown.
- **What signs must be secret.** Every field `authenticate.value` references,
  `basicAuth`'s `password`, and a trigger's `hmac.secretCredential.field` (when
  it names the pack's own type) must be declared `secret`. A field that is not
  is stored in plaintext, returned by `GET /credentials/{id}` and left out of the
  scrubbing that keeps secrets out of error text. A header or query `name` and
  `basicAuth`'s `user` may be readable.
- **Default domains.** Each `defaultDomains` entry is a host name, or `*.` and a
  host name of at least two labels (`*.acme.example`, never `*.com`). A port, a
  scheme, a path, a space, or a wildcard over an IP address is refused.
- **What a pack may not say.** `dial` and `neverSentOverHttp` exist on built-in
  types and are refused as unknown keys in a manifest: both relax a check the
  host makes, and only the binary may claim them.

**Immutability.** A released ID is a contract with every credential row stored
under it: the row is keyed by the ID, its sealed payload by the field keys.
The loader enforces the part it can see: when two installed packs (typically two
versions of one pack) declare the same ID, their declarations must be identical,
or the boot is refused with "a released credential type is immutable, so give
the changed declaration a new id". The part it cannot see is a contract on the
author: never rename or remove a released field key, and never flip its `secret`
flag, in a later release. Declare a new ID (`pack.acme.apiV2`) instead.

Where the types appear once loaded: `GET /credential-types` lists them in the
same shape as a built-in, the editor's credential form renders their fields,
the routing interpreter and a trigger's lifecycle requests sign with their
`authenticate`, the credential test runs their `test`, and confinement reads
their default scope. Any pack may name another pack's type: the loader reads
every pack and registers every declared type before it installs any pack, so a
trigger pack can borrow a sibling's type whatever the directory order.

What refuses the boot:

| Situation | Result |
| --- | --- |
| Two installed packs declare one ID identically | registered once |
| Two installed packs declare one ID differently | refused, naming both pack directories |
| A pack declares an ID the deployment already registered | refused, naming the existing type's display name |
| A community package (sidecar) declares an ID a pack already registered | refused by the sidecar loader, naming the ID |
| The server supplied no credential registry to the loader | refused, naming the pack |

Notes:

- A type with no `authenticate` is allowed. It cannot sign a request, but it can
  hold a trigger's HMAC signing secret (`trigger.hmac.secretCredential`), whose
  `field` must then be a declared field.
- A type without `defaultDomains` or `defaultDomainsFrom` is unscoped when its
  owner saves no domains, so an embedded editor or a scoped agent token cannot
  attach it. A pack type for a host API should name its base URL field.
- Credential types are global. A pack scoped with `visibleTo` still registers
  its types for every tenant, because the credential catalogue has no tenant
  dimension: every tenant's `GET /credential-types` lists them, names,
  fields and `defaultDomains` included, so do not put anything confidential in
  a declaration.
- Only directory packs register types. An embedded pack (compiled into the
  binary) that needs a new type adds it to `builtin.go` instead.
- Uninstalling the pack removes the type at the next boot. Credential rows of
  that type stay stored and sealed but can no longer sign a request, and one
  saved without domains reads as unscoped, until a pack declaring the same ID
  is installed again.

## API operations

`GET /api/v1/credential-types` lists the catalogue and each type's fields.
`POST /api/v1/credential-types/{type}/test` tests a payload before it is saved.
`GET`, `POST`, `PUT` and `DELETE` on `/api/v1/credentials` manage stored
credentials, and `POST /api/v1/credentials/{id}/test` tests a stored one.
`POST /api/v1/credentials/{id}/oauth/start` returns a Google authorization URL,
a Microsoft one under the credential's tenant for `microsoftOutlookOAuth2Api`
and `microsoftExcelOAuth2Api`, Reddit's for `redditOAuth2Api`, Slack's for
`slackOAuth2Api`, Supabase's for `supabaseOAuth2Api`,
or the credential's own for `oAuth2Api`, for the Connect popup (`window.open`, never an iframe). The browser lands on
`/oauth/callback`, which stores the tokens and posts a message to the opener.
See the [HTTP API reference](/reference/api/).

A Google credential reads back with `connected`, and with `connectedAs` when
KilasFlow knows which account signed in. After the code exchange the callback
asks Google for the account's email address, using only the scopes the
credential already has: the Gmail profile for `gmailOAuth2`, and Drive's
`about` call for `googleDriveOAuth2Api`, both Sheets types and
`googleDocsOAuth2Api` (their default scope includes `drive.metadata.readonly`
or `drive.file`). `googleCalendarOAuth2Api` reads the primary calendar's id,
which is the account's address. `microsoftOutlookOAuth2Api` and
`microsoftExcelOAuth2Api` ask Microsoft
Graph's `/me` under `User.Read`, and records its mail address or, without
one, its user principal name. `redditOAuth2Api` asks Reddit's `/api/v1/me`
under `identity` and records the username as `u/<name>`. `youTubeOAuth2Api` and
`googleTasksOAuth2Api` have no call under their scopes that names an address,
so they connect without `connectedAs`. `slackOAuth2Api` calls Slack's `auth.test` with the bot token
and records the workspace and the bot's user name, as `Workspace (bot-name)`.
`supabaseOAuth2Api` lists the account's projects and records their organization, as
`organization <slug>`, or nothing when they are in more than one.
No profile scope
is added. The
address is stored as the non-secret field `account`. If the call fails, for
example because the Drive scope was removed from a Sheets credential or
`outbound.allowed_hosts` does not admit the Google API host, the credential
is still connected and `connectedAs` is left out. The address is cleared when
the refresh token is cleared or the client ID changes. Only Connect writes
it: an `account` sent on create or update is ignored.

A reconnect that brings no refresh token keeps the stored one only when the
account it signed in as is known to be the one recorded (Google issues a
refresh token on the first consent alone). Signed in as another account, or
one the identity call could not name, the stored refresh token is cleared and
the popup says the credential cannot stay connected, rather than letting the
next refresh switch it back to the previous account. A Microsoft credential
always asks for `offline_access`, which is what makes Microsoft issue a refresh
token, and records the scope it asked for: Microsoft's own answer leaves
`offline_access` out. A Reddit credential asks for `duration=permanent`, which
is what makes Reddit issue a refresh token, and sends no PKCE challenge:
Reddit documents none, and a web app's code is useless without the client
secret, which only the server holds. The state is still signed and bound to
the browser that pressed Connect. Its client authenticates with HTTP Basic at
Reddit's token endpoint, as Reddit requires.
A generic `oAuth2Api` credential has no identity call, so the account is never
known: a reconnect that brings no refresh token clears the stored one too, but
the credential stays connected on its new access token, because a provider
need not issue refresh tokens at all. A `supabaseOAuth2Api` credential names an
organization, which two people can share, so there too a sign-in without a
refresh token clears the stored one.

A refused credential answers `422` with `errors[].location` naming the body
field: `body.name` (at most 120 characters), `body.type`, `body.allowedDomains`
or `body.fields.<key>`.
The message names the field by its label, for example `Header name is
required.`.

### A credential in use

`GET /api/v1/credentials/{id}` answers with `usedBy`: the workflows whose
draft or published version attaches the credential, each with its name,
whether it is active, and the names of the nodes involved. It is left out when
nothing uses the credential, and always for an API key with scopes, which must
not learn the names of workflows outside its grant. The listing never carries
it, because it would scan every workflow once per credential.

`DELETE /api/v1/credentials/{id}` refuses to delete a credential in use. It
answers `409` with one entry per workflow in `errors` (`location`
`workflows/<id>`), and the credential stays. Send `?force=true` to delete it
anyway. The dashboard's delete dialog lists the workflows first and sends
`force` only after showing them.

Two more checks catch a credential that disappears anyway:

- **Activation** refuses a workflow whose enabled nodes attach a credential this
  tenant does not have. The `422` names the node, its id, the credential type
  and the credential id (code `config.invalid`, path
  `/nodes/N/credentials/<type>`). A disabled node is not checked, because it
  never runs.
- **A run** that reaches a node whose credential is gone fails with
  `node "<name>": credential "<id>" no longer exists in this workspace: attach
  another credential to this node`.

Every create, update, delete and test of a stored credential, and every Google
Connect, appends a row to the `credential_events` table. A row names the
credential as it was at the time (id, name and type) and who acted: `user` with
the signed-in address, or `key` with the API key's name and id. Nobody is
named when authentication is off. A test records its verdict (`ok`, `failed`
or `untestable`). The Google callback arrives without a principal, so it is
attributed to whoever started that Connect, matched by the nonce hash the
two rows share. A token refresh is the server acting on its own and records
nothing. The row is written after the operation succeeds and is not part of
its transaction: if the audit insert fails, the error is logged and the
operation still succeeds. There is no endpoint that reads the trail yet; query
the table.

## Google Connect

The popup's `state` is signed, but a signature only proves the server minted
it, not who is holding it. On its own, a state works for anyone who has the
link. Someone could start Connect on their own credential and send the
authorize URL to a victim, and the victim's consent would store the victim's
Google tokens in the sender's credential. Three things close that:

- **The state is bound to the browser that started it.** The start response
  sets a fresh random nonce as a cookie named `kilasflow_oauth_…`. The cookie is
  `HttpOnly`, `SameSite=Lax`, scoped to the callback path, `Secure` when the
  callback is served over https, and lives as long as the state (ten minutes).
  The state carries the nonce's hash, never the nonce, because the state
  travels in URLs. The callback completes only when the browser presents the
  matching nonce. `Lax` is the strictest mode that works here: the callback is
  a top-level navigation arriving from Google, which `Lax` sends the cookie on
  and `Strict` does not.
- **A state is used once.** The callback records the state before it exchanges
  the code, and a second callback with the same state is refused. The record is
  kept in the database, in the table that already backs `Idempotency-Key`,
  under a key that no request header can spell. A replay that reaches another
  replica is refused there too, and the record expires with the state.
- **The code needs PKCE.** The authorize URL carries an S256
  `code_challenge`, and the exchange sends the matching `code_verifier`. The
  verifier is derived from the browser's nonce under the server key, so nothing
  is stored between start and callback, and a code lifted from a redirect
  cannot be exchanged without the cookie.

The start request and the callback have to reach the same host, or the browser
will not send the cookie back. Behind a proxy that rewrites `Host` (the web dev
server's proxy does this), set `server.public_url` to the address the browser
uses.

An [embed session](/concepts/tenancy-and-embedding/) may read the credential
list, because an editor has to offer a picker. It may do nothing else with
credentials. The list it reads holds only the credentials its session was
granted, and they are chosen in the query before the page is cut, so neither the
rows nor the paging cursor name any other credential.

An embed session and a scoped API key may not save or run a workflow that
attaches an **unscoped** credential: one that would be sent over HTTP and has no
allowed domains of its own or from its type. Either caller may edit where a
request goes, so such a credential would, in their hands, be a way to read its
secret. Scope the credential and the refusal goes away. Database, SQLite and JWT
credentials are never unscoped in this sense: they are not placed on a request
whose URL a node chooses. Nor is a credential a Webhook or Form trigger uses to
verify the requests arriving at it, which it never sends, nor one on a disabled
node, which never runs. See
[what a session may actually do](/concepts/tenancy-and-embedding/#credentials-in-a-confined-callers-document).

## Generic OAuth2

`oAuth2Api` is n8n's generic OAuth2 credential, under n8n's ID and field keys:
`grantType` (`authorizationCode`, `pkce` or `clientCredentials`), `authUrl`,
`accessTokenUrl`, `clientId`, `clientSecret`, `scope`, `authQueryParameters`
and `authentication` (`header` sends the client as HTTP Basic, n8n's default;
`body` sends `client_id` and `client_secret` as form fields). The token it
holds is sent as `Authorization: Bearer …`.

- **Authorization code and PKCE** sign in through the same Connect popup as
  the Google types, against the credential's own authorization URL: the state
  is signed, bound to the browser and used once, and every authorize URL
  carries an S256 PKCE challenge whatever the grant. `pkce` differs only in
  that the client secret may be left empty. Register the **OAuth redirect URL**
  the form shows with your provider. `authQueryParameters` is appended to the
  authorize URL, and may not set `client_id`, `redirect_uri`, `response_type`,
  `state`, `scope` or the PKCE parameters, which are what bind the sign-in. The
  access token is refreshed with the refresh token before it expires, as a
  Google token is.
- **Client credentials** has nobody to sign in. The server fetches a token from
  the token URL the first time the credential is used, keeps it sealed in the
  credential, and fetches another when it is within two minutes of expiry. A
  token answered with no `expires_in` is kept until the credential changes.

Both URLs are the credential's own, so both go through the outbound policy:
the authorization URL must be `http` or `https` and pass the instance's host
allowlist before a browser is sent to it, and the token URL passes the same
check and is called through the guarded client, so the private-address rule
applies at dial time, the request stays on the token endpoint's host across a
redirect, and it never steps down to plain `http`. A token request's error
names only the HTTP status and the provider's OAuth error code, never the body
of the answer, the client secret or a token.

**Allowed hosts** do not apply to the token request. They are where the access
token may be sent, which is the API. The token endpoint is usually another host:
`github.com` issues what `api.github.com` accepts. Holding the token request to
the list would make every such credential list its token host too, and so let
the bearer token go there. What keeps the client secret where its owner saved it
is the next rule.

The tokens are secrets: the API never returns them, and the form never shows
them. Changing the grant, either URL, the client ID or the scope clears the
stored tokens, so a refresh token is never sent to a token endpoint that did
not issue it; rotating the client secret keeps them. A credential that has not
been connected yet is refused before a request is signed, with a message that
says to press **Connect**, rather than sending an empty bearer token.

**Moving a URL to another server needs the client secret again.** This is
the general rule of [moving a credential](#moving-a-credential-needs-its-secrets-again)
applied to the generic type's own URLs. Whoever can edit the credential could
otherwise point the access token URL at a server they run, save, and receive the
stored `client_secret` with the next token request (the next client-credentials
fetch, or the next **Connect**'s code exchange). So an update that changes the
origin (scheme, host or port) of the access token URL or the authorization URL
must send `clientSecret` in the same request, typed again or cleared with an
empty string; otherwise it is refused with `422`, located on
`fields.clientSecret`, and nothing is stored. Such a move also clears the
tokens, as any URL change does, so the credential must be connected again. A
change that stays on the same origin keeps the secret, though it still clears
the tokens. That is another path or query, or the default port written out
(`https://id.example.com/v2/token`, `https://id.example.com:443/token`). The
tokens go because one host can serve several issuers (a realm or tenant per
path), and a refresh token belongs to one. Setting an authorization URL where
none was stored, or clearing one, is not a move: the client secret goes to the
token endpoint, never to the authorization URL. Widening the allowed domains is
a move too, since the access token goes wherever they admit: the update needs
`clientSecret` again and drops the tokens.

**One refresh per refresh token, across replicas.** Many providers rotate
refresh tokens: the old one is retired as the new one is issued, and some
revoke the whole grant when a retired one is presented again. Within a process
a renewal holds the credential's lock; across processes sharing a database it
also claims a lease on spending that refresh token, a row in the
`idempotency_keys` table whose key is a hash of the credential and the token.
The replica that claims it refreshes and stores the new pair; any other waits,
reading the credential again every 200 ms, and uses the token the first one
stored. A lease is given up once the answer is stored or the request fails,
and expires after two minutes if its holder dies mid-refresh, after which the
next run takes it over. A run that is cancelled while waiting stops waiting
and sends nothing. The renewal compares that expiry with each replica's own
clock, so replicas whose clocks disagree by more than about a minute and a
half can still overlap; keep them synchronised. Client-credentials tokens take
no lease: fetching one spends nothing, so two replicas fetching one each cost
a token request, not the grant. Microsoft Outlook and Excel credentials, whose refresh
tokens Microsoft rotates, take the same lease, and so do Google ones: Google
does not rotate its refresh tokens, so there the lease only saves a second
token request. A rotated token is stored even when the run that asked for it
is cancelled mid-refresh, since the old one is already retired. Reddit
credentials take the lease too; Reddit keeps the refresh token, so the answer
carries only a new access token. Supabase account credentials take it as well,
and store a new refresh token when Supabase sends one.

## Slack Connect

`slackOAuth2Api` connects a Slack app you create at api.slack.com/apps. Add the
**OAuth Redirect URL** the credential form shows under the app's **OAuth &
Permissions**. Slack accepts only `https` redirect URLs, so set
`server.public_url` to an `https` address first.

Connect sends the person to `https://slack.com/oauth/v2/authorize` with the
**Bot scopes** field as `scope` and the **User scopes** field as
`user_scope`. The bot scopes default to what the Slack node's operations call:
`chat:write`, `chat:write.customize`, the `channels`, `groups`, `im` and `mpim`
history and read scopes, `users:read` and `users.profile:read`. The user scopes
default to `search:read`, which message search needs; clear the field and save
to ask for none. The callback exchanges the code at `oauth.v2.access` with the
client ID and secret, and stores the bot token as `access_token` and the user
token, when Slack grants one, as `user_access_token`. Slack answers a refused
exchange with `200` and `ok: false`; the popup shows Slack's error code.

The authorization request does not use PKCE. Slack offers PKCE only to apps
declared public clients, a change Slack does not let an app undo, and gives
their refresh tokens a 30-day life. A server-side app keeps its client secret,
and the code is useless without it. The `state` is signed and bound to the
browser that started Connect, as for Google.

Slack tokens do not expire unless the app has **token rotation** turned on.
With rotation, Slack issues each token with a refresh token and a 12-hour
life, and both the bot and the user token rotate on their own schedules. The
server refreshes whichever is within two minutes of expiring, before a run sends
it, at `oauth.v2.access` with `grant_type=refresh_token`. Slack's refresh
tokens are single-use, so a renewal takes the same lease as Microsoft's, and a
token Slack has already rotated is stored even when the other one's refresh
fails. Without rotation nothing is refreshed.

## Supabase Connect

`supabaseOAuth2Api` connects a Supabase account, so the Supabase node can work in
any of its projects without a key pasted for each. Supabase signs people in
through an OAuth app you add to your own organization:

1. In the Supabase dashboard, open your organization's settings, then the
   **OAuth Apps** tab, and press **Publish OAuth app**.
2. Enter the redirect URL the credential form shows as its callback URL.
3. Give it **Read** access to **Projects** (to list them) and to **Secrets** (to
   read a project's API keys). It needs nothing else, and no write access.
4. Copy the client ID and the client secret into a **Supabase OAuth2 API**
   credential, save it and press **Connect**.

What the sign-in may do is set on the app, so the credential has no scope field.
After changing the app's permissions, press **Connect** again.

The authorization request uses PKCE, and both token requests authenticate the
client with HTTP Basic at `https://api.supabase.com/v1/oauth/token`. The token is
refreshed before a run uses it, under the same lease as the others.

**Two secrets, two addresses.** The account's token goes to `api.supabase.com`
and nowhere else, whatever **Allowed domains** says. With it the node reads the
chosen project's key and calls that project with the key, at
`https://<project reference>.supabase.co`. A reference is 20 lower-case letters
and digits; anything else is refused before a request is made, so a workflow
cannot name another host. Neither address is followed to another by a redirect,
and `outbound.allowed_hosts`, when set, has to admit both.

**Which key.** A secret key named `kilasflow`, then the one named `default`, then
the first secret key, then the legacy `service_role` key. Give KilasFlow a secret
key of its own by naming one `kilasflow`, so you can revoke it alone. No key is
ever created: a project without one gives an error that says where to make it.
Like a pasted key it bypasses row-level security, so whoever can edit a workflow
that attaches the credential can read and write every table of every project the
account can see.

The key is kept in the server's memory for five minutes and then dropped, never
in the database, and only for the tenant, the credential and the sign-in that
read it. Connecting again or changing the credential reads it anew. So a key read
before you revoke the OAuth app in Supabase may still be used for up to five
minutes; deleting the key itself stops it at once.

When Supabase refuses the key, the node reads it once more and sends the request
again. A create, update or delete that gets a `401` from anywhere else, such as a
function in your database, is not sent again, because it may have been made: the
error says so.

A project that is paused or unknown, and a missing permission, are remembered for
ten seconds, so a busy workflow does not use up the account's request limit. After
you restore a project or change the permission, a run may fail for that long. When
Supabase answers `429`, the node waits as long as it asks, up to five minutes.

The account's token cannot sign an HTTP Request: the Management API answers it
with the projects' keys, which would then sit in a run's items. Use a
`supabaseApi` credential for an HTTP Request to a project.

## Google service accounts

A `googleApi` credential signs in as a Google Cloud service account instead of
as a person. Its field keys are n8n's: **Service account email** (`email`), **Private
key** (`privateKey`, secret) and the optional **Impersonate a user**
(`delegatedEmail`) and **Region** (`region`, for Vertex AI only). The private key may be pasted as the PEM block, with its line
breaks written as `\n` the way the JSON key file holds them, or as the whole
JSON key file, in which case the email is read from it when the field is empty.
PKCS#8 (`BEGIN PRIVATE KEY`, what Google issues) and PKCS#1
(`BEGIN RSA PRIVATE KEY`) RSA keys are accepted; an encrypted key is refused. A
refusal never repeats the key.

Nothing is stored but those fields. Each time a node needs Google, the server
signs a short JWT with the key (RS256: `iss` the account, `scope` the scopes the
node needs, `aud` Google's token endpoint, an hour's `exp`, and `sub` only when a
user is impersonated) and exchanges it at `https://oauth2.googleapis.com/token`
for an access token. That address is fixed in the server, not read from the
credential. The exchange goes through `outbound.allowed_hosts` and the private
network guard like any other request, so an instance that does not admit
`oauth2.googleapis.com` refuses it.

The token is kept in memory, in the process that minted it, until two minutes
before it expires. A cached token is found by a hash of the key's own bytes
together with the account, the scopes and the impersonated user, so only a
caller holding the same private key can reach it: two tenants cannot share one,
and a rotated key mints a new token. A token Google issues for two minutes or
less is used once and not kept. Concurrent runs that need the same token wait
for one exchange instead of each making their own.

The scopes are the least each call needs: `spreadsheets` for the Google Sheets
node and its pickers, `spreadsheets.readonly` for the trigger and its pickers,
`drive.metadata.readonly` to list spreadsheets in the picker, and `drive.file`
for the node's Delete Document, which Google Drive carries out. They are decided
by the node, never by the credential. With domain-wide delegation the Workspace
admin must authorize the client ID for each scope used. A service account sees
only the spreadsheets shared with its address unless it impersonates a user.

[Embeddings Google Vertex](/reference/node-catalogue/#kilasflowembeddingsgooglevertex)
asks for `cloud-platform`, whose reach is what IAM grants the account: give it
the Vertex AI User role (`roles/aiplatform.user`) in the project, and enable the
Vertex AI API there. It always calls as the service account itself; **Impersonate
a user** is for Workspace data and is not sent to Vertex AI. **Region** is where
its models run when the node names no region of its own, and `us-central1` when
it is empty. Set it when the text has to stay in one place.

A service account is not a generic credential: the HTTP Request node and the
other Google nodes refuse it, because its token is minted per node and scope.
Its test mints a token and asks the Sheets API for a spreadsheet that does not
exist. A `404` means Google accepted the token; a `403` usually means the Sheets
API is not enabled in the account's Cloud project, which a credential used only
for Vertex AI does not need. The test does not call Vertex AI.

## AWS access keys

An `aws` credential holds an IAM access key under n8n's field keys: **Region**
(`region`, `us-east-1` when empty), **Access key ID** (`accessKeyId`), **Secret
access key** (`secretAccessKey`, secret) and, for a temporary key AWS STS issued,
**Session token** (`sessionToken`, secret). A temporary key stops working when
its token expires; nothing renews it.

The secret access key is never sent. Each request carries a signature made with
it (AWS Signature Version 4), which covers the host, the path and the body and is
good for a few minutes, so the server's clock has to be right. A session token
does go with the request, in `X-Amz-Security-Token`, so a signed request follows
no redirect at all.

Like a service account, the key is not a generic credential: the signature names
one AWS service, so only a node that calls that service can use it, and the HTTP
Request node refuses it. Today that is Embeddings AWS Bedrock, which needs
`bedrock:InvokeModel` on the model.

A region is a part of the host a request goes to, so only a region code is
accepted. China's regions and AWS's isolated ones do not answer under
`amazonaws.com` and are refused. Changing the region moves the hosts the key is
for, so the secret has to be entered again.

Its test signs a `GetCallerIdentity` request to AWS STS in the credential's
region, which needs no permission: it proves the key, not what the key may do.
AWS's error code is shown when it is refused, never its message, which can repeat
the session token. Roles (`awsAssumeRole` in n8n) and the server's own AWS
identity are not supported.

## Source

`internal/credentials/credentials.go` (`Split`, `Cipher`, `AllowsHost`,
`KeyFromEnvironment`), `internal/credentials/scope.go` (`EffectiveDomains`,
`DefaultDomains`, `Unscoped`), `internal/workflow/compiler.go`
(`undeclaredCredentials`), `internal/credentials/registry.go` (`Placement`,
`Authentication`, `ApplyAuthentication`, `RunTest`),
`internal/credentials/builtin.go` (the built-in types, including Google Drive, Gmail and Google Sheets OAuth2),
`internal/credentials/oauth2.go` (the generic `oAuth2Api` type, its authorize URL and token requests),
`internal/credentials/microsoft.go` (the `microsoftOutlookOAuth2Api` and `microsoftExcelOAuth2Api` types, their tenant, endpoints and Connect scopes),
`internal/credentials/reddit.go` (the `redditOAuth2Api` type, its endpoints, scope and User-Agent),
`internal/credentials/destination.go` (`TargetFields`, `RequireSecretsOnNewTarget`: which fields say where a secret goes, and the update rule),
`internal/credentials/slack.go` (the `slackOAuth2Api` type, its scopes and token requests),
`internal/credentials/supabase.go` (the `supabaseOAuth2Api` type and its reads of the Management API) and
`nodes/supabase_oauth.go` (the project keys the Supabase node keeps),
`internal/repository/refresh.go` (renewing an OAuth token on `Resolve`),
`internal/credentials/serviceaccount.go` (the `googleApi` type, its key parsing,
the JWT bearer exchange and the token cache),
`internal/credentials/aws.go` (the `aws` type and its test) and
`internal/awssigv4/awssigv4.go` (the request signature),
`internal/nodepack/credentialtypes.go` (a pack's `credentialTypes`: the
declaration, its checks and its registration) and `internal/nodepack/loaddir.go`
(the two-pass load that registers them before any pack installs),
`internal/repository/credentials.go` (the storage split and `Resolve`),
`internal/engine/authenticate.go` (the domain check on the run path),
`internal/engine/secret_scrub.go` and `internal/credentials/scrub.go` (scrubbing
a node's error of the secrets it resolved), `internal/safehttp/redact.go`
(`RedactError`).
