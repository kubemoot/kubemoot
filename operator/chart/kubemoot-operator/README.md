# kubemoot-operator

The Kubemoot operator chart. The install, its values and the upgrade notes are in
[Install the Operator](https://kubemoot.org/docs/introduction/installation/) (source:
`docs/introduction/installation.md`).

## Uninstall

```bash
helm uninstall kubemoot-operator --namespace kubemoot
```

A `helm.sh/hook: pre-delete` Job (`uninstallCleanup`, on by default) deletes every kubemoot.ai object while
the operator still runs and waits until none is left, so their finalizers clear before Helm deletes the
operator. It discovers the kinds from the API, runs under its own least-privilege ServiceAccount (no
Secrets), and ends on state; `uninstallCleanup.timeoutSeconds` is only a safety net.

If the operator is not running the Job fails after that deadline and its log names what is left:

```bash
kubectl -n kubemoot logs job/kubemoot-operator-uninstall
kubectl patch <kind> <name> [-n <namespace>] --type=merge -p '{"metadata":{"finalizers":null}}'
helm uninstall kubemoot-operator --namespace kubemoot --no-hooks
```

Helm leaves the CRDs of the chart's `crds/` directory; delete them yourself when you want them gone.
Set `uninstallCleanup.enabled=false` to skip the hook and delete the kubemoot.ai objects yourself first.
