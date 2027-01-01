---
title: Branding and languages
description: "Give the embedded editor your name, logo, colours and language."
---

Send `branding` when you [mint a session](/guides/embed-sessions/). The editor, the run
history and the data table then show your name and colours:

```js
const session = await client.createEmbedSession({
  workflowId,
  scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
  origin: 'https://app.example.com',
  branding: {
    name: 'Acme Flows',
    logoUrl: 'https://app.example.com/logo.svg',
    accent: '#0ea5e9',
    theme: 'light',
    fontFamily: 'system',
    radius: 8
  }
});
```

![The editor in Birch Books’ page, with that customer’s name, its green, a dark theme and Indonesian](../../../assets/home/embed-birch.webp)

Each field is optional. Send your page the whole answer to the mint, because the editor
reads the branding from it.

| Field | What it takes |
| --- | --- |
| `name` | Up to 60 letters, digits, spaces and `.,'&()-_`. |
| `logoUrl` | An `https` address of a picture. |
| `accent` | A colour: hex, `oklch()`, `rgb()` or a colour name. Buttons, links and the selection use it, and the text on it stays readable. |
| `theme` | `light`, `dark`, or `system` to follow the user's computer. Without it the editor is dark, unless the user picked a theme in the KilasFlow dashboard. |
| `fontFamily` | `default`, `system` or `serif`. |
| `radius` | Rounded corners, 0 to 16 pixels. |
| `hideRun`, `hideSave` | `true` hides the buttons. `hideRun` hides the Chat panel too. |

A value that does not fit answers `422`. `name` and `logoUrl` appear in a bar at the top.
Leave both out and there is no bar, which looks better in a page that has your own header.

You cannot send CSS, HTML or a font of your own, change the spacing or add buttons. The
error and success colours stay as they are.

:::caution[A hidden button is not a permission]
The [scopes](/guides/embed-sessions/#scopes) of the session decide what a user can do. A
session without `workflow:run` cannot run anything, and its editor has no run button either.
:::

With `hideRun` set, `editor.run()` from your page starts nothing and answers
`{ ok: false, code: 'unavailable' }`. Start the run from your server with
[`runWorkflow`](/reference/sdk/#runworkflow). `editor.save()` works with `hideSave`.

## One brand for the whole server

If all your customers see one brand, the operator can set it once with
`KILASFLOW_BRANDING_NAME` and `KILASFLOW_BRANDING_LOGO`. A session's own values win, field by
field. If you have several brands, leave both empty, because a session cannot blank them.

KilasFlow does not store a brand for each customer, so your backend picks the right one when
it mints. The dashboard always keeps KilasFlow's own name and logo.

## Languages

The editor speaks English (`en`) and Indonesian (`id`). Choose one when you mount it:

```js
import { mountWorkflowEditor } from '@kilaslab/flow-sdk/browser';

const editor = mountWorkflowEditor({ container, baseUrl, session, locale: 'id' });
```

This wins over a language the user picked before. A language the editor does not have is
ignored.

Node names stay English in every language, and the search finds a node by its translated
name too. The common built-in nodes have translated descriptions and settings. A node pack
has the language it was written in.

### Adding a locale

A language is part of the build, so you need the [source](/start/install/#building-from-source):

1. Add its tag to `locales` in `web/project.inlang/settings.json`.
2. Translate every file of `web/messages/en/` into `web/messages/<tag>/`.
3. For the built-in nodes, add `web/src/lib/i18n/node-copy/<tag>.json` and name it in
   `web/src/lib/i18n/node-copy.ts`. Without it they stay English.
4. Run `pnpm i18n:compile` in `web/`, then build the server with `make build-all`.
