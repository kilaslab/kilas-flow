# Pack format

A pack is a JSON manifest plus a checksum sidecar, one directory per pack, loaded
at boot. This file is the directory layout, the manifest fields and the refusals
the loader produces; the module and sidecar halves are in
MODULE_AND_SIDECAR.md. The rules are documented beside the product (docs: reference/node-packs, guides/node-authoring).

## The directory

```
<packs dir>/<name>/pack.json    the manifest Decode reads
<packs dir>/<name>/pack.sha256  the hex SHA-256 of pack.json
<packs dir>/<name>/<file>.wasm  only for a module pack: the compiled module
```

`LoadDir` walks each immediate subdirectory of the packs directory (`packs.dir`,
`KILASFLOW_PACKS_DIR`), in filename order. `kilasflow pack install` writes this
layout; entries that start with `.kilasflow-pack-` are its own working files, and
the loader passes over them.
An absent or empty directory is a silent no-op, so the default deployment is
unchanged; everything else — an unreadable manifest, a missing or mismatched
checksum, a malformed pack, a duplicate registration — names the pack and refuses
the boot, because a half-registered catalogue leaves workflows naming a type that
can never activate. The manifest is decoded with unknown fields refused, so a
field written against a newer format fails at load rather than being dropped in
silence.

## The manifest

A pack is exactly one of three kinds and the manifest says which: a resource pack
(`resources`), a trigger pack (`trigger`) or a module pack (`module`). Declaring
two of them, or none, is refused.

| Field | Required | Meaning |
| --- | --- | --- |
| `type` | yes | Node type string. Must not claim the reserved `kilasflow.` namespace. |
| `version` | yes | Type version; the registry resolves downward to the nearest lower registration. |
| `displayName`, `category` | yes | Picker name and top-level section. |
| `description`, `documentationUrl`, `iconColor` | no | Picker text, link, accent. |
| `icon` | no | A `builtin:<name>` glyph or shipped artwork. Artwork is refused at registration if it carries a script, a `foreignObject`, an event-handler attribute or an external URL. |
| `subtitle` | no | Template under the node's name; the only root it may read is `$parameter`. |
| `credentialType` | no | The credential type this pack authenticates with, by name. The pack never carries a value. |
| `credentialTypes` | no | Credential types the pack declares for itself, each with `id`, `displayName` and `fields`, and optionally `description`, `authenticate`, `test`, `defaultDomains` or `defaultDomainsFrom`. Only for a pack installed as a directory. |
| `visibleTo` | no | Tenant IDs this node type is visible to; absent means every tenant, empty is refused. |
| `requestDefaults` | action packs | `baseURL` plus the `headers`/`qs`/`body`/`path` every operation shares, templated over non-secret `$credentials` fields. |
| `trigger` | trigger packs | The event table instead of resources. |
| `parameters` | yes | The node's properties, one per key; duplicates are refused. |
| `resources` | action packs | Resource groups, each a list of `operations`. |
| `generator` | yes | Provenance: `tool`, `source`, `sourceTitle`, `sourceVersion`, `sourceDigest`. Do not copy a generated pack's provenance. |
| `module` | module packs | The WebAssembly declaration, in MODULE_AND_SIDECAR.md. |

A resource accepts `name`, `label`, `description`, `operations`; an operation
accepts `name`, `label`, `description`, `method`, `url`, `sends`, `output`,
`pagination`, `wait`. The pickers show `label` and store `name`. An operation
with `wait` sends a resume URL in the body property `resumeUrl` names,
pauses the run once the service answers 2xx, and outputs the JSON object the
service later posts to that URL; `seconds` (a number or a template) is the limit,
after which the run fails. It takes one item at a time, needs a method with a body and declares no `output` or
`pagination`. The
`url` is appended to the request defaults' base URL, with `{name}` placeholders
filled from path parameters, one escaped segment each.

## Parameters

A parameter is one property plus where it shows: `key`, `label`, `description`,
`kind`, `required`, `default`, `options`, `typeOptions`, `resources`,
`operations`. `key` must not be `resource` or `operation` — those belong to the
cascade the loader builds — and a
parameter used by several operations is one property whose `resources` and
`operations` lists say where it shows, because an operation name alone does not
identify an operation: names repeat across resources. The loader adds the
`resource` and `operation` pickers itself, with one internal options loader per
pack keyed by type and version, so the operation list narrows to the chosen
resource. Kinds are a closed set — `string`, `number`,
`boolean`, `options`, `multiOptions`, `collection`, `fixedCollection`, `notice`,
`json`, `dateTime`, `keyValue`, `conditions`, `assignmentCollection`,
`resourceLocator`, `resourceMapper`.

A `fixedCollection` declares its rows in `groups` (`key`, `label`, `fields`); a
field has a scalar kind and may use `visibleWhen` over its own row. Its value is
`{"<group>": [{…}]}` with `typeOptions.multipleValues`. An `options` or
`multiOptions` field may have `loadOptions`, with two rules of its own:
`dependsOn` names parameters of the node, never fields of the row, and a key
shared with another field needs the same loader there.

## Trigger packs

A trigger declares `events` (in output index order, which is the contract — a
connection names an output index), `catchAll` (where an unrecognised event goes),
`eventPath`, `shape`, `webhook`, `hmac` (`sha256` or `sha512`),
`lifecycle` (optional auto-registration), `media` and `notice`. It carries no
routing description — a trigger makes no outbound request — and its executor is
the fan-out `core.packTrigger`. A pack never names its own executor.

A trigger for the events of the product KilasFlow is embedded in leaves out all
of those and declares `hostEvents` alone: `catalogue` (at least one entry of
`type`, `title`, `schema`, `sample`) and optionally the picker's `label` and
`description`. The node then has one output and a required `events` multi-select
made from the catalogue, so the pack must not declare a parameter with that key.
The host publishes with `kilasflow event publish`.

A lifecycle is up to three requests: `check`, `set` and `remove`. Only `set` may
declare `capture`, a map from a key to a dotted path into its JSON answer
(`"capture": {"id": "data.id", "secret": "data.secret"}`); `check` and `remove`
read the kept values as `{{ .Captured.<key> }}`, and every key they read must be
one `set` captures. A node parameter is `{{ .Parameter.<key> }}` as text and
`{{ .ParameterJSON.<key> }}` as JSON, which is the one to use for a list or an
object in a JSON body (`"events": {{ .ParameterJSON.events }}`). `hmac` takes its
secret from `secretParameter` or from `secretCapture`, never both, and
`secretCapture` must name a key the lifecycle's `set` captures. A complete
worked pack is in the node-authoring guide (docs: guides/node-authoring).

## Checksums and boot refusals

`pack.sha256` holds the hex SHA-256 of `pack.json` in `sha256sum` shape — the
first whitespace-delimited field is the digest, the rest is ignored — so the
check is against something a human approved rather than the file's claim about
itself.

| Refusal | Meaning |
| --- | --- |
| `pack.json is missing` | the directory has no manifest |
| `pack.sha256 is missing` / `holds no digest` / `is not a SHA-256 hex digest` | the sidecar is absent or unreadable |
| `pack.json no longer matches its recorded digest` | the manifest changed after approval: regenerate the sidecar or restore the approved bytes |
| `does not match the sha256` | a module's bytes differ from `module.sha256` |
| `not in the pack directory` | `module.file` is not a bare filename beside the manifest |
| `no WebAssembly pack runtime` | a module pack reached a loader with no module registrar |
| duplicate registration | two packs claim one `{type, version}` |

## Validating

`kilasflow pack validate <dir|pack.json>` runs the real loader and the real
registration against throwaway registries, so what it accepts is what the server
would register.
A directory is checked the way an install reads it: sidecar first, then manifest.
Every issue carries `severity`, `file`, the JSON `path` inside that file (for
example `$.resources[0].operations[1].method`) and the `message`. An `error`
stops an install. A `warning` is what one pack alone cannot settle: a
credential type it does not declare, which another installed pack may. Names
that point at nothing are errors: an unknown trigger `shape`, and a lifecycle
template that reads a credential field or a parameter there is none of. A server
that already has such a pack still starts, and logs it. A missing path is a
usage error rather than an invalid pack — nothing was checked — and a pack with
errors exits 1 with `error.code = "invalid_pack"` plus the complete list under
`error.detail.issues`.

The same rules are reachable without a server, from the pack generator beside the
CLI: `nodepackgen validate <pack dir or pack.json>...`, `nodepackgen scaffold
-dir <packs dir>/<name>` to write a minimal working pack, and `nodepackgen pack
-dir <pack dir>` to regenerate the checksum sidecar after a deliberate edit.
