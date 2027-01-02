// Package pyrun runs the body of a Python Code node, one at a time, in this process.
// It is made for a worker process of internal/jsworker, which confines itself before
// it reads its first job, and the server never calls it.
//
// The interpreter is CPython, compiled to WebAssembly and from there to Go
// (third_party/go-python). It is booted once, with the modules most code imports, and
// kept as an image; each job starts from a private copy-on-write map of that image, so
// it begins in a millisecond or two and leaves nothing for the next one. The code sees
// its own memory, the clock, random numbers and a read-only tree with the standard
// library. There is no other file, no environment, no network, no process, no thread.
//
// Only Linux on amd64 and arm64 has it: see Unsupported.
package pyrun

// MinCeiling is the smallest memory an interpreter can be given: it boots in about
// 20 MiB, and code needs some of its own.
const MinCeiling = 64 << 20

// MaxCeiling is the most a job can be given.
const MaxCeiling = 2 << 30

// Reserved is the address space an instance reserves beside what it uses.
const Reserved = 9 << 30
