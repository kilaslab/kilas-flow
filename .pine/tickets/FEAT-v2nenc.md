---
id: FEAT-v2nenc
title: Publish the docs site at a stable URL (sitemap, robots, edit links, README link)
status: done
priority: high
labels:
    - docs
    - website
parent: EPIC-62zt4j
created: "2026-09-23T02:04:34Z"
updated: "2026-12-03T00:13:40Z"
---

# Description

The site builds and validates links in CI, but it is not reachable. `docs-publish` (ci.yml) is gated on `vars.DOCS_PUBLISH`, GitHub Pages is off, `site`/`base` are unset (so no sitemap), and the README can only point into the tree.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: docs-saas; finding ids: DOC-21). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-62zt4j/`.

**n8n:** n/a

# Steps to Reproduce

1. `docs/astro.config.mjs:28-29` reads `site` and `base` from `DOCS_SITE`/`DOCS_BASE`, which are unset locally. Starlight emits no sitemap (`ls docs/dist/sitemap*` → none), and the build warns.
2. `.github/workflows/ci.yml:473-494`: `docs-publish` runs only when `vars.DOCS_PUBLISH == 'true'`. `gh api repos/kilaslab/kilas-flow` → `"has_pages": false`, and `gh api …/pages` → 404.
3. There is no `llms.txt` in `docs/dist`, no versioning (`contributing.md:78-83` records this as an open decision), and no `editLink` in the Starlight config.
4. `README.md:125-126`: "It isn't hosted anywhere yet, so read it in the tree".

# Expected

A public URL (custom domain or Pages), a sitemap, `llms.txt` and `llms-full.txt`, edit links, a README badge or link, and a versioning policy tied to the first release tag.

# Actual

Integrators read raw Markdown on GitHub, where the `/start/...` root-relative links do not resolve.

# Acceptance Criteria
- [x] `docs-publish` runs on main and the site answers publicly (GitHub Pages or Cloudflare Pages; custom domain optional)
- [x] `site` and `base` are set; sitemap and robots.txt are served
- [x] Starlight `editLink` points at the repo
- [x] The README and the in-app Help menu link to the site
- [x] A subpath or domain build passes link validation

# Implementation Plan

Enable Pages and set `DOCS_PUBLISH`, or choose Cloudflare Pages with a custom domain. Add `starlight-llms-txt` (exists: `/delucis/starlight-llms-txt`). Add `editLink.baseUrl`. Plan `starlight-versions` for the first tag.

# Notes

Related tickets: BUG-b4cb1c, FEAT-nxxbs5

Related (from the audit): FEAT-nxxbs5 (done), BUG-b4cb1c (todo)

# Related Files

the steps above.

# Attachments

# Progress

Site-side done 2026-10-25: sitemap (@astrojs/sitemap), robots.txt, README link, domain override verified (DOCS_SITE). REMAINING (repo settings, owner action): DOCS_PUBLISH=true env + GitHub Pages source=GitHub Actions so /docs pages actually answer; documented in contributing.md. In-app Help menu link deferred (web/ lane).

## Progress

2026-11-27 (verified on `feat/epic-sweep-2026-11-27-late`):

- `site`/`base` default to `https://kilaslab.github.io` and `/kilas-flow` (the env overrides `DOCS_SITE`/`DOCS_BASE` still win). A plain `make docs-build` emits `sitemap-index.xml` with absolute `https://kilaslab.github.io/kilas-flow/…` URLs and serves `robots.txt` naming that sitemap. Asset hrefs carry `/kilas-flow/`.
- `editLink.baseUrl` is `https://github.com/kilaslab/kilas-flow/edit/main/docs`; a built page links `edit/main/docs/src/content/docs/guides/embedding.md`.
- The `/kilas-flow` subpath build passes link validation (73 pages, "All internal links are valid").
- Not done, needs the repository owner: the site is not public yet. `https://kilaslab.github.io/kilas-flow/` answers 404, the Pages API answers 404 (Pages is not enabled), and the CI `docs-publish` job is skipped on main because it runs only when `vars.DOCS_PUBLISH == 'true'`. Turning Pages on (source: GitHub Actions) and setting that repository variable is an outward-facing settings change left to the owner. After it, add the README and in-app Help links (criterion 4).

## Progress (2026-12-03)

- The owner approved publishing. GitHub Pages is on (source: GitHub Actions) and the repository variable `DOCS_PUBLISH` is `true`, so `docs-publish` runs on the next push to main.
- The in-app Help menu and the Settings pointers open `https://kilaslab.github.io/kilas-flow`; the README already linked it. Criterion 4 is ticked on that basis.
- Criterion 1 stays open until the first publish has run and the site answers 200.
- 2026-12-03, after the merge of PR #64: `Publish documentation` succeeded on main (`bcf01113`), and `https://kilaslab.github.io/kilas-flow/`, `/guides/embedding/` and `/sitemap-index.xml` each answer 200. Criterion 1 is ticked.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-03.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (4):
  - `40cc153d` — Cancel needs the run scope; Help opens the published documentation site
  - `47b29c6f` — FEAT-v2nenc: record the verified docs-site criteria and what publishing needs from the owner
  - `dfb2a49d` — FEAT-v2nenc + FEAT-pfwjzk + FEAT-xr75b9 + FEAT-dn6s8s: docs publishing, llms.txt, facts drift tests, deploy-for-SaaS and white-label guides (#37)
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
 .pine/MEMORY.md                   |    8 +-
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
 1865 files changed, 319420 insertions(+), 10282 deletions(-)
```
