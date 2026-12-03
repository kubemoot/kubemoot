# Every way a policy of the vector store's pods opens PostgreSQL (port 5432) to more than Kubemoot's own, one line each.
# Input: the rendered chart as a stream of objects (jq -s makes the array). The store's pods are the ones a policy
# selects by cnpg.io/cluster. A rule is about PostgreSQL when it names port 5432 or names no port at all. A source is
# allowed when it is a pod with kubemoot.ai/vector-store-client=true, the Kubemoot operator (control-plane=controller-manager),
# CloudNativePG's operator (app.kubernetes.io/name=cloudnative-pg) or one of the Cluster's own instances (cnpg.io/cluster, in
# the policy's namespace). Anything else, a namespace alone, a CIDR, an entity, or no source at all, is a violation.
def labels($s): ($s // {}) | (.matchLabels // {});
def storepolicy: (.spec.podSelector // .spec.endpointSelector // {}) | labels(.) | has("cnpg.io/cluster");
def allowed_pod($s):
  labels($s) as $l
  | ($l["kubemoot.ai/vector-store-client"] == "true") or ($l["control-plane"] == "controller-manager")
    or ($l["app.kubernetes.io/name"] == "cloudnative-pg") or ($l | has("cnpg.io/cluster"));
def about_postgres($ports): ($ports // []) as $p | ($p | length) == 0 or ($p | any(.[]; ((.port // "") | tostring) == "5432"));
def np_rule_ports: [(.ports // [])[] | {port: (.port // "")}];
def cilium_rule_ports: [(.toPorts // [])[] | (.ports // [])[] | {port: (.port // "")}];
def bad_from: select(((has("podSelector") | not) or (allowed_pod(.podSelector) | not)) or (has("ipBlock")));
def bad_endpoint: select((allowed_pod(.) | not));
.[]
| select(.kind == "NetworkPolicy" or .kind == "CiliumNetworkPolicy")
| select(storepolicy)
| . as $pol
| if .kind == "NetworkPolicy" then
    (.spec.ingress // [])[]
    | select(about_postgres(np_rule_ports))
    | if has("from") | not then "\($pol.metadata.name): a rule opens PostgreSQL to every source"
      else (.from[] | bad_from | "\($pol.metadata.name): a rule opens PostgreSQL to \(tojson)") end
  else
    (.spec.ingress // [])[]
    | select(about_postgres(cilium_rule_ports))
    | (
        (if has("fromEntities") then "\($pol.metadata.name): a rule opens PostgreSQL to the entities \(.fromEntities | tojson)" else empty end),
        (if has("fromCIDR") or has("fromCIDRSet") then "\($pol.metadata.name): a rule opens PostgreSQL to an address range" else empty end),
        ((.fromEndpoints // [])[] | bad_endpoint | "\($pol.metadata.name): a rule opens PostgreSQL to endpoints \(tojson)")
      )
  end
