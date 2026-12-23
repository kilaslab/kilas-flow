---
title: Contributing to these docs
description: How the site is built, the rule every page follows, and the decisions deliberately left open.
---

This site is an [Astro Starlight](https://starlight.astro.build) project in
`docs/`. It is a sibling of the editor in `web/`, not a part of it: `web/`'s
output is compiled into the Go binary, and documentation has no business being
there — it would put every wording change into the binary and into whatever the
release artefact costs to ship.

## Working on it

```sh
make docs        # dev server with hot reload
make docs-build  # production build, including link validation
make docs-snippets-check  # type-check the SDK snippets, compare quoted code with its source
```

Both need the dependencies installed once, with `pnpm install` in `docs/`. Node
and pnpm come from `devbox.json` and `web/package.json`'s `packageManager`
field, which are the same versions the rest of the repository uses; there is no
second toolchain here.

CI runs the last two on every change, so a broken build, a broken internal link
or a snippet that no longer compiles fails the run rather than reaching a reader.

## The rule every page follows

**Describe the system that exists.** If a feature is planned, either leave it
out or mark it plainly as not yet available. A page that oversells is worse than
a missing page, because a missing page sends the reader to the source and an
overselling page sends them into a debugging session.

This is not an abstract principle here. The repository has already had to spend
a change on making its README describe the system that exists rather than the
one that was planned. Where a feature is planned but not built, a page says so
in one plain sentence.

Do not type a number the product can contradict. Counts of node types,
credential types and API operations are written between
`<!-- generated:... -->` markers by `make generate-docs-facts`, and
`make generate-docs-facts-check` fails CI when one is stale. If a page needs a
count that has no marker, leave the number out or add a fact to
`scripts/docs-facts`.

Verify before you write. The source is close by and the doc comments on the Go
packages are usually the answer.

## How the navigation works

The sidebar is written out by hand in `astro.config.mjs`, in groups that follow
what a reader is trying to do rather than where a file happens to live:
**Get started** and **Build workflows** first, then the integrator groups
(**Embed in your product**, **Use it from your backend**, **Add your own
nodes**), then **How it works**, **Run it in production**, **Performance**,
**Reference** and **This project**.

Pages keep their URLs when the sidebar regroups them. `operate/tenants` sits
under Embed in your product and `operate/acceptance-capstone` under This project, and both
still answer at the address they always had. Move a file only when you have to.
If you do, add a redirect in `astro.config.mjs` so an old link keeps working.

The HTTP API operations under Reference are the one list built from a directory
(`reference/api/`), because those pages are generated. For every other page,
**add it to the sidebar when you
create it.** The build fails with the list of pages that are in no group, so a
forgotten page is caught before a reader misses it.

The structure was settled before most of the prose so that new pages slot into
it rather than rearranging it. If you find yourself wanting to restructure, that
is worth doing, but do it as its own change, not folded into a page you happened
to be writing.

## Theme

The site follows the reader's system until they press the button in the header,
and then keeps what they chose. `src/components/ThemeProvider.astro` sets the
theme before the page paints, and `ThemeSelect.astro` is the button, in place of
Starlight's three-way picker.

The palette in `src/styles/kilasflow.css` is copied from `web/src/app.css`, not
imported from it. Importing would couple this site's build to the SPA's Tailwind
setup, so a design change in the product could break the documentation build.
The two can therefore drift — if you change a colour in one, change it in the
other.

## Versioning policy

**This site documents one version: the current state of `main`.** A page
therefore describes what a build from `main` does, and a feature that is planned but not shipped is marked plainly rather than
described as working — the rule above.

Two views, through
[Starlight Versions](https://starlight.astro.build/guides/versioning/), are the
plan and are not built: the newest tag as the default view, and `main` as the
"next" view. A release is
made by tagging; docs for that release are the `main` tree at the tag, so
there is no docs freeze and no release branch to backport into. Fixes to a
released version's docs are cherry-picked to the versioned copy and land on
`main` in the same change.

Until then a page never says that a version is or is not published, because that
turns false on the day of a release. It names the
[tags page](https://github.com/kilaslab/kilas-flow/tags) or an `npm view`
command, and its example version is one that already exists. The mechanism (the
`starlight-versions` plugin and a `src/content/docs/v<n>/` tree) is known and
small; adopting it is a single change, not a migration.

## Where the site is published

The site's address is
`https://kilaslab.github.io/kilas-flow/` — a project GitHub Pages site. The
build is wired for it: `site` and `base` default to that address in
`astro.config.mjs` (the environment can still override both, and CI does), so
a local build emits the sitemap and asset URLs exactly as the deployment
serves them, and `public/robots.txt` points crawlers at the sitemap. Turning
the deployment on is not a commit: it needs GitHub Pages enabled for the
repository with its source set to GitHub Actions, and `DOCS_PUBLISH = true`
in the repository's Actions variables — a one-time settings change nobody can
make from a pull request. A fork that has not made it builds the site in CI and
publishes nothing.
