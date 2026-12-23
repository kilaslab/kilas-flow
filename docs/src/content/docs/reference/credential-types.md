---
title: Credential types
description: Every credential type the server knows — its fields, which are secret, where an empty allowed-domains list may send it — generated from the live catalogue.
sidebar:
  order: 8
---

<!-- Generated from GET /api/v1/credential-types of a real binary by scripts/generate-node-catalogue.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the credential-type catalogue a real binary serves at `GET /api/v1/credential-types`, not hand-written.

**66 credential types ship**; a directory node pack can declare more of its own ([credential types in a pack](/reference/node-packs/#credential-types)), and the server that loads it lists those too. The concepts page covers [how a credential is stored, scoped and tested](/concepts/credentials/); this page is the per-type field reference an integrator or editor renders a form from.

| ID | Name | Fields | Testable |
| --- | --- | --- | --- |
| [`airtableTokenApi`](#airtabletokenapi) | Airtable Personal Access Token | `accessToken` | yes |
| [`anthropicApi`](#anthropicapi) | Anthropic | `apiKey`, `url` | yes |
| [`apiTemplateIoApi`](#apitemplateioapi) | APITemplate.io | `apiKey` | yes |
| [`aws`](#aws) | AWS | `region`, `accessKeyId`, `secretAccessKey`, `sessionToken` | yes |
| [`azureOpenAiApi`](#azureopenaiapi) | Azure OpenAI | `apiKey`, `resourceName`, `apiVersion`, `endpoint` | yes |
| [`cloudflareApi`](#cloudflareapi) | Cloudflare | `apiToken` | yes |
| [`cohereApi`](#cohereapi) | Cohere | `apiKey`, `url` | yes |
| [`discordBotApi`](#discordbotapi) | Discord Bot | `botToken` | yes |
| [`discordWebhookApi`](#discordwebhookapi) | Discord Webhook | `webhookUri` | yes |
| [`facebookGraphApi`](#facebookgraphapi) | Facebook Graph API | `accessToken` | yes |
| [`githubApi`](#githubapi) | GitHub | `server`, `user`, `accessToken` | yes |
| [`gmailOAuth2`](#gmailoauth2) | Gmail OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleAdsOAuth2Api`](#googleadsoauth2api) | Google Ads OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account`, `developerToken` | no |
| [`googleAnalyticsOAuth2Api`](#googleanalyticsoauth2api) | Google Analytics OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleApi`](#googleapi) | Google Service Account | `email`, `privateKey`, `delegatedEmail`, `region` | yes |
| [`googleCalendarOAuth2Api`](#googlecalendaroauth2api) | Google Calendar OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleDocsOAuth2Api`](#googledocsoauth2api) | Google Docs OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleDriveOAuth2Api`](#googledriveoauth2api) | Google Drive OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleGeminiApi`](#googlegeminiapi) | Google Gemini | `apiKey` | yes |
| [`googleOAuth2Api`](#googleoauth2api) | Google OAuth2 API | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | no |
| [`googlePalmApi`](#googlepalmapi) | Google Gemini (native API) | `host`, `apiKey` | yes |
| [`googleSheetsOAuth2Api`](#googlesheetsoauth2api) | Google Sheets OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleSheetsTriggerOAuth2Api`](#googlesheetstriggeroauth2api) | Google Sheets Trigger OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`googleTasksOAuth2Api`](#googletasksoauth2api) | Google Tasks OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`hmacAuth`](#hmacauth) | HMAC Signature | `secret`, `signatureHeader`, `algorithm`, `timestampHeader`, `tolerance`, `signedContent` | no |
| [`httpBasicAuth`](#httpbasicauth) | HTTP Basic Auth | `user`, `password` | no |
| [`httpBearerAuth`](#httpbearerauth) | HTTP Bearer Auth | `token` | no |
| [`httpCustomAuth`](#httpcustomauth) | HTTP Custom Auth | `json` | no |
| [`httpHeaderAuth`](#httpheaderauth) | HTTP Header Auth | `name`, `value` | no |
| [`httpQueryAuth`](#httpqueryauth) | HTTP Query Auth | `name`, `value` | no |
| [`huggingFaceApi`](#huggingfaceapi) | Hugging Face | `apiKey` | yes |
| [`imap`](#imap) | IMAP | `user`, `password`, `host`, `port`, `secure`, `allowUnauthorizedCerts` | yes |
| [`jwtAuth`](#jwtauth) | JWT Auth | `keyType`, `secret`, `publicKey`, `privateKey`, `algorithm` | no |
| [`kafka`](#kafka) | Kafka | `clientId`, `brokers`, `ssl`, `ca`, `cert`, `key`, `allowUnauthorizedCerts`, `authentication`, `username`, `password`, `saslMechanism` | yes |
| [`linkedInOAuth2Api`](#linkedinoauth2api) | LinkedIn OAuth2 | `accessToken` | yes |
| [`microsoftExcelOAuth2Api`](#microsoftexceloauth2api) | Microsoft Excel OAuth2 | `clientId`, `clientSecret`, `tenantId`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`microsoftOutlookOAuth2Api`](#microsoftoutlookoauth2api) | Microsoft Outlook OAuth2 | `clientId`, `clientSecret`, `tenantId`, `access_token`, `refresh_token`, `expiry`, `scope`, `useShared`, `userPrincipalName`, `account` | yes |
| [`mistralCloudApi`](#mistralcloudapi) | Mistral Cloud | `apiKey` | yes |
| [`mysql`](#mysql) | MySQL | `host`, `port`, `database`, `user`, `password`, `tls` | yes |
| [`notionApi`](#notionapi) | Notion | `apiKey` | yes |
| [`oAuth2Api`](#oauth2api) | OAuth2 API | `grantType`, `authUrl`, `accessTokenUrl`, `clientId`, `clientSecret`, `scope`, `authQueryParameters`, `authentication`, `access_token`, `refresh_token`, `expiry` | no |
| [`openAiApi`](#openaiapi) | OpenAI | `apiKey`, `url` | yes |
| [`openRouterApi`](#openrouterapi) | OpenRouter | `apiKey` | yes |
| [`openWeatherMapApi`](#openweathermapapi) | OpenWeatherMap | `accessToken` | yes |
| [`pineconeApi`](#pineconeapi) | Pinecone | `apiKey` | yes |
| [`postgres`](#postgres) | PostgreSQL | `host`, `port`, `database`, `user`, `password`, `sslMode` | yes |
| [`qdrantApi`](#qdrantapi) | Qdrant | `apiKey`, `qdrantUrl` | yes |
| [`rabbitmq`](#rabbitmq) | RabbitMQ | `hostname`, `port`, `username`, `password`, `vhost`, `ssl`, `ca`, `disableTlsVerification` | yes |
| [`redditOAuth2Api`](#redditoauth2api) | Reddit OAuth2 API | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`redis`](#redis) | Redis | `password`, `user`, `host`, `port`, `database`, `ssl`, `disableTlsVerification` | yes |
| [`serpApi`](#serpapi) | SerpAPI | `apiKey` | yes |
| [`slackApi`](#slackapi) | Slack | `accessToken`, `signatureSecret` | yes |
| [`slackOAuth2Api`](#slackoauth2api) | Slack OAuth2 API | `clientId`, `clientSecret`, `scope`, `userScope`, `signatureSecret`, `access_token`, `refresh_token`, `expiry`, `user_access_token`, `user_refresh_token`, `user_expiry`, `account` | yes |
| [`smtp`](#smtp) | SMTP | `user`, `password`, `host`, `port`, `secure`, `disableStartTls` | yes |
| [`sqlite`](#sqlite) | SQLite file | `path` | yes |
| [`supabaseApi`](#supabaseapi) | Supabase | `host`, `serviceRole` | yes |
| [`telegramApi`](#telegramapi) | Telegram | `accessToken`, `baseUrl` | yes |
| [`todoistApi`](#todoistapi) | Todoist | `apiKey` | yes |
| [`virusTotalApi`](#virustotalapi) | VirusTotal | `accessToken` | yes |
| [`wahaApi`](#wahaapi) | WAHA | `baseUrl`, `apiKey` | no |
| [`whatsAppApi`](#whatsappapi) | WhatsApp Business Cloud | `accessToken`, `businessAccountId` | yes |
| [`whatsAppTriggerApi`](#whatsapptriggerapi) | WhatsApp Trigger | `clientId`, `clientSecret`, `verifyToken` | no |
| [`wooCommerceApi`](#woocommerceapi) | WooCommerce | `url`, `consumerKey`, `consumerSecret` | yes |
| [`wordpressApi`](#wordpressapi) | WordPress | `url`, `username`, `password` | yes |
| [`youTubeOAuth2Api`](#youtubeoauth2api) | YouTube OAuth2 | `clientId`, `clientSecret`, `access_token`, `refresh_token`, `expiry`, `scope`, `account` | yes |
| [`zendeskApi`](#zendeskapi) | Zendesk | `subdomain`, `email`, `apiToken` | yes |

## airtableTokenApi

An Airtable personal access token, sent as a bearer token to Airtable's REST API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | Create one at airtable.com/create/tokens with the data.records:read and data.records:write scopes (and schema.bases:read for the base, table and column pickers), and grant it the bases the workflow uses. |

An empty allowed-domains list means **`api.airtable.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## anthropicApi

An Anthropic API key, for the Anthropic Chat Model and its native Messages API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from the Claude Console (platform.claude.com), in the form sk-ant-…. |
| `url` | no | no | `https://api.anthropic.com` | Leave it empty for Anthropic. Set it to reach the Messages API through a gateway or a proxy. |

An empty allowed-domains list means **the host of `url`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## apiTemplateIoApi

An APITemplate.io API key, for the APITemplate.io node's image and PDF generation.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | The key shown under API Integration in your APITemplate.io account. |

An empty allowed-domains list means **`rest.apitemplate.io`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## aws

An AWS IAM access key and the region it is used in, for the Embeddings AWS Bedrock node.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `region` | no | no | `us-east-1` | The region's code, such as us-east-1 or eu-central-1. Each region serves its own set of Bedrock models. China's regions are not supported. |
| `accessKeyId` | yes | no | — | The key's public half, in the form AKIA… or, for a temporary key, ASIA…. |
| `secretAccessKey` | yes | yes | — | Signs each request on this server and is never sent. |
| `sessionToken` | no | yes | — | Only for a temporary key issued by AWS STS, which stops working when the token expires. Leave it empty otherwise. |

An empty allowed-domains list means **`bedrock-runtime.{region}.amazonaws.com`, `sts.{region}.amazonaws.com`** for this type, with the credential's own `region` in place of `{region}`.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## azureOpenAiApi

An Azure OpenAI resource's key, name and API version, for the Azure OpenAI Chat Model.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | One of the resource's two keys, from Keys and Endpoint in the Azure portal. |
| `resourceName` | yes | no | — | The resource's name, the first label of https://<name>.openai.azure.com. |
| `apiVersion` | yes | no | `2025-03-01-preview` | The api-version every call sends. |
| `endpoint` | no | no | — | Leave it empty to use https://<resource name>.openai.azure.com. A custom endpoint outside the default domains needs Allowed domains set to its host. |

An empty allowed-domains list means **`*.openai.azure.com`, `*.cognitiveservices.azure.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## cloudflareApi

A Cloudflare API token, sent as a bearer token to Cloudflare's v4 API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiToken` | yes | yes | — | A user API token (My Profile, API Tokens) or an account-owned token (Manage Account, API Tokens), with the permissions the workflow's calls need. The legacy Global API Key is not a token and does not work here. |

An empty allowed-domains list means **`api.cloudflare.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## cohereApi

A Cohere API key, for the Embeddings Cohere and Reranker Cohere nodes.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from dashboard.cohere.com, under API keys. |
| `url` | no | no | `https://api.cohere.com` | Leave it as it is for Cohere. Set it only to reach Cohere's API through a gateway or a proxy. |

An empty allowed-domains list means **the host of `url`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## discordBotApi

A Discord application's bot token.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `botToken` | yes | yes | — | The token from your application's Bot page in the Discord developer portal. |

An empty allowed-domains list means **`discord.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## discordWebhookApi

A Discord channel webhook. The URL is the whole secret: anyone holding it can post to the channel.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `webhookUri` | yes | yes | — | The URL Discord shows under Channel settings, Integrations, Webhooks, in the form https://discord.com/api/webhooks/ID/TOKEN. |

An empty allowed-domains list means **`discord.com`, `discordapp.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## facebookGraphApi

A Meta access token, sent to the Graph API as its access_token query parameter.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | A user, page or system-user access token from the Meta app, with the permissions the workflow's calls need. |

An empty allowed-domains list means **`graph.facebook.com`, `graph-video.facebook.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## githubApi

A GitHub personal access token, for the GitHub node and for an HTTP Request that signs in as GitHub.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `server` | no | no | `https://api.github.com` | The REST API's base URL. Change it only for GitHub Enterprise Server, for example https://github.example.com/api/v3. |
| `user` | no | no | — | Your GitHub username. Optional: the token alone signs requests. |
| `accessToken` | yes | yes | — | A personal access token (classic or fine-grained) with the scopes your requests need. |

An empty allowed-domains list means **the host of `server`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## gmailOAuth2

Connects to Gmail. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/gmail.modify` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleAdsOAuth2Api

Connects to the Google Ads API. Client ID and secret can be from your Google Cloud project or the platform app; the developer token is your Google Ads manager account's.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/adwords` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |
| `developerToken` | yes | yes | — | From the API Center of your Google Ads manager account. Sent as the developer-token header unless a request sets its own. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## googleAnalyticsOAuth2Api

Connects to Google Analytics, read only. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/analytics.readonly` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleApi

Signs in to Google as a service account, with its email address and private key. For Google Sheets, share each spreadsheet with the account's address, or let it act as a Workspace user through domain-wide delegation. For Vertex AI, give the account the Vertex AI User role in the project.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `email` | yes | no | — | The account's address, in the form name@project.iam.gserviceaccount.com: client_email in its JSON key file. |
| `privateKey` | yes | yes | — | The PEM key that starts -----BEGIN PRIVATE KEY-----: private_key in the JSON key file. It may be pasted with its line breaks written as \n, as the file holds it, or as the whole JSON key file. |
| `delegatedEmail` | no | no | — | Optional. A Workspace user's address for the account to act as, through domain-wide delegation. Leave it empty to act as the service account itself. Vertex AI always sees the service account. |
| `region` | no | no | — | Only for Vertex AI: where a node that names no region of its own runs its model, such as us-central1, europe-west4, global, eu or us. Left empty, it is us-central1. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleCalendarOAuth2Api

Connects to Google Calendar. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/calendar` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleDocsOAuth2Api

Connects to Google Docs. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/documents https://www.googleapis.com/auth/drive.file` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleDriveOAuth2Api

Connects to Google Drive. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/drive` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleGeminiApi

A Google AI Studio API key for the Gemini models.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from Google AI Studio (aistudio.google.com), in the form AIza…. |

An empty allowed-domains list means **`generativelanguage.googleapis.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleOAuth2Api

Connects to any Google API under the scopes you list. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | yes | no | — | The Google OAuth scopes to ask for, separated by spaces, such as https://www.googleapis.com/auth/webmasters.readonly. Connect asks Google for exactly these; change them and press Connect again to sign in under the new ones. |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## googlePalmApi

A Google AI Studio API key for Gemini's native REST API (generateContent, embedContent), sent in the x-goog-api-key header.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `host` | yes | no | `https://generativelanguage.googleapis.com` | The API's base URL. Leave it as it is; another host needs Allowed domains set to it. |
| `apiKey` | yes | yes | — | A key from Google AI Studio (aistudio.google.com), in the form AIza…. |

An empty allowed-domains list means **`generativelanguage.googleapis.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleSheetsOAuth2Api

Connects to Google Sheets. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/spreadsheets https://www.googleapis.com/auth/drive.metadata.readonly https://www.googleapis.com/auth/drive.file` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleSheetsTriggerOAuth2Api

Connects the Google Sheets Trigger. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/spreadsheets.readonly https://www.googleapis.com/auth/drive.metadata.readonly` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## googleTasksOAuth2Api

Connects to Google Tasks. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/tasks` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## hmacAuth

Holds the shared secret that verifies HMAC-signed requests arriving at an API endpoint.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `secret` | yes | yes | — | The shared secret the caller signs each request with. |
| `signatureHeader` | yes | no | `X-Signature` | The header carrying the hex digest, bare or prefixed as sha256=… or sha512=…. |
| `algorithm` | yes | no | `sha256` |  |
| `timestampHeader` | no | no | `X-Signature-Timestamp` | The header carrying the time of signing in unix seconds. The signature then covers "<timestamp>.<body>" (with Signed Content set to the request, a first "<timestamp>\n" line), and a request signed outside the tolerance is refused, so a captured request cannot be replayed later. Leave empty for senders that sign the body alone. |
| `tolerance` | no | no | `300` | How far the timestamp may be from this server's clock, 1 to 3600. Defaults to 300. |
| `signedContent` | no | no | `body` | What the signature covers. Body is what webhook senders sign. Method, path, query and body signs "<timestamp>\n<METHOD>\n<path?query>\n<body>" (no timestamp line without a timestamp header), so a signature only opens the one address it was made for. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## httpBasicAuth

Sends an RFC 7617 Authorization header.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `user` | yes | no | — |  |
| `password` | yes | yes | — |  |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## httpBearerAuth

Sends an Authorization: Bearer header.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `token` | yes | yes | — |  |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## httpCustomAuth

Sends several headers and query parameters described by a JSON template, for example {"headers":{"X-Api-Key":"abc"},"qs":{"tenant":"acme"}}.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `json` | yes | yes | — | An object with optional headers and qs objects. Every value is sent as written; the body is not modifiable from here. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## httpHeaderAuth

Sends a fixed header, for example an API key.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | yes | no | — |  |
| `value` | yes | yes | — |  |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## httpQueryAuth

Sends a fixed query parameter, for example ?api_key=….

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | yes | no | — |  |
| `value` | yes | yes | — |  |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## huggingFaceApi

A Hugging Face access token, for the Embeddings Hugging Face Inference and Hugging Face Inference Model nodes.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A token from huggingface.co/settings/tokens, in the form hf_…, allowed to make calls to Inference Providers. |

An empty allowed-domains list means **`huggingface.co`, `router.huggingface.co`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## imap

Reads a mailbox over IMAP.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `user` | yes | no | — |  |
| `password` | yes | yes | — |  |
| `host` | yes | no | — |  |
| `port` | no | no | `993` |  |
| `secure` | no | no | `true` | On (the default) connects with TLS from the start. Off connects in clear and upgrades with STARTTLS when the server offers it. |
| `allowUnauthorizedCerts` | no | no | `false` | Connect even when the server's certificate cannot be verified. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## jwtAuth

Holds the key that verifies incoming JSON Web Tokens, and signs them in the JWT node.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `keyType` | yes | no | `passphrase` |  |
| `secret` | no | yes | — | The shared secret tokens are signed and verified with. Use at least 32 random characters. |
| `publicKey` | no | no | — | PEM-encoded public key (RSA or ECDSA) the token signature is checked against. |
| `privateKey` | no | yes | — | PEM-encoded private key the JWT node signs with. Verifying needs only the public key. |
| `algorithm` | yes | no | `HS256` |  |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## kafka

Connects to a Kafka cluster, or one that speaks its protocol, such as Redpanda.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | What the cluster's logs and quotas call this client. Empty is kilasflow. |
| `brokers` | yes | no | — | host:port of one or more brokers, separated by commas. They name the rest of the cluster, and this server must reach every address they name. |
| `ssl` | no | no | `true` | Connect with TLS and check each broker's certificate and host name. |
| `ca` | no | no | — | PEM certificates to trust instead of the public authorities, for a cluster with certificates of your own. Only read when SSL is on. |
| `cert` | no | no | — | PEM, for a cluster that asks clients for one. Only read when SSL is on. |
| `key` | no | yes | — | PEM, without a passphrase. Only read when SSL is on. |
| `allowUnauthorizedCerts` | no | no | `false` | Connect even when a broker's certificate cannot be verified. Only read when SSL is on. |
| `authentication` | no | no | `false` | Log in with a user and password (SASL). |
| `username` | no | no | — |  |
| `password` | no | yes | — |  |
| `saslMechanism` | no | no | `plain` | Plain sends the password as it is: without SSL, anyone on the way can read it. SCRAM never sends it. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## linkedInOAuth2Api

A LinkedIn OAuth 2.0 access token, sent as a bearer token to LinkedIn's API. It needs the openid, profile and w_member_social scopes to post as yourself, and w_organization_social to post as a page you administer.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | A member access token for your LinkedIn app, for example from the OAuth token tool in LinkedIn's developer portal, granted openid, profile and w_member_social (and w_organization_social to post as an organization). LinkedIn's member tokens last 60 days; paste a new one when it expires. |

An empty allowed-domains list means **`*.linkedin.com`, `*.licdn.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## microsoftExcelOAuth2Api

Connects to the Excel workbooks in a OneDrive or Microsoft 365 account through Microsoft Graph. Register an app in Microsoft Entra ID with this instance's redirect URL and a client secret.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | yes | no | — | The Application (client) ID of your Microsoft Entra app registration. |
| `clientSecret` | yes | yes | — | A client secret's value from the app registration's Certificates & secrets page. |
| `tenantId` | no | no | `common` | common for work and personal accounts, organizations, consumers, or your directory's ID or domain. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `openid offline_access User.Read Files.ReadWrite` |  |
| `account` | no | no | — | Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`graph.microsoft.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## microsoftOutlookOAuth2Api

Connects to an Outlook or Microsoft 365 mailbox through Microsoft Graph. Register an app in Microsoft Entra ID with this instance's redirect URL and a client secret.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | yes | no | — | The Application (client) ID of your Microsoft Entra app registration. |
| `clientSecret` | yes | yes | — | A client secret's value from the app registration's Certificates & secrets page. |
| `tenantId` | no | no | `common` | common for work and personal accounts, organizations, consumers, or your directory's ID or domain. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `openid offline_access User.Read Mail.ReadWrite Mail.Send` |  |
| `useShared` | no | no | — | Read and send the mail of a mailbox shared with the signed-in account instead of its own. Needs the Mail.ReadWrite.Shared and Mail.Send.Shared scopes. |
| `userPrincipalName` | no | no | — | The shared mailbox's address or object ID, when Use shared mailbox is on. |
| `account` | no | no | — | Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`graph.microsoft.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## mistralCloudApi

A Mistral AI API key, for the Embeddings Mistral Cloud node.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from console.mistral.ai, under API Keys. |

An empty allowed-domains list means **`api.mistral.ai`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## mysql

Connects to a MySQL or MariaDB database you own.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `host` | yes | no | — |  |
| `port` | no | no | — | Defaults to 3306. |
| `database` | yes | no | — |  |
| `user` | yes | no | — |  |
| `password` | yes | yes | — |  |
| `tls` | no | no | `true` | true (the default) checks the server's certificate and host name; skip-verify encrypts without checking; preferred encrypts only when the server offers it, without checking; false sends everything in the clear. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## notionApi

A Notion integration's secret, sent as a bearer token with a Notion-Version header.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | The secret of an internal integration (notion.so/my-integrations). Share each page or database the workflow uses with the integration. |

An empty allowed-domains list means **`api.notion.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## oAuth2Api

A generic OAuth2 client for any service: authorization code (with Connect), PKCE, or client credentials. The token is refreshed by the server. Set Allowed hosts to the API it is for: the type has no default scope.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `grantType` | no | no | `authorizationCode` | Authorization Code and PKCE sign a person in with Connect; Client Credentials fetches a token with the client alone. |
| `authUrl` | no | no | — | Where Connect sends the browser to sign in, for example https://example.com/oauth/authorize. |
| `accessTokenUrl` | yes | no | — | The token endpoint, for example https://example.com/oauth/token. The client secret and the refresh token are sent here and nowhere else. |
| `clientId` | yes | no | — |  |
| `clientSecret` | no | yes | — | Required by Authorization Code and Client Credentials; optional for a PKCE public client. |
| `scope` | no | no | — | Space-separated scopes to ask for. Leave empty for the provider's default. |
| `authQueryParameters` | no | no | — | Extra parameters added to the authorization URL, written as a query string, for example access_type=offline&prompt=consent. They cannot replace client_id, redirect_uri, response_type, scope, state or the PKCE challenge. |
| `authentication` | no | no | `header` | How the client ID and secret reach the token endpoint: as a Basic Authorization header, or as form fields in the body. |
| `access_token` | no | yes | — | Filled by Connect or fetched by the server. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written with the token. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## openAiApi

An OpenAI API key, or the key and address of an OpenAI-compatible endpoint.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from platform.openai.com, in the form sk-…, or the key an OpenAI-compatible endpoint expects. |
| `url` | no | no | `https://api.openai.com/v1` | Leave it empty for OpenAI. Set it to reach an OpenAI-compatible endpoint, such as a gateway or a local Ollama at http://localhost:11434/v1. |

An empty allowed-domains list means **the host of `url`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## openRouterApi

An OpenRouter API key.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from openrouter.ai, in the form sk-or-… |

An empty allowed-domains list means **`openrouter.ai`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## openWeatherMapApi

An OpenWeatherMap API key, for the OpenWeatherMap node's current weather and forecast calls.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | The key listed under API keys in your openweathermap.org account. A new key can take a while to start working. |

An empty allowed-domains list means **`api.openweathermap.org`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## pineconeApi

A Pinecone API key, for the Pinecone Vector Store. It reaches the control plane and the project's index hosts, all under pinecone.io.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | A key from the Pinecone console (app.pinecone.io), under API Keys. It reaches every index in its project. |

An empty allowed-domains list means **`api.pinecone.io`, `*.pinecone.io`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## postgres

Connects to a PostgreSQL database you own.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `host` | yes | no | — |  |
| `port` | no | no | — | Defaults to 5432. |
| `database` | yes | no | — |  |
| `user` | yes | no | — |  |
| `password` | yes | yes | — |  |
| `sslMode` | no | no | `verify-full` | verify-full (the default) checks the server's certificate and host name; verify-ca checks the certificate only; require encrypts without checking either; disable sends everything in the clear. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## qdrantApi

A Qdrant instance, for the Qdrant vector store: its URL and, when the instance has one, its API key.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | no | yes | — | The instance's API key. Leave it empty for a Qdrant that runs without one. |
| `qdrantUrl` | yes | no | — | Where the instance's REST API is, for example https://xyz.eu-central-1-0.aws.cloud.qdrant.io:6333 or http://localhost:6333. |

An empty allowed-domains list means **the host of `qdrantUrl`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## rabbitmq

Connects to a RabbitMQ server over AMQP 0-9-1.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `hostname` | yes | no | — | The host name alone, such as rabbit.example.com. |
| `port` | no | no | — | Leave it empty for the usual one: 5672, or 5671 with SSL. |
| `username` | yes | no | — |  |
| `password` | yes | yes | — |  |
| `vhost` | no | no | `/` | The virtual host. A hosted RabbitMQ often names it after the user. |
| `ssl` | no | no | `false` | Connect with TLS and check the server's certificate and host name. |
| `ca` | no | no | — | PEM certificates to trust instead of the public authorities, for a server with a certificate of your own. Only read when SSL is on. |
| `disableTlsVerification` | no | no | `false` | Connect even when the server's certificate cannot be verified. Only read when SSL is on. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## redditOAuth2Api

Connects to a Reddit account. Create a "web app" at reddit.com/prefs/apps with this instance's redirect URL, then enter its client ID (under the app's name) and secret and press Connect.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | yes | no | — | The ID shown under your Reddit app's name. |
| `clientSecret` | yes | yes | — | Your Reddit app's secret. Only a "web app" has one; an installed or script app cannot connect here. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `identity edit history mysubreddits read submit` | Reddit scopes to ask for, separated by spaces. Change them and press Connect again to sign in under the new ones. |
| `account` | no | no | — | The signed-in Reddit user. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`oauth.reddit.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## redis

Connects to a Redis server you own.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `password` | no | yes | — | Leave user and password empty for a server that does not authenticate. |
| `user` | no | no | — | The ACL user. Leave it empty to log in with the password alone. |
| `host` | yes | no | — |  |
| `port` | no | no | `6379` |  |
| `database` | no | no | `0` |  |
| `ssl` | no | no | `false` | Connect with TLS and check the server's certificate and host name. |
| `disableTlsVerification` | no | no | `false` | Connect even when the server's certificate cannot be verified. Only read when SSL is on. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## serpApi

A SerpAPI key, for the SerpAPI tool's Google searches.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | The private key from serpapi.com/manage-api-key. |

An empty allowed-domains list means **`serpapi.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## slackApi

A Slack app's bot token, and the signing secret the Slack Trigger verifies requests with.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | The Bot User OAuth Token from your Slack app's OAuth & Permissions page, in the form xoxb-…, or its User OAuth Token (xoxp-…). Message search takes only a user token. |
| `signatureSecret` | no | yes | — | The Signing Secret from your Slack app's Basic Information page. The Slack Trigger refuses every request without it; the Slack node does not use it. |

An empty allowed-domains list means **`slack.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## slackOAuth2Api

Connects a Slack app to a workspace. Create an app at api.slack.com/apps, add this instance's redirect URL under OAuth & Permissions (Slack requires https), then enter its client ID and secret and press Connect.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | yes | no | — | From your Slack app's Basic Information page. |
| `clientSecret` | yes | yes | — | From your Slack app's Basic Information page. |
| `scope` | no | no | `chat:write chat:write.customize channels:read channels:history groups:read groups:history im:history mpim:history users:read users.profile:read` | Bot token scopes to ask for, separated by spaces or commas. The Slack node acts as the app's bot with them. |
| `userScope` | no | no | `search:read` | User token scopes to ask for besides, separated by spaces or commas. Message search needs search:read, which Slack grants only to a user token. Leave it empty to connect the bot alone. |
| `signatureSecret` | no | yes | — | From your Slack app's Basic Information page. The Slack node does not use it. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — | Filled by Connect when the app has token rotation on. |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect when the app has token rotation on. |
| `user_access_token` | no | yes | — | Filled by Connect when user scopes were granted. |
| `user_refresh_token` | no | yes | — |  |
| `user_expiry` | no | no | — |  |
| `account` | no | no | — | The workspace and bot Connect signed in as. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`slack.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## smtp

Sends email through an SMTP server.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `user` | no | no | — |  |
| `password` | no | yes | — | Leave user and password empty for an internal relay that does not authenticate. |
| `host` | yes | no | — |  |
| `port` | no | no | `465` | Defaults to 465, the implicit-TLS port. |
| `secure` | no | no | `true` | On (the default) connects with TLS from the start, usually port 465. Off connects in clear and upgrades with STARTTLS when the server offers it, usually port 587. |
| `disableStartTls` | no | no | `false` | Leave the connection unencrypted when the credential's SSL/TLS is off. Only for a relay you know is reachable in the clear. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## sqlite

Opens a SQLite file in this workspace's own directory on the server. The file is created on first use if it does not exist.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `path` | yes | no | — | Path inside this workspace's SQLite directory, for example orders.db or reports/q1.db. Absolute paths and .. are refused. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## supabaseApi

A Supabase project's address and its service role or secret key, for the Supabase node, the Supabase Vector Store and an HTTP Request.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `host` | yes | no | — | The project URL from the API settings, for example https://abcdefghijklm.supabase.co, or your self-hosted Supabase's address. Use https://: the key is never sent over http://, except to a Supabase on this machine (localhost or a loopback address). |
| `serviceRole` | yes | yes | — | The legacy service_role key or a secret key (sb_secret_…). It bypasses row-level security, so it is only ever sent to the host above. |

An empty allowed-domains list means **the host of `host`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## telegramApi

A Telegram bot token from BotFather.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | The token BotFather gave you, in the form 123456:ABC-DEF… |
| `baseUrl` | no | no | `https://api.telegram.org` | Where the Bot API lives. Leave it empty unless you run Telegram's own local Bot API server. |

An empty allowed-domains list means **the host of `baseUrl`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## todoistApi

A Todoist API token, sent as a bearer token to Todoist's API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `apiKey` | yes | yes | — | The token under Settings, Integrations, Developer in Todoist. |

An empty allowed-domains list means **`api.todoist.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## virusTotalApi

A VirusTotal API key, sent in the x-apikey header to the v3 API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | The key on your VirusTotal profile, under API key. |

An empty allowed-domains list means **`www.virustotal.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## wahaApi

A self-hosted WAHA instance: its base URL and its API key.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `baseUrl` | yes | no | — | Where the WAHA instance is, for example https://waha.example.com. |
| `apiKey` | yes | yes | — |  |

An empty allowed-domains list means **the host of `baseUrl`** for this type — the address its owner set.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## whatsAppApi

A Meta access token for the WhatsApp Business Cloud API, and the business account it belongs to.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `accessToken` | yes | yes | — | A system-user or app access token with the whatsapp_business_messaging permission. |
| `businessAccountId` | yes | no | — | The WhatsApp Business Account ID from the app's WhatsApp, API Setup page. |

An empty allowed-domains list means **`graph.facebook.com`, `lookaside.fbsbx.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## whatsAppTriggerApi

What the WhatsApp Trigger checks Meta's requests with: the app secret that signs every delivery, and the verify token of the callback handshake.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | The Meta app's ID. Kept for reference; nothing is sent with it. |
| `clientSecret` | yes | yes | — | The App Secret from the Meta app's Basic settings. Meta signs every delivery with it. |
| `verifyToken` | yes | yes | — | A value you choose and type into the Verify token box when you set the callback URL in the Meta app's WhatsApp configuration. |

An empty allowed-domains list means **any host** for this type: scope it before giving it to a caller who can choose where a request goes.

This type answers `untestable` on the test endpoints — there is no probe that proves it.

## wooCommerceApi

A WooCommerce store's address and REST API key, sent as basic auth over https to the store's REST API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `url` | yes | no | — | The address WordPress and WooCommerce are installed at, such as https://shop.example.com. The key is sent only to this host, and only over https:// (http:// only to a store on this machine). |
| `consumerKey` | yes | yes | — | From WooCommerce, Settings, Advanced, REST API, in the form ck_…. |
| `consumerSecret` | yes | yes | — | The secret shown once beside the consumer key, in the form cs_…. |

An empty allowed-domains list means **the host of `url`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## wordpressApi

A WordPress site's address and an application password, sent as HTTP basic auth to the site's REST API.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `url` | yes | no | — | The address WordPress is installed at, such as https://example.com or https://example.com/blog. The REST API is read under it, at /wp-json/wp/v2. Use https://: the WordPress node refuses http://, which would send the application password unencrypted, except for a site on this machine (localhost). |
| `username` | yes | no | — | The WordPress user the application password belongs to. |
| `password` | yes | yes | — | An application password from that user's profile page (Users, Profile, Application Passwords), not the password used to log in. |

An empty allowed-domains list means **the host of `url`** for this type — the address its owner set.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## youTubeOAuth2Api

Connects to YouTube. Client ID and secret can be from your Google Cloud project or the platform app.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `clientId` | no | no | — | From your Google Cloud OAuth client. Leave empty to use the platform client (KILASFLOW_GOOGLE_CLIENT_ID). |
| `clientSecret` | no | yes | — | From your Google Cloud OAuth client. Leave empty to use the platform client. |
| `access_token` | no | yes | — | Filled by Connect. Do not paste tokens. |
| `refresh_token` | no | yes | — |  |
| `expiry` | no | no | — | RFC3339 timestamp written by Connect. |
| `scope` | no | no | `https://www.googleapis.com/auth/youtube` |  |
| `account` | no | no | — | Email address of the signed-in Google account. Written by Connect; a value sent by a client is ignored. |

An empty allowed-domains list means **`googleapis.com`, `*.googleapis.com`, `accounts.google.com`, `www.google.com`, `googleusercontent.com`, `*.googleusercontent.com`** for this type.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

## zendeskApi

A Zendesk agent's email and an API token, sent as basic auth to the account's own subdomain.

| Field | Required | Secret | Default | Description |
| --- | --- | --- | --- | --- |
| `subdomain` | yes | no | — | The first part of your Zendesk address: acme for https://acme.zendesk.com. Letters, digits and hyphens only; anything else leaves the credential with no host it may be sent to. |
| `email` | yes | no | — | The email of the Zendesk user the token acts as. |
| `apiToken` | yes | yes | — | A token from Admin Center, Apps and integrations, Zendesk API. |

An empty allowed-domains list means **`{subdomain}.zendesk.com`** for this type, with the credential's own `subdomain` in place of `{subdomain}`.

The test endpoints can probe this type: `POST /api/v1/credential-types/{type}/test` before it is saved, `POST /api/v1/credentials/{id}/test` after.

