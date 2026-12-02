# Moot store

The service that owns a Moot's durable data: conversations, memory and records,
behind one contract of operations over records and one authenticated API. One
instance serves one Moot. The reference is `docs/reference/moot-store.md` and the
API is `docs/reference/moot-store-api.md`.

```
main.go                      wiring: settings, backend, verifier, sweep loop, server
cmd/moot-store-dev/          a store with an embedded NATS server and fixed tokens, for tests of callers
internal/store/              the contract, the data rule (policy.go) and the settings (config.go)
internal/store/contract/     the one contract suite, run against every backend
internal/natsstore/          the NATS implementation (the default; the only one deployed in 0.98)
internal/pgstore/            the PostgreSQL implementation (built and tested, not deployed yet)
internal/api/                the HTTP API and the policy of who may do what
internal/personkeys/          the door's public key file, followed while the store runs
internal/workload/           WorkloadVerifier: ServiceAccount token plus the caller registry
internal/config/, sweep/     settings from the environment, the sweep schedule
```

```sh
go test -short ./...         # short tier: the NATS backend and the API
go test ./...                # also the PostgreSQL backend (a pgvector container, or MOOT_STORE_TEST_PG_URL)
../.github/scripts/golangci-lint.sh
```

A change that makes the contract suite branch on a backend is a contract change and
is reviewed as one. A new operation lands in the contract, the suite, both backends
and the API together.
