# Contributing to KilasFlow

KilasFlow is an embeddable workflow engine: a Go binary that executes workflows,
a SvelteKit editor it serves, a TypeScript host SDK, and a documentation site.
Bug reports, node packs, documentation corrections and code are all welcome.

Three things are worth knowing before you spend an afternoon on something.

**The documentation describes the system that exists.** A page that oversells
sends its reader into a debugging session; a missing page sends them to the
source. If a feature is planned rather than built, say so or leave it out. The
same rule governs comments: the doc comments in this repository are load-bearing
and are read as statements about today's behaviour, so a stale one is a bug.

**Work is tracked in tickets, and the tickets are in the repository.** KilasFlow
uses [Pine](https://github.com/underworld14/pine), which keeps tickets in
`.pine/tickets/` as Markdown committed with the code. The reasoning, the rejected
alternatives and the file-change evidence behind any change in the tree can be
read from a clone, without an account. A maintainer opens the ticket; you do not
need one to open an issue or a pull request.

**Security problems never go in a public issue.** See [SECURITY.md](SECURITY.md).

## Setting up

Toolchain: Go 1.27 (from `go.mod`), Node and pnpm (pinned in `devbox.json` and by
the `packageManager` field in `web/package.json`), and Docker if you want the
image. [devbox](https://www.jetify.com/devbox) is supported but not required —
the Makefile works with a local Go, Node and pnpm otherwise.

```bash
git clone https://github.com/kilaslab/kilas-flow.git
cd kilas-flow
make setup   # go mod download, Air, and the web/ dependencies
make dev     # Go on :8080, Vite on :5173
```

A new database has no owner, so the first start prints a link to create your
account: open it once. From then on open **<http://localhost:5173>** — the Vite
port, not the Go one. To work without signing in, start with
`KILASFLOW_AUTH_ENABLED=false make dev`.

Vite's proxy rewrites `Host` to the Go server's, so the server cannot tell
the page's own origin from the request. To try a hosted chat whose allowed
origins name other sites, or KilasFlow user auth, tell it:

```bash
KILASFLOW_SERVER_PUBLIC_URL=http://localhost:5173 make dev
```

`make setup` deliberately installs only `web/`, because that is what running the
product needs. The SDK and the documentation site are separate pnpm projects and
only matter if you touch them:

```bash
cd sdk  && pnpm install   # @kilaslab/flow-sdk
cd docs && pnpm install   # the documentation site
```

For a single binary with the editor embedded, `make build-all` then
`./bin/kilasflow` on <http://localhost:8080>. `make help` lists every target.

## The checks your change has to pass

CI runs these on a pull request, except where a row says otherwise. Run the first
four before you push; the generated-file checks only matter if your change reaches
the API surface, the SDK or the configuration.

| Command | What it proves |
| --- | --- |
| `make lint` | `go vet`, `gofmt`, `svelte-check`, and the web test suite |
| `make lint-go` | `golangci-lint` with `.golangci.yml` (errcheck, ineffassign, staticcheck, unused) finds no issue; it needs golangci-lint v2.14.0 installed (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0`), which is why `make lint` does not run it |
| `make interleavings` | [tla-go](https://github.com/Alishahryar1/tla-go) tries every order in which the goroutines of the scenarios in `internal/**/tla*.go` can run; it needs Java, about 5 GB of memory and `TLA2TOOLS_JAR`, the path of `tla2tools.jar` v1.8.0 from the [TLA+ releases](https://github.com/tlaplus/tlaplus/releases). Run it when you change how one of those packages locks or waits. CI does not |
| `make test` | `go test ./...`, cgo-free like the production binary (landlock confinement needs a cgo-free build, so `-race` cannot stay); the PostgreSQL, MySQL, RabbitMQ and Kafka tests skip without a server (`KILASFLOW_TEST_POSTGRES_DSN`, `KILASFLOW_TEST_MYSQL_DSN`, `KILASFLOW_TEST_RABBITMQ_URL`, `KILASFLOW_TEST_KAFKA_BROKERS`) |
| `make docs-build` | the documentation site builds and every internal link resolves |
| `make docs-snippets-check` | the docs' SDK snippets typecheck, and quoted code matches its source |
| `make generate-api-check` | the committed web API client matches the served OpenAPI document |
| `make generate-types-check` | the committed SDK types match the served OpenAPI document |
| `make generate-api-reference-check` | the committed API reference pages match the served document |
| `make generate-sdk-reference-check` | the docs' SDK reference matches `sdk/src` |
| `make generate-embed-permits-check` | `scripts/embed-permits/embed-permits.json`, the embed permit table the API reference reads, matches the Go authority gate; `make generate-embed-permits` rewrites it |
| `make generate-config-reference-check` | the configuration reference and `config.example.yaml` match the `Config` structs |
| `make generate-docs-facts-check` | the docs' exit-code tables, node-catalogue size and credential-type count match what the binary registers; `make generate-docs-facts` rewrites them |
| `make smoke-cli-examples` | every shell example in `reference/cli.md` runs against a booted server and ends with the exit code its `# exit N` comment names |
| `make skills-check` | the agent skills name verbs, operations and nodes that exist, and an install matches the binary |
| `make vulncheck` | no known vulnerability is reachable from the Go code (needs govulncheck v1.11.0) |
| `make known-faults` | no locked dependency that ships has a known fault which a newer version fixes (needs osv-scanner v2.8.1) |
| `make coordinates-check` | no published coordinate names the wrong GitHub owner |
| `make build-clean-check` | a build changes no tracked file |
| `make sdk-package-check` | the packed SDK installs into a scratch project and typechecks under `bundler`, `node16` and `nodenext` |
| `make sdk-example-check` | `examples/host-page` runs against the packed SDK: installed into a scratch copy outside the repository, booted against a stub KilasFlow, with raw `..%2f` probes at its static route |
| `make sdk-release-check` | every gate a release has to pass, in one command, for a release rather than a pull request (`sdk-check`, `sdk-test`, `sdk-build`, `sdk-version-check`, `generate-types-check`, `sdk-package-check`, `sdk-example-check`) |
| `make wrappers-check` | the React, Vue and Svelte wrappers share one core, typecheck, pass their tests and build |
| `make chat-widget-check` | the chat widget typechecks, passes its tests and builds, and the copy in the binary is current |
| `make flow-react-package-check`, `make flow-vue-package-check` | each component wrapper, packed with the SDK and unpacked into a scratch project, typechecks under `bundler`, `node16` and `nodenext` and imports at runtime (needs `make sdk-build`) |
| `make flow-svelte-package-check` | the same for the Svelte wrapper: its components compile and typecheck under `bundler` |
| `make flow-react-release-check`, `make flow-vue-release-check`, `make flow-svelte-release-check` | every gate a wrapper release has to pass, for a release rather than a pull request (`sdk-build`, `wrappers-core-check`, the wrapper's check/test/build, its package check) |
| `make test-e2e` | the Playwright suite, against a real binary and SPA |
| `make test-examples` | the example apps in `examples/` build, and their Playwright smoke tests pass |
| `make test-visual` | the visual regression suite: every UI primitive in every state, both themes, against committed screenshots |
| `make screenshots` | the product showcase: one screenshot per surface into `e2e/showcase/output/` (not a gate; CI uploads them as the `showcase-screenshots` artifact, and the Showcase workflow commits them to the `showcase-screenshots` branch on every web change to main) |
| `make test-e2e-capstone` | the epic acceptance capstone, against a docker image (on demand) |
| `make e2e-capstone-report` | the capstone's verdict: exit 0 passed, 1 failed, 2 unavailable |
| `make e2e-capstone-scheduled` | the same verdict as `.github/workflows/capstone.yml` reads it: an unavailable third party does not fail the run |

The `generate-*-check` targets exist because a hand-maintained copy drifts, and
the failure is silent: a client that compiles and calls an endpoint that no
longer exists. If you change a request or response type, run the matching
`make generate-*` and commit the result in the same change.

`make test` runs the database-gated packages against the DSN in
`KILASFLOW_TEST_POSTGRES_DSN` when it is set. Those tests drop every KilasFlow
table on entry, so point it at a scratch database and never at anything you care
about.

`make test-e2e` needs `pnpm install` in `e2e/` and a built binary. It is slow and
CI runs it on your pull request, so it is not part of the local loop.

`make test-visual` shares that build (`KILASFLOW_E2E_PREBUILT=1` reuses it). CI
compares against the linux screenshots committed under
`e2e/visual/__screenshots__/linux/`; screenshots taken on a Mac stay local and are
gitignored. When a change alters a screenshot on purpose, record new linux
baselines on a runner and commit them on your branch:

1. push the branch, then run the **Visual baselines** workflow for it (Actions
   tab, or `gh api -X POST repos/kilaslab/kilas-flow/actions/workflows/visual-baselines.yml/dispatches -f ref=main -f 'inputs[ref]=<branch>'`);
2. it records every screenshot, reruns the suite three times against them (an
   unchanged build must give 0 diffs) and pushes them to
   `visual-baselines/<branch>` (with `/` turned into `-`);
3. `scripts/pull-visual-baselines.sh <branch>` copies them into
   `e2e/visual/__screenshots__/linux/`; review the changed images and commit
   them. It refuses a run whose flake check failed; that run's `report/`
   holds the diffs.

The focus lint (`pnpm lint:focus` in `web/`, also part of `make lint`) fails on
any `outline-none` that removes the focus ring without a replacement; its
message names the utility to use instead.

### Production smoke checks

| Command | What it proves |
| --- | --- |
| `make smoke-sqlite` | the embedded binary against a fresh temporary SQLite database |
| `make smoke-cli` | the agent CLI against a booted server: command tree, envelope, exit codes and the configuration chain |
| `make smoke-dev` | the Vite development proxy against a temporary Go server |
| `make smoke-docker` | the non-root Docker image with a temporary persisted SQLite bind mount |
| `make smoke-quickstart-docker` | the embed quickstart's Docker commands, as the page prints them |
| `make smoke-postgres` | the Docker image against a temporary Compose PostgreSQL service |
| `make smoke-agent-runner` | the coding agents' container, with their real programs and no model (needs `make docker`) |

Each one is independent and cleans up only its own temporary directory,
container and Compose project. All but the last verify that one origin serves liveness,
readiness, OpenAPI and the SPA fallback. The Docker checks need a running Docker
daemon. `smoke-postgres` starts a disposable PostgreSQL service rather than
touching a developer database, and verifies the GORM AutoMigrate probe against it
before starting KilasFlow. By default the Docker checks rebuild
`kilasflow:latest`; set `KILASFLOW_SMOKE_SKIP_BUILD=1` only when rerunning a
diagnostic against the already-built image.

## Tests

Test behaviour, boundaries and error paths. A test that restates the
implementation — a log line, a copied field, a mock echoing its own argument —
passes for the wrong reason and breaks on the first refactor, which makes it
worse than no test at all. Where an existing test pins implementation detail,
rewriting or deleting it belongs to the change that broke it, not to a later
cleanup.

The parsers that read tenant input have Go fuzz targets (`fuzz_test.go` in
`internal/expression`, `internal/interop/n8n`, `internal/datastore`,
`internal/sqlguard`, `internal/apiroute`, `internal/webhook` for delivery
bodies, and `internal/api/handlers` for CSV import). `make test` runs each over its seed corpus; to fuzz one, name it and its package, for
example `go test -run '^$' -fuzz '^FuzzEvaluate$' -fuzztime 5m
./internal/expression`. A failure is written under that package's
`testdata/fuzz/<Target>/`: commit it with the fix, and it runs as a regression
case from then on.

## Commits

- Subject in the imperative: "add the datastore node", not "added" or "adds".
- Maintainers prefix the ticket id — `BUG-341sxn: …`, `FEAT-a5fhjw: …` — and use
  `chore(pine): …` for ticket bookkeeping. An external contribution needs no id.
- The body carries the *why*; the diff already says what moved.
- Branch off `main` and open the pull request against `main`.

## Code

- **Go**: stdlib conventions, `gofmt`, and a written reason for every new
  dependency. Keep the direction of the imports: the engine does not import
  `internal/api` or `internal/ai` — it reaches persistence through the
  `internal/repository` interfaces and the agent runtime through an injected
  `ai.AgentRuntime`.
- **Nothing vendored or copied before reading `.pine/memory/licensing.md`.** That
  file is the boundary: n8n's fixtures are LicenseRef-n8n-sustainable-use and the
  WAHA templates carry no licence at all, which is why neither is committed.
- **Frontend**: relative URLs only — `fetch('/api/v1/workflows')`, never an
  absolute origin. Production serves the API and the SPA from one origin, and an
  embedded editor is mounted on whichever origin the host chooses.
- **`internal/web/embed.go` uses `//go:embed all:dist`.** Without the `all:`
  prefix `go:embed` skips SvelteKit's `_app/` directory: the binary still
  compiles and serves `index.html`, unstyled and inert.
  `TestEmbedIncludesUnderscoreAndDotPaths` guards it.
- **Replace, don't shim.** When a path changes, every caller moves in the same
  change: no aliases, no re-exports, no deprecated wrappers.
- Comments explain why something is the way it is, above all where the obvious
  implementation would be wrong. The code around it is the style guide.

## Documentation

`docs/` is an Astro Starlight site, a sibling of `web/` and never part of the
binary. The sidebar is written by hand in `docs/astro.config.mjs`: add a new page
to it, or the build fails and names the page.

A change a reader would notice needs its page updated in the same pull request.
[Contributing to these docs](docs/src/content/docs/contributing.md) covers the
site itself.

## Pull requests

One change per pull request, with a description that says what you verified and
how you verified it. CI has to be green. Review is by the maintainer, and expect
questions about the reasoning rather than the formatting.

No CLA and no DCO sign-off are required. By opening a pull request you agree your
contribution is licensed under Apache-2.0, like the rest of the repository.

## Releasing

For maintainers with tag rights. Pushing a tag is the only way anything is
published (`.github/workflows/release.yml`); each tag publishes exactly one
artefact. The full procedure, including the one-time npm setup, is
[`sdk/RELEASING.md`](sdk/RELEASING.md); this is the short version.

**The tags for v0.2.0**, pushed one at a time by name, in this order:

| Tag | Publishes | Push when |
| --- | --- | --- |
| `v0.2.0` | the image `ghcr.io/kilaslab/kilasflow:v0.2.0` | first |
| `sdk-v0.2.0` | `@kilaslab/flow-sdk` 0.2.0 | any time |
| `flow-react-v0.2.0` | `@kilaslab/flow-react` 0.2.0 | after the `sdk-v0.2.0` run is green |
| `flow-vue-v0.2.0` | `@kilaslab/flow-vue` 0.2.0 | after the `sdk-v0.2.0` run is green |
| `flow-svelte-v0.2.0` | `@kilaslab/flow-svelte` 0.2.0 | after the `sdk-v0.2.0` run is green |

The wrapper versions are independent of the SDK's; `0.2.0` above assumes you
release them alongside it. A wrapper job refuses to publish until the SDK
version in its commit is on npm, so a wrapper tag pushed too early fails
without publishing; re-run that job once the SDK is out.

```sh
git switch main && git pull --ff-only
git tag -a v0.2.0 -m "KilasFlow 0.2.0"                && git push origin v0.2.0
git tag -a sdk-v0.2.0 -m "@kilaslab/flow-sdk 0.2.0"   && git push origin sdk-v0.2.0
# once the sdk-v0.2.0 run is green:
git tag -a flow-react-v0.2.0 -m "@kilaslab/flow-react 0.2.0" && git push origin flow-react-v0.2.0
git tag -a flow-vue-v0.2.0 -m "@kilaslab/flow-vue 0.2.0"     && git push origin flow-vue-v0.2.0
git tag -a flow-svelte-v0.2.0 -m "@kilaslab/flow-svelte 0.2.0" && git push origin flow-svelte-v0.2.0
```

Never `git push --tags`, and never move a published tag: fix forward.

**Pre-flight**, in one release commit on `main`, before any tag:

1. Versions: `sdk/package.json` `version`, `sdk/src/version.ts` `SDK_VERSION`
   and the `@kilaslab/flow-sdk` pin in `sdk/examples/host-page/package.json`
   together; each wrapper's `version`, and its `peerDependencies` range for
   `@kilaslab/flow-sdk` set to admit the new SDK (`^0.2.0`). For 0.2.0 this
   is done: the SDK and all three wrappers are `0.2.0` on `main`.
2. Changelogs: root `CHANGELOG.md` `[Unreleased]` moves under `[0.2.0]`;
   `sdk/CHANGELOG.md`, `sdk-react/CHANGELOG.md`, `sdk-vue/CHANGELOG.md` and
   `sdk-svelte/CHANGELOG.md` move
   their `## Unreleased` bullets under `## 0.2.0`, every bullet labelled
   **Additive**, **Fix** or **Breaking**. A wrapper release is refused while
   `sdk/CHANGELOG.md` still has bullets under `## Unreleased`.
3. Gates, all green locally: `make sdk-release-check`,
   `make flow-react-release-check`, `make flow-vue-release-check`,
   `make flow-svelte-release-check`, and the release-file checks
   `node sdk/scripts/release.mjs facts sdk-v0.2.0`,
   `node sdk/scripts/release.mjs facts flow-react-v0.2.0 flow-react`,
   `node sdk/scripts/release.mjs facts flow-vue-v0.2.0 flow-vue` and
   `node sdk/scripts/release.mjs facts flow-svelte-v0.2.0 flow-svelte`.
4. `main` CI green on that commit, including e2e: the release jobs re-run the
   package gates but not e2e.
5. npm: the `NPM_TOKEN` bootstrap secret exists if any package is being
   published for the first time (the wrappers' first release needs it), and
   the tag ruleset covers `v*`, `sdk-v*`, `flow-react-v*`, `flow-vue-v*` and
   `flow-svelte-v*`.

After publishing, verify with `npm view <package>@<version> version dist-tags`
and `make sdk-verify-published`. No sentence in the docs has to be flipped: they
are worded to hold before and after a release. Keep it that way: point to the
tags page or `npm view` rather than writing that a version is or is not out.
Two edits are worth making: start `README.md`'s "What's new" from the new
release, and move the example version `v0.1.0` (SDK `0.1.0`) to it in
`.env.example`, `docs/src/content/docs/start/install.md`,
`docs/src/content/docs/guides/embed-quickstart.md`,
`docs/src/content/docs/operate/deploy-for-saas.md` and the READMEs in
`sdk/examples/`.

## Where to ask

- Questions and bug reports:
  [issues](https://github.com/kilaslab/kilas-flow/issues) — there are forms for
  bugs and features, and a `question` label.
- Anything security-related: [SECURITY.md](SECURITY.md), privately.
- Behaviour in issues, pull requests or any other project space:
  [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
