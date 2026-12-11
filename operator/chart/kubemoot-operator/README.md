# kubemoot-operator

The Kubemoot operator chart. The install, its values and the upgrade notes are in
[Install the Operator](https://kubemoot.org/docs/introduction/installation/) (source:
`docs/introduction/installation.md`).

## Uninstall

`helm uninstall kubemoot-operator --namespace kubemoot` runs a pre-delete hook (`uninstallCleanup`, on by default)
that deletes every kubemoot.ai object while the operator still runs. What it does, how it fails when the operator is
down, how to clear finalizers and the hook's leftovers by hand, and how it behaves under Flux and Argo CD are in
[Uninstall](https://kubemoot.org/docs/introduction/installation/#uninstall).
