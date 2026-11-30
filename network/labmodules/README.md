# Isolated CUSDT candidate dependencies

These public Go sources were copied from the exact local dependencies recorded
in the independently checked CUSDT profile candidate. `provenance.json` records
both the original and copied SHA256 values. Only `go.mod` replacement paths were
changed to refer to this repository's existing `third_party` modules.

No verifier Go source, embedded contract or production admission rule changes.
The inclusion primitive accepts roots authenticated by the separate consensus
client; a root supplied by a caller is not financial authority. The BSC core
tests use synthetic consensus-format witnesses, not a running BSC cluster.
The module copies do not lift the live BSC/Parlia execution hold.

From `network`, the main module supplies the common dependency replacements:

```sh
go test -mod=readonly mintcandy/bsc-core mintcandy/bridge/inclusion
```

This portability change is for the isolated candidate CI. It does not approve
production deployment or repeat the previous four-validator financial run.
