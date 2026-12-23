# Brand marks — provenance

The service logos the editor draws for brand nodes (Supabase, Gmail, Google
Sheets, Postgres, Gemini, ...) live in
`web/src/lib/workflow-editor/brand-marks.generated.ts`. That file holds SVG path
data and a few small SVG documents copied from the two packages below; nothing
else in the repository comes from them, and neither package is a dependency of
the app.

## Upstream

| | simple-icons | @lobehub/icons-static-svg |
| --- | --- | --- |
| Repository | <https://github.com/simple-icons/simple-icons> | <https://github.com/lobehub/lobe-icons> |
| Version | `16.41.0` | `1.107.0` |
| npm integrity | `sha512-29nOUWjDlGmcPn2IOPbYRsvDDPnQgtI3WHv2Fm/BD4eVe8rtdf+h07v4rAEco0B/jx9H3vsFjPbKZzrbzs/xbQ==` | `sha512-eCcev8PGmtOMm67S/bzLHM/XH9XOMbdv5PW8h2gfpT7O81DbD+dz+91+I5P9YPS1HdLXViXFsHZH/jUBBvJNcA==` |
| Tarball SHA-256 | `1c3449241d3069e6cdb778f64477ac7e4ebc5fff3e315a46b06d5386eceb42c1` | `c3f6dd8001621c8e576f2b718cb0a2cea5ea988118b17b80d6a9fc95ee4ab225` |
| Licence | CC0-1.0 (package and every icon used; none of them carries an icon-specific licence in the package's data) | MIT |
| Retrieved | 2026-12-16 | 2026-12-16 |

Both licence texts are in `LICENSE` in this directory: simple-icons' `LICENSE.md`
verbatim, then the MIT text with Lobe Icons' copyright line (the npm package
ships no licence file; its `package.json` declares MIT and its README reads
"Copyright © 2023 LobeHub").

## Files

| Vendored path | Upstream path | SHA-256 |
| --- | --- | --- |
| `LICENSE` | `simple-icons LICENSE.md, then lobe-icons MIT text` | `ff7d218d2d766a0d9dab0d97867c8268605ea30836eb0e92b210b766b6581851` |

## What was copied

- From simple-icons, the single path of each of 25 icons, with the brand colour
  the package records for it: supabase, googlesheets, gmail, googlecalendar,
  googledocs, googledrive, telegram, discord, whatsapp, github, airtable,
  notion, wordpress, youtube, facebook, redis, postgresql, mysql, sqlite,
  qdrant, wikipedia, modelcontextprotocol, openrouter, reddit, rabbitmq.
- From Lobe Icons, the single path of `openai.svg`, and the whole of
  `gemini-color.svg`, `claude-color.svg`, `mistral-color.svg`,
  `huggingface-color.svg`, `cohere-color.svg` and `azure-color.svg`, with the
  `width`/`height="1em"`, inline `style` and `<title>` removed and a 24×24 size
  added. Nothing else in those documents was changed.

`web/scripts/gen-brand-marks.mjs` produces the generated file from unpacked
copies of the two tarballs and refuses an icon with more than one path or a
colour document with script, event handlers or external references. The output
at this version has SHA-256
`cf83a5268e4ea983cb9893a23c9d29ce897dc1b97e990c66031164ddca2245c2`.

## Trademarks

The marks are trademarks of their owners. They are used only to show which
service a node connects to, which is the use both upstream projects intend;
using them does not imply endorsement. Services whose logos neither package
offers under a licence this project can ship (Slack, LinkedIn, Microsoft
Outlook, Pinecone, OpenWeatherMap, SerpAPI) keep their generic glyph.
