# Python Code nodes: a benchmark prototype

Not for main. It runs a Python body in the worker pool that runs JavaScript,
to measure the one against the other.

- `pyrun.go`, `runner.py`: [go-python](https://github.com/goccy/go-python), booted for every job (`go-fresh`) or started from a copy-on-write snapshot (`go-snapshot`, our addition in `third_party/go-python`).
- `native.py`: a python3 worker that forks a child for every job. It has none of the confinement it would need.
- `cmd/pybench`: 15 scenarios in both languages. `go run ./cmd/pybench -suite check` compares the answers; `latency`, `throughput`, `memory`, `start`, `leak`, `neighbour` and `probe` measure.
- In the server: `KILASFLOW_PROTO_PYTHON=go-snapshot`, and a Code (JavaScript) node whose first line is `#py`.
- `stdlib-pyc.zip` is go-python's library, compiled: `KILASFLOW_COMPILE_STDLIB=1 go test ./internal/pyrun -run TestCompileLibrary`.
