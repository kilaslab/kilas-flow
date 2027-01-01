---
title: Contributing to these docs
description: Build this site, change a page and pass the checks.
---

This site is in the `docs/` directory, built with [Astro Starlight](https://starlight.astro.build).
To change the product itself, read
[`CONTRIBUTING.md`](https://github.com/kilaslab/kilas-flow/blob/main/CONTRIBUTING.md).

## Change a page

Install the packages once with `pnpm install` in `docs/`. The snippet check also needs it in
`sdk/`. Node and pnpm have the versions in `devbox.json`.

```sh
make docs        # dev server with hot reload
make docs-build  # production build, including link validation
make docs-snippets-check  # type-check the SDK snippets, compare quoted code with its source
```

CI runs the last two on every change.

## Write documentation

- **Describe what exists on `main`.** Check it in the code. Leave plans out, or say that they
  are not built yet.
- Start with what the reader can do, then the shortest example that works, then options and limits.
  Then stop.
- Say each fact once, on the page where people look for it, and link to it.
- Keep every setting, default, limit, error and security warning. Cut reasons, history and
  internals.
- Write short, plain sentences to "you", without dashes.
- Use a table for three or more things that are alike, and at most two callouts on a page.
- Write headings of two to five words. If you change one, change the links to it.

## Add a picture

Where a step happens on the screen, show the screen. A script takes each picture from the real
editor with sample data, once in light and once in dark, so nobody has to edit one by hand:

1. Write a test in `e2e/docs-pictures/` that opens the screen and calls `shoot(page, 'name', …)`.
   `marks` draws the blue frames and their numbers.
2. Run `make docs-pictures ONLY="the test's name"`, or start the **Docs pictures** workflow on
   GitHub and download its pictures. They belong in `docs/src/assets/guides/`.
3. Name the light one in the page. The dark one comes along by itself:

   ```md
   ![The Credentials page: 1, Credentials in the menu. 2, New credential](../../../assets/guides/credentials-light.webp)
   ```

Say in the brackets what the picture shows, then what each number points at. The numbers stand below
the picture on the page, and the rest is read to people who can't see it. The step has to work
without the picture.

When you change a screen, run its test again and commit the new pictures. For a node's own page, the
picture is called `node-` and the name of the page, and `make generate-node-catalogue` puts it there.

## Generated text

Don't edit these by hand. CI fails when one no longer matches the code:

| Text | Command |
| --- | --- |
| Counts and tables between `<!-- generated:... -->` markers | `make generate-docs-facts` |
| [Settings](/operate/configuration-reference/) | `make generate-config-reference` |
| [SDK](/reference/sdk/) | `make generate-sdk-reference` |
| [All nodes](/reference/node-catalogue/) and [credential types](/reference/credential-types/) | `make generate-node-catalogue` |
| [HTTP API](/reference/api/) | `make generate-api-reference` |

Never type a count of nodes, credential types or API operations. Use a marker, or leave the number
out.

## Add or move a page

Add a new page to the sidebar in `docs/astro.config.mjs`, or the build fails and names it. Only the
API operations in `reference/api/` are listed by themselves.

A page keeps its address when it moves to another group in the sidebar. If you have to rename the
file, add a redirect in `astro.config.mjs`.

## Versions

The site describes the current `main`, not a release. So never write that a version is or isn't
published. Link to the [tags page](https://github.com/kilaslab/kilas-flow/tags), and use a version
that exists in examples.

## Colours

`docs/src/styles/kilasflow.css` has a copy of the colours in `web/src/app.css`. If you change one,
change the other.

## Publishing

CI publishes `main` to `https://kilaslab.github.io/kilas-flow/`. In a fork, turn on GitHub Pages
with GitHub Actions as its source, and set the Actions variable `DOCS_PUBLISH` to `true`.
