# Every unhealthy Moot, one line each, naming the namespace it owns (status.namespace; a Moot is cluster
# scoped), the condition and its message.
# An endpoint with no ready field is ready, as the Kubernetes API reads it.
# Inputs (--slurpfile): moots, deployments and slices, the `kubectl get -o json` lists of Moots,
# moot-store Deployments and moot-store EndpointSlices. Prints nothing when every Moot is healthy.
def cond($c; $t): ([($c // [])[] | select(.type == $t)] | first);
def line($ns; $what; $c):
  if $c == null then "\($ns): \($what) is missing"
  else "\($ns): \($what) is \($c.status)\(if $c.reason then " (" + $c.reason + ")" else "" end): \($c.message // "no message")"
  end;
($moots[0].items // []) as $moots
| ($deployments[0].items // []) as $deps
| ($slices[0].items // []) as $slices
| if ($moots | length) == 0 then "no Moot found: a deployed install has one in each crew namespace"
  else
    $moots[]
    | (.status.namespace // .metadata.name) as $ns
    | (.status.conditions // []) as $conds
    | (
        ("Ready", "NamespaceAvailable", "Store", "Bus") as $t
        | cond($conds; $t) as $c
        | select($c == null or $c.status != "True")
        | line($ns; "condition " + $t; $c)
      ),
      (
        ([$deps[] | select(.metadata.namespace == $ns and .metadata.name == "moot-store")] | first) as $d
        | if $d == null then "\($ns): the store Deployment moot-store does not exist"
          elif (cond($d.status.conditions; "Available").status != "True") or (($d.status.readyReplicas // 0) < 1)
          then "\($ns): the store Deployment is not available (\($d.status.readyReplicas // 0) ready of \($d.status.replicas // 0)): \(cond($d.status.conditions; "Available").message // "no Available condition")"
          else empty end
      ),
      (
        ([$slices[] | select(.metadata.namespace == $ns and .metadata.labels["kubernetes.io/service-name"] == "moot-store") | (.endpoints // [])[] | select(.conditions.ready != false)] | length) as $n
        | if $n == 0 then "\($ns): the store Service has no ready endpoint, so the agents of its crews cannot reach their store" else empty end
      )
  end
