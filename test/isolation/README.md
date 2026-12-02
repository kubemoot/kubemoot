# Bus isolation test

`two-crews.sh` is the medium-tier end to end test of the NATS accounts (the `isolation` job of the
Staging workflow). It installs the operator and a NATS server in operator mode on kind, creates two
namespaces holding three crews (two in one namespace, one with the same name in the other) and runs the
matrix in `operator/pkg/natsaccounts/live_test.go` with the credentials the operator made.

It needs no model and no accelerator. Set `KEEP_CLUSTER=1` to keep the cluster, or
`ISOLATION_KIND_CLUSTER` to reuse one.
