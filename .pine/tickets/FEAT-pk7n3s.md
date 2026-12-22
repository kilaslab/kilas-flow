---
id: FEAT-pk7n3s
title: "`kilasflow pack install`: an operator installs a node pack from the server's machine"
status: done
priority: medium
labels:
    - cli
    - node-packs
    - security
created: "2026-12-22T04:20:00Z"
updated: "2026-12-22T05:20:00Z"
---

# Description

Installing a node pack meant copying a directory with `pack.json`, `pack.sha256` and perhaps a module into `packs.dir` and restarting. The copy was checked only at the next boot, where one bad pack refuses the whole start: a duplicate node type, a module that reaches past its manifest or a forgotten checksum became an outage. FEAT-c7mv4q left `pack install` out because no server operation is behind it and installing code on a multi-tenant server is a design of its own. This is that design.

# Decision

A **local command for the operator of the server's machine**. No HTTP endpoint, no upload, no download, no MCP tool. A pack is third-party code and requests served to every tenant, and whoever can write `packs.dir` already decides what the server runs; the command makes that write a checked one and adds no new way in.

- **The digest is the approval.** `pack.json`'s SHA-256, which pins the module too. From `--sha256`, or the source's `pack.sha256`; with neither the install is refused and prints the digest.
- **Refused before the live directory changes.** The installed packs plus the new one go through the real loader (`nodepack.LoadPacks`, which `LoadDir` now calls) in `shippedcatalogue.RegisterWithPacks`: the shipped nodes, the embedded packs, module audits, the built-in webhook lifecycles, and `packs.visible_to`.
- **Not an MCP tool, over stdio either.** `confirm: true` is a value a model writes, and a model that read a hostile page or README can be talked into it. What makes an install safe is a person who read the manifest. `pack_list` is a tool over stdio only, because it finds the directory through the server's configuration.
- **`--yes` without the authority gate.** The gate asks whether a key may do an operation; these verbs call no server (`Verb.Local`). `--dry-run` skips the guard because it is how an operator learns what they consent to (`Verb.Preview`).

Rejected:

- **Upload, then operator approval stored in the database.** Every process would load code out of a row a compromised API or database could change, and the approval would sit beside the thing it approves. It also needs a role above tenant admin that the API does not have for this.
- **Live install per tenant.** The registry is read-only once serving begins, and workers, the API and the importer read it without a lock. A tenant's pack would share the process, the outbound policy and the credential store with every other tenant.
- **Fetching from a URL or a registry.** It turns an install into a network dependency and makes "where did these bytes come from" the command's problem rather than the operator's.
- **Ignoring every dot directory in the loader.** A pack skipped in silence leaves workflows that cannot activate, so only the prefix an install itself uses is skipped.

# Acceptance Criteria

- [x] `pack install <directory>`, `pack uninstall <name>` and `pack list` work on `packs.dir` as the server resolves it, or `--dir`, and say so when neither is set.
- [x] A digest nobody approved, a wrong one, and changed manifest, checksum or module bytes are refused, in the source and in the staged copy.
- [x] Anything that would stop the boot is refused with the directory unchanged; an uninstall that would stop it as well.
- [x] Links, pipes, paths in names, module paths and oversized files are refused; extra files are listed and left behind.
- [x] Staged and renamed; a failed or killed replace gives the old pack back; leftovers do not stop a boot; two installs do not run at once.
- [x] `--replace` for an upgrade, with both versions and digests; `--dry-run` changes nothing; `--yes` otherwise.
- [x] No MCP client can install, uninstall, or over HTTP list, with or without `--http-allow-paths`.
- [x] In the real binary: installed and restarted, the node types are listed; uninstalled and restarted, gone. A request pack and a module pack.

# Notes

- 2026-12-22: the boot check found that `wasmpack`'s audit read `credentials.Default()` whatever registry the loader was given, so a module using a sibling pack's credential type would have been refused by the check and accepted by the server. The registry is now a parameter (`Registry.WithCredentialTypes`); a server's behaviour is unchanged.
- Not covered: the JavaScript sidecar's packages, which `run()` registers after the packs, are not part of the check. A clash between a pack's and a community package's credential type still shows at boot.
- The lock is `flock`, so two hosts sharing a packs directory over a filesystem without it are not kept apart.
- 2026-12-22: a pack an interrupted `--replace` left aside is now named by `pack list` (`warnings`) and by the server's startup log (`nodepack.InterruptedReplaces`); until then a server ran without the pack and said nothing. The install report carries `selfAttested`, and `pack validate` writes the manifest's control and bidi characters out as text, as the install report did.
