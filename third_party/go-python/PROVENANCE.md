# go-python: provenance

The Python of the Code node: CPython, compiled to WebAssembly and from there to Go, with KilasFlow's changes. `go.mod` replaces `github.com/goccy/go-python` with this directory. The generated code is not here: it is the module `github.com/goccy/pythonwasm2go`, which `go.mod` names and `go.sum` pins.

## Upstream

| | |
| --- | --- |
| Repository | <https://github.com/goccy/go-python> |
| Version | `v0.4.0`, with `pythonwasm2go v0.4.0` |
| CPython | 3.14.6 |
| Licence | MIT for the Go code, `LICENSE`. The PSF License Agreement for CPython and its standard library, `LICENSE-PSF` |

Left out: upstream's GitHub workflows, documentation site and command line programs.

`internal/pyrun/library.zip` is made from `fs/stdlib.zip` here, the standard library, and from Go's copy of the IANA time zone database, which is in the public domain. The server carries that file and not `fs/stdlib.zip`.

## Changes

- **An interpreter can be kept as an image** (`snapshot.go`, `internal/snapshot.go`), and instances start from a private copy-on-write map of it, in a millisecond instead of a tenth of a second. An instance's memory lies at the start of a reservation that holds every address its code can form, and what is past its limit is closed, so an access that goes wrong is an error of that instance.
- **Such an instance has no process, pipe or socket,** whatever its configuration says (`sealed` in `internal/snapshot.go`).
- **`time.sleep` sleeps** in such an instance. Upstream measures a moment of the monotonic clock against the time of day (`Poll_oneoff` in the same file).
- **An instance needs to be given its files:** `Config.FS` has no default, so that a binary with a library of its own does not carry this module's (`DefaultFS` in `python.go`).
- **`audit`** reads all of the generated code, the Go that amd64 runs and the assembly that arm64 does, and finds the furthest byte that it can touch.

## Tests

`make python-test` runs upstream's tests, ours and the audit. An amd64 build for newer processors (`GOAMD64=v2` and up) would use an assembly the audit does not read, so Python is left out of it (`internal/pyrun/runner.go`).

## Taking a newer upstream

Watch the repository above and CPython's security releases by hand: `govulncheck` cannot match an advisory for a module that is replaced, and no scanner sees the CPython inside. The CPython version is upstream's choice, and a fix in it reaches KilasFlow with upstream's next release.

1. Put the new files over these, carry the changes above over, and set the new version of `pythonwasm2go` in both `go.mod` files.
2. Run `KILASFLOW_WRITE_PYTHON_LIBRARY=1 go test ./internal/pyrun -run TestWriteLibrary` twice.
3. Run `make python-test`. If the audit reports a form of address it does not know, read it before teaching the audit to accept it.
4. Put the versions and digests here right.

## Files

Go files are covered by the tests above. The others are upstream's:

| Vendored path | Upstream path | SHA-256 |
| --- | --- | --- |
| `LICENSE` | `LICENSE` | `7115805b523b3cca337f09fb1d81d398918ee815ba533ac604fce9b68a75d4a8` |
| `LICENSE-PSF` | `LICENSE-PSF` | `7777cdd1517442eae6dc6c30d97f1e8a3e4934efcd07bfdd5b53e64d3e2499d7` |
| `README.md` | `README.md` | `bd9126a458aa2aae0368d6385b65c4454c0b20db537d30f1908b47a119d91032` |
| `Makefile` | `Makefile` | `1e63cc6b789be00112f045614a18df06a702a7bb69ec44df428375c798278b70` |
| `.gitignore` | `.gitignore` | `2ec0b53a8eb486034fc5909a7d9a50cc60d6042a910ffb6520040608b4d39d9a` |
| `go.mod` | `go.mod` | `75f99d88064aba77dd194b164d093243559573ae4e9d8e748cfb404ccbfc1f3e` |
| `go.sum` | `go.sum` | `6fc093ef6b5ba7c8fd7052145795c452c4f6112d406872bef136eae0a088e38d` |
| `fs/stdlib.zip` | `fs/stdlib.zip` | `da5660664fedea7d9be4e93f5476f819e3d44b7a0e4a81a822b04ac1a96862a2` |
