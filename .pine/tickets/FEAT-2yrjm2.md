---
id: FEAT-2yrjm2
title: 'Embed theming follows the host: neutral tokens, live theme change, host font'
status: todo
priority: high
labels:
    - embedding
    - mitrachat
    - dogfood
deps:
    - FEAT-6m295t
parent: EPIC-vyjv20
phase: p1
created: "2026-12-07T05:20:31Z"
updated: "2026-12-07T07:57:32Z"
---

# Decision (owner, 2026-12-07)

The embedded editor follows the theme colours of the host. For MitraChat: the editor uses the MitraChat palette in light and in dark, so the frame does not look like a second product. This replaces "target light" in EPIC-g2xm4b.

# What a host can set today (read in code on 2026-12-07)

`branding` on the embed session (`sdk/src/server.ts`): `theme` (`light`, `dark`, `system`), `accent` (one colour; the accent steps are derived from it), `fontFamily` (`default`, `system`, `serif` only), `radius` (0 to 16).

# Gaps against the decision

1. Neutral colours are fixed. A host cannot set the page background, the surface, the border or the text colour, so a MitraChat page (cool grey ground, teal primary) frames an editor with the KilasFlow neutrals.
2. `theme: 'system'` follows the operating system of the viewer. MitraChat has its own Light, Dark and System switch, so the host must send the resolved value.
3. A theme change in the host while the editor is open: branding is signed into the session token. It is not verified that `setSession` with a new branding applies the theme without a reload.
4. The host font cannot be used (`fontFamily` has three fixed values, and no font is loaded from elsewhere).
5. The light palette has known contrast gaps (FEAT-6m295t).

# Acceptance Criteria

- [x] Verify item 3 on a running server and write the result here. (Done on 2026-12-07, see the last section.)
- [ ] A host can supply a small, validated set of neutral tokens for light and for dark (background, surface, border, text, muted text). Each value is sanitised like `accent`, and a pair that fails 4.5:1 text contrast is refused at mint with a clear message.
- [ ] A host can change the theme of an open editor with no reload and no lost edits, with an SDK method on the editor handle (`setBranding` or `setTheme`). Today only a hand-made `kilasflow:embed-session` message does it.
- [ ] Branding in the handshake message is not bound to the session token: the page can send other branding with the same token. Record whether each branding field is safe for the page to set (`name`, `logoUrl`, `hideRun`, `hideSave` included), and bind the ones that are not.
- [ ] A decision on the host font is recorded (permit a named font that the host origin serves, or keep the three values).
- [ ] The white-label guide documents the tokens, with MitraChat values as the worked example.
- [ ] A screenshot test covers a host palette in light and in dark.

# Related Files
- sdk/src/server.ts
- sdk/src/browser.ts
- web/src/lib/embed/brand-root.ts
- web/src/routes/embed/[id]/+page.svelte
- docs/src/content/docs/guides/white-label.md

# Verified on a running server (2026-12-07, dogfood, EPIC-vyjv20)

- `branding.theme: 'light'` with `accent: '#0f766e'` and `radius: 8` applies in the embed.
- Item 3: a second `kilasflow:embed-session` message with the same token and `theme: 'dark'` changed the open editor with no reload. The SDK has no method for this (`setSession` needs a new session), so a `setTheme` or `setBranding` method on the editor handle is the remaining work for the live change.
- The neutral colours stayed the KilasFlow neutrals in both themes (item 1 holds).

# Priority note (PO, 2026-12-07)

Moved to EPIC-vyjv20, phase p1: the owner decided that the embed follows the MitraChat theme colours, and the pilot users see the frame inside MitraChat. FEAT-6m295t was raised to high for the same reason. The MitraChat-side ticket is `FEAT-rj6218` in the MitraChat repository.
