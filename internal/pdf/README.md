# pdf: provenance

Reads the text layer of a PDF file, for Extract From File and the Summarization Chain.

| | |
| --- | --- |
| Upstream | <https://github.com/ledongthuc/pdf>, itself a fork of <https://github.com/rsc/pdf> |
| Commit | `6c8c28e0e8a0` (module version `v0.0.0-20260907135840-6c8c28e0e8a0`) |
| Licence | BSD 3-Clause. See `LICENSE` in this directory |

The package as published is the commit before the first change here: `git log -- internal/pdf`. Left out: its examples and its password guesser.

## Changes

- **Reading asks for memory and can be stopped** (`limits.go`): `Text` counts what a file unpacks to and lets its caller refuse more. Lists that a file only gives the length of are counted before they are made.
- **A page is found from the one before** (`Page` in `page.go`), not from the first page. A file of 3,000 pages takes 0.5 seconds instead of 19.
- **A letter is found in its font directly** (`codes.go`), not by looking through all of the font's entries. The first of several entries for a letter still counts.
- **A page's streams are opened one after the other** (`streams` in `ps.go`), not all at once.
- **What a file leaves open ends** with the file, such as a string of hexadecimal digits without its end.
- **What leads back to itself ends**: tables of objects, streams of objects, pages, and objects that need each other to be read.
- **Damaged files are an error,** not a panic, wherever the damage is (`Text`).
- **A file whose table of objects is missing or wrong is read by its objects** (`repair.go`): one that was cut off, one with something before its header or after its end, and one of version 2.0.
- Gone is what KilasFlow does not use: opening a file by its name, rows, columns, styles and the outline.

## Tests

`go test ./internal/pdf` runs upstream's tests of what is left and `text_test.go`.
