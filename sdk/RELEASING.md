# Releasing `@kilaslab/flow-sdk`, `@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte`

This file is for whoever cuts the release. It covers the host SDK and the two
component wrappers (`sdk-react/`, `sdk-vue/`), which publish the same way from
their own tags; section 7 is what differs for the wrappers. It is **not**
shipped in the package —
`sdk/package.json`'s `files` is an allowlist (`dist`, `README.md`,
`CHANGELOG.md`, `LICENSE`), so the tarball carries none of it.

## 1. What a release is

Pushing a tag is the only way anything is published.

| Tag | What it publishes |
| --- | --- |
| `sdk-vX.Y.Z` | this package, from the `sdk` job of `.github/workflows/release.yml` |
| `flow-react-vX.Y.Z` | `@kilaslab/flow-react` (`sdk-react/`), from the `flow-react` job |
| `flow-vue-vX.Y.Z` | `@kilaslab/flow-vue` (`sdk-vue/`), from the `flow-vue` job |
| `flow-svelte-vX.Y.Z` | `@kilaslab/flow-svelte` (`sdk-svelte/`), from the `flow-svelte` job |
| `vX.Y.Z` | the container image, from the `image` job of the same workflow |

Nothing else runs a publish: no branch push, no `workflow_dispatch`, no laptop.
A prerelease tag such as `sdk-v0.2.0-rc.1` publishes under the `next` dist-tag
instead of `latest`; the workflow derives that from the version, not from a
hand-written flag.

The `prepublishOnly` hook (`node scripts/release.mjs guard`, and
`node ../sdk/scripts/release.mjs guard flow-react|flow-vue|flow-svelte` in the wrappers)
refuses a publish whose context is not a push of the package's own tag. **It is a foot-gun
guard, not a wall.** `npm publish <tarball>` runs no lifecycle scripts at all, so
nothing stops a determined laptop publish but the registry settings in section 2.
The real controls are the trusted publisher plus "disallow tokens", and a tag
ruleset — both owner-only.

## 2. One-time owner setup

Do these in order. Steps (c) and (d) exist because of an ordering problem that
the npm CLI states plainly and nothing can work around.

**(a) The npm scope.** `@kilaslab` requires an npm org or user named
`kilaslab` that you own (npmjs.com/org/create). `npm view @kilaslab/flow-sdk`
answers `E404` today, but whether the scope itself is taken cannot be checked
without a login — confirm ownership before the first tag.

**(b) Two-factor authentication on the account.**

**(c) The chicken and egg: the first publish needs a token.** A trusted
publisher can only be configured for a package that **already exists** —
`npm help trust` lists "Package must exist" as a prerequisite (npm 11.10 or
later). So the first `sdk-v0.1.0` tag cannot authenticate by OIDC alone. To
bootstrap:

1. Create a **granular** npm token with read-write on the `@kilaslab` scope. It
   must be scope-scoped, not package-scoped, because the package does not exist
   yet and a package-scoped token cannot be created before it does.
2. Enable "bypass two-factor authentication" on it — CI cannot answer an OTP
   prompt.
3. Give it the shortest workable expiry: npm caps write tokens at 90 days.
4. Store it as the repository secret `NPM_TOKEN` and push the tag.

Provenance is still attested on this first release: it comes from GitHub's OIDC
identity and Sigstore, not from the npm login. `npm publish --provenance` in the
workflow, and the `id-token: write` permission, are unaffected by which registry
credential authenticated the upload.

The laptop alternative is **not recommended** — it puts an extra, un-attested
version on the registry permanently — but if you take it, build first and bypass
both the hook and `publishConfig.provenance`:

```sh
cd sdk
pnpm install --frozen-lockfile
npm run build
npm publish --ignore-scripts --provenance=false --access public
```

`--ignore-scripts` is what skips the guard (the hook refuses a laptop), and
`--provenance=false` is required because `publishConfig.provenance` is true.

**(d) Configure the trusted publisher** (after the first publish). Use the npm
web UI, or:

```sh
npm trust github @kilaslab/flow-sdk --file release.yml --repo kilaslab/kilas-flow
```

Owner `kilaslab`, repo `kilas-flow`, workflow filename `release.yml`, environment
blank. Run it as an interactive owner with 2FA: per `npm help trust`, `npm trust`
rejects bypass-2FA tokens, so the bootstrap token from (c) cannot do it. Only one
trust configuration per package is supported.

**(e) Lock it down.** Set the package's publishing access to "Require two-factor
authentication and disallow tokens", delete the `NPM_TOKEN` repository secret,
and delete the `BOOTSTRAP ONLY` env and `if` block in the workflow's publish step.
From then on the OIDC token is the only credential the release has.

**(f) Protect the tags.** Add a GitHub tag ruleset limiting creation of `sdk-v*`,
`flow-react-v*`, `flow-vue-v*`, `flow-svelte-v*` and `v*` to maintainers. Anyone who can push a matching tag can start a publish,
and the workflow's only other guard is that the tag, the manifest, `SDK_VERSION`
and the changelog agree — which is a consistency check, not an authorization.

## 3. Every release

1. Bump all three version literals together:
   - `sdk/package.json` → `version`
   - `sdk/src/version.ts` → `SDK_VERSION`
   - `sdk/examples/host-page/package.json` → the `@kilaslab/flow-sdk` dependency

   `make sdk-version-check` and `sdk/test/version.test.mjs` fail if the first two
   disagree; `sdk/test/release.test.mjs` fails if the example pin drifts.

2. Add a `## X.Y.Z` entry to `sdk/CHANGELOG.md`, every bullet labelled
   **Additive**, **Fix** or **Breaking** (see the heading in that file).

3. Run the release gate and read the tarball list it prints — every byte of it is
   immutable once published:

   ```sh
   make sdk-release-check
   ```

   It runs, in order: `sdk-check`, `sdk-test`, `sdk-build`, `sdk-version-check`,
   `generate-types-check`, `sdk-package-check`, `sdk-example-check`. `sdk/scripts/release.mjs facts`
   runs the same non-registry rules, and the workflow asserts the two lists match.

4. Commit, and make sure **main CI is green**. The release job re-runs the SDK
   gates but not e2e, so a red main can still produce a published package.

5. Tag and push that one tag by name:

   ```sh
   git switch main && git pull --ff-only
   git tag -a sdk-vX.Y.Z -m "@kilaslab/flow-sdk X.Y.Z"
   git push origin sdk-vX.Y.Z
   ```

   Never `git push --tags`. A published version is immutable: never move a tag;
   fix forward with a patch release and `npm deprecate` the bad version.

## 4. Post-publish verification

```sh
npm view @kilaslab/flow-sdk@X.Y.Z version dist-tags
npm view @kilaslab/flow-sdk@X.Y.Z dist.attestations
make sdk-verify-published                 # registry install + the three-resolution typecheck
make sdk-verify-published SDK_SPEC=@kilaslab/flow-sdk@X.Y.Z   # a different version
```

`make sdk-verify-published` installs from the registry into a scratch project
outside the repository, typechecks under `bundler`, `node16` and `nodenext`, and
imports all three subpaths. That is everything `sdk-package-check` runs except
the tarball file list: that assertion reads the tarball `npm pack` builds in this
tree, and this path installs the published package instead, so the contents of
the published tarball are not asserted here.

Then, in an empty directory:

```sh
npm init -y
npm install @kilaslab/flow-sdk
npm audit signatures
```

Finally run `sdk/examples/host-page` against a published image per its README.

## 5. After the FIRST publish only

Done for 0.1.0 on 2026-12-07, in the change after the first release. Kept as a
record. One item was done differently: `sdk/examples/reference-host/package.json`
keeps `file:../..`, because CI runs the embed quickstart against the SDK of the
checkout, and a registry version would stop it testing SDK changes.

These statements became false the moment `0.1.0` was on the registry (line
numbers as of the first release):

- `CHANGELOG.md:10` (root) — the `[Unreleased]` / release note saying
  `@kilaslab/flow-sdk` is not on npm.
- `SECURITY.md:6` — the same claim.
- `docs/src/content/docs/guides/embedding.md:146-149` — "The SDK is not on npm
  yet".
- `sdk/examples/reference-host/README.md:16` and `:74` — the install-from-checkout
  instructions; its `package.json` `file:../..` dependency switches to a version
  range (the README already says to do this).
- `docs/src/content/docs/guides/embed-quickstart.md` — "No release has been cut
  yet" under "Two install paths", and the "post-release path" section, which
  becomes the path to test.
- `sdk/examples/host-page/README.md` — the "Before the first release is
  published" block.
- `docs/src/content/docs/guides/community-nodes.md:14` — "not published yet".
  This page is owned by BUG-vzzkg3; list it in the release PR rather than editing
  it from here.
- `pkg/sdk/doc.go:16` — already says "on npm", ahead of reality; it becomes true
  and needs no change.

## 6. Optional hardening (owner decisions)

Not enabled by default:

- A protected GitHub environment with a required reviewer on the publish jobs.
  Set the same `environment:` on `sdk`, `flow-react`, `flow-vue` and `flow-svelte`:
  `release-workflow.test.mjs` fails if the wrapper jobs' environment differs
  from the SDK job's.
- Splitting verify and publish into two jobs.
- A check that the tagged commit is an ancestor of `main` (needs
  `fetch-depth: 0`), so a tag cannot be cut from an unreviewed branch.

## 7. The React, Vue and Svelte wrappers

`@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte` are
published by the `flow-react`, `flow-vue` and `flow-svelte` jobs, which mirror the `sdk` job: the same
permissions (`contents: read`, `id-token: write`), the same environment (none),
the same release CLI, the same dist-tag rule (`latest`, or `next` for a
prerelease) and the same bootstrap credential.
`sdk/test/release-workflow.test.mjs` compares them with the `sdk` job, so a
change to one publish job that is not made to the others fails a test.

**Why their own tags, not `sdk-v*`.** One tag that published several packages
could leave the registry half released (the SDK out, then a wrapper's gate
failing after it), and a wrapper-only fix would need an SDK release. Each tag
publishing exactly one package keeps every gate before its own publish. What
ties a wrapper to the SDK is checked in the wrapper's job instead, before it
publishes:

- `release.mjs facts <tag> <package>`: the tag, `version`, `CHANGELOG.md`
  (a `## X.Y.Z` entry with labelled bullets, as for the SDK), `LICENSE` and the
  coordinates, plus the peer rules: the SDK and the framework are
  `peerDependencies`, the SDK range is one caret range that admits
  `sdk/package.json`'s version (the SDK the wrapper is built and tested
  against), nothing a consumer installs uses `link:`/`file:`/`workspace:`, and
  `sdk/CHANGELOG.md` has **no bullets under `## Unreleased`** — otherwise the
  wrapper may call SDK surface no release carries.
- `release.mjs sdk-published`: `npm view @kilaslab/flow-sdk@<sdk/package.json
  version>` finds it. A wrapper tag pushed before the SDK job has finished fails
  here without publishing; re-run that job once the SDK is out.
- `make flow-react-release-check` / `make flow-vue-release-check` /
  `make flow-svelte-release-check`, one workflow step per target: `sdk-build`,
  `wrappers-core-check`, the wrapper's check/test/build, and
  `flow-*-package-check` (pack the wrapper and the SDK, unpack both into a
  scratch project outside the repository, typecheck an import under
  `bundler`, `node16` and `nodenext`, import it at runtime). CI's wrappers job
  runs the same targets on every change.
- `@kilaslab/flow-svelte` ships `.svelte` sources (built by `svelte-package`)
  under the `svelte` export condition, which Node cannot import raw. Its
  package check therefore typechecks the consumer import under `bundler`
  only (what a Vite or SvelteKit host uses), compiles every shipped component
  and `.svelte.js` module with the consumer's `svelte/compiler` for client and
  server, and runs `svelte-check` on a host component that uses both
  components; the tarball allowlist admits `dist/**/*.svelte` for this
  package alone.

**Why not `private: true`.** The wrappers are publishable manifests (no
`private`, `publishConfig.access: public`), guarded exactly like the SDK: the
`prepublishOnly` guard refuses anything but the tag push, and the registry-side
controls below are the real wall. A `private` flag flipped by the workflow
would mean the published manifest differs from the reviewed one.

**One-time owner setup for the wrappers.** Section 2 applies to each package
separately, because a trusted publisher can only be configured for a package
that exists:

1. The first `flow-react-v*`, `flow-vue-v*` and `flow-svelte-v*` publishes need
   the `NPM_TOKEN` secret (a granular token with read-write on the `@kilaslab`
   scope, as in 2(c)). If it was deleted after the SDK's lockdown, create a new
   short-lived one for these first publishes. `@kilaslab/flow-svelte` is
   newer than the other two, so it needs the secret even if React and Vue
   were already moved to trusted publishing.
2. After each first publish, configure its trusted publisher as an interactive
   owner:

   ```sh
   npm trust github @kilaslab/flow-react --file release.yml --repo kilaslab/kilas-flow
   npm trust github @kilaslab/flow-vue --file release.yml --repo kilaslab/kilas-flow
   npm trust github @kilaslab/flow-svelte --file release.yml --repo kilaslab/kilas-flow
   ```

3. Lock each down as in 2(e), delete the secret, and delete the `BOOTSTRAP
   ONLY` `env`/`if` in **all four** publish steps once every package has a
   trusted publisher.
4. Add `flow-react-v*`, `flow-vue-v*` and `flow-svelte-v*` to the tag ruleset
   (2(f)).

**Every wrapper release.**

1. Release the SDK first, or in the same commit: the commit the wrapper tag
   names must have nothing under `## Unreleased` in `sdk/CHANGELOG.md`.
2. Bump the wrapper's `package.json` `version`, set its
   `peerDependencies["@kilaslab/flow-sdk"]` to a caret range that admits
   `sdk/package.json`'s version (for SDK `0.2.0`: `^0.2.0`; `^0.1.0` does not
   admit `0.2.0`), and move its `CHANGELOG.md` `## Unreleased` entries under
   `## X.Y.Z`.
3. Run `make flow-react-release-check` (or `flow-vue-…`, `flow-svelte-…`) and read the tarball
   list it prints.
4. After the SDK job is green, push the wrapper tag by name:
   `git push origin flow-react-vX.Y.Z`.
5. Verify: `npm view @kilaslab/flow-react@X.Y.Z version dist-tags` and
   `npm view @kilaslab/flow-react@X.Y.Z dist.attestations`.

**After the wrappers' first publish only.** These say the wrappers are not on
npm and become false then: `docs/src/content/docs/guides/embedding.md` (the
"React, Vue and Svelte components" section) and the `CHANGELOG.md` (root) entry that introduced
the wrappers. The wrappers' own `README.md` already gives the npm install line,
because it ships in the immutable tarball (`release.test.mjs` refuses a
publication claim there).
