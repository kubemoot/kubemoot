#!/usr/bin/env bash
# Tests for the kubemoot-vllm chart: lint, render assertions, rejected values, and the
# launcher's own tests. Needs helm, yq, and python3. Run from anywhere:
# vllm/charts/test-kubemoot-vllm.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-vllm"
example="$chart/examples/two-models.yaml"

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template vg "$chart" --namespace vllm "$@"; }
# get <rendered> <kind> <yq path>: the path in the one document of that kind.
get() { yq -N "select(.kind == \"$2\") | $3" <<<"$1"; }
# rejects <expected message fragment> <helm args>: the render must fail with the message.
rejects() {
  local want="$1" out
  shift
  if out="$(render "$@" 2>&1)"; then fail "expected a failure containing: $want"; fi
  grep -qF -- "$want" <<<"$out" || fail "failure does not contain '$want': $out"
}

helm lint "$chart" -f "$example" >/dev/null || fail "helm lint failed"

# ---- required values --------------------------------------------------------
rejects "models: list at least one model" --set 'template.container.image=x/y:1@sha256:0000000000000000000000000000000000000000000000000000000000000000' --set weights.size=1Gi
rejects "must be pinned by digest" -f "$example" --set template.container.image=vllm/vllm-openai:v0.32.0
rejects "must be pinned by digest" -f "$example" --set template.container.image=
rejects "weights.size is required" -f "$example" --set weights.size=
rejects "sleepLevel must be 1 or 2" -f "$example" --set sleepLevel=3

# ---- the two-model example --------------------------------------------------
out="$(render -f "$example")"

# No Kubemoot objects: a plain vLLM server chart.
[ "$(yq -N 'select(.apiVersion | test("kubemoot.ai")) | .kind' <<<"$out")" = "" ] || fail "the chart rendered a Kubemoot object"
[ "$(yq -N '.kind' <<<"$out" | sort | tr '\n' ' ')" = "ConfigMap Deployment PersistentVolumeClaim Service " ] \
  || fail "unexpected kinds: $(yq -N '.kind' <<<"$out" | tr '\n' ' ')"

# One Deployment, one replica, recreated, one container, service links off.
[ "$(get "$out" Deployment .spec.replicas)" = "1" ] || fail "replicas is not 1"
[ "$(get "$out" Deployment .spec.strategy.type)" = "Recreate" ] || fail "strategy is not Recreate"
[ "$(get "$out" Deployment '.spec.template.spec.containers | length')" = "1" ] || fail "not exactly one container"
[ "$(get "$out" Deployment .spec.template.spec.enableServiceLinks)" = "false" ] || fail "service links are on"
[ "$(get "$out" Deployment '.spec.template.spec.containers[0].command | join(" ")')" = "python3 /launcher/launcher.py /launcher/servers.json" ] \
  || fail "the container does not run the launcher"
[ "$(get "$out" Deployment '.spec.template.spec.containers[0].image')" = "vllm/vllm-openai:v0.32.0@sha256:befccf0e7e4089aa23926bb6f887a85c0d46c2a99e6de5c5ffdf5cb7957c5b34" ] \
  || fail "image not rendered intact"
[ "$(get "$out" Deployment '.spec.template.spec.nodeSelector["kubernetes.io/hostname"]')" = "gpu-worker" ] || fail "nodeSelector lost"
[ "$(get "$out" Deployment '.spec.template.spec.tolerations[0].key')" = "nvidia.com/gpu" ] || fail "toleration lost"
[ "$(get "$out" Deployment '.spec.template.spec.containers[0].resources.limits["nvidia.com/gpu"]')" = "1" ] || fail "accelerator resource lost"
[ "$(get "$out" Deployment '.spec.template.spec.containers[0].resources.limits.memory')" = "44Gi" ] || fail "memory limit lost"

# Extra environment variables follow the chart's own; the ones the chart relies on are refused.
[ "$(get "$out" Deployment '.spec.template.spec.containers[0].env | length')" = "3" ] || fail "extra variables without any being asked for"
env_out="$(render -f "$example" --set 'template.container.env[0].name=NCCL_P2P_DISABLE' --set-string 'template.container.env[0].value=1')"
[ "$(get "$env_out" Deployment '.spec.template.spec.containers[0].env[3] | .name + "=" + .value')" = "NCCL_P2P_DISABLE=1" ] || fail "the extra variable is lost"
secret_out="$(render -f "$example" --set 'template.container.env[0].name=HF_TOKEN' --set 'template.container.env[0].valueFrom.secretKeyRef.name=hf' --set 'template.container.env[0].valueFrom.secretKeyRef.key=token')"
[ "$(get "$secret_out" Deployment '.spec.template.spec.containers[0].env[3].valueFrom.secretKeyRef.key')" = "token" ] || fail "a variable from a Secret is lost"
for name in HF_HOME HF_HUB_CACHE HUGGINGFACE_HUB_CACHE VLLM_CACHE_ROOT VLLM_SERVER_DEV_MODE VLLM_API_KEY; do
  rejects "template.container.env: $name cannot be set here" -f "$example" --set "template.container.env[0].name=$name" --set-string 'template.container.env[0].value=x'
done

# The liveness probe runs the rendered command against the launcher's heartbeat file:
# a fresh file passes, a stale or missing one fails.
mapfile -t liveness < <(get "$out" Deployment '.spec.template.spec.containers[0].livenessProbe.exec.command[]')
[ "${#liveness[@]}" = 4 ] && [ "${liveness[0]}" = "python3" ] && [ "${liveness[3]}" = "/tmp/launcher-alive" ] || fail "no liveness probe on the launcher's heartbeat"
beat="$(mktemp)"
trap 'rm -f "$beat"' EXIT
"${liveness[0]}" "${liveness[1]}" "${liveness[2]}" "$beat" || fail "the liveness probe fails on a fresh heartbeat"
touch -d '15 minutes ago' "$beat"
if "${liveness[0]}" "${liveness[1]}" "${liveness[2]}" "$beat"; then fail "the liveness probe passes on a stale heartbeat"; fi
rm -f "$beat"
if "${liveness[0]}" "${liveness[1]}" "${liveness[2]}" "$beat" 2>/dev/null; then fail "the liveness probe passes without a heartbeat"; fi
[ "$(get "$out" Deployment '.spec.template.spec.containers[0].livenessProbe.failureThreshold')" = "3" ] || fail "liveness failureThreshold"

# The pod's grace period is the one the launcher's shutdown budget is checked against.
grace="$(get "$out" Deployment .spec.template.spec.terminationGracePeriodSeconds)"
[ "$grace" = "$(sed -n 's/^GRACE_PERIOD_S = //p' "$chart/files/launcher.py")" ] || fail "terminationGracePeriodSeconds ($grace) differs from the launcher's GRACE_PERIOD_S"

# Caches on the weights volume, sleep endpoints on, shared memory in memory.
env="$(get "$out" Deployment '.spec.template.spec.containers[0].env[] | .name + "=" + .value')"
grep -qx 'HF_HOME=/models/huggingface' <<<"$env" || fail "HF_HOME is not on the weights volume"
grep -qx 'VLLM_CACHE_ROOT=/models/vllm' <<<"$env" || fail "VLLM_CACHE_ROOT is not on the weights volume"
grep -qx 'VLLM_SERVER_DEV_MODE=1' <<<"$env" || fail "sleep endpoints are not enabled"
[ "$(get "$out" Deployment '.spec.template.spec.volumes[] | select(.name == "shm") | .emptyDir.medium')" = "Memory" ] || fail "/dev/shm is not memory-backed"
[ "$(get "$out" Deployment '.spec.template.spec.volumes[] | select(.name == "shm") | .emptyDir.sizeLimit')" = "8Gi" ] || fail "shmSize not rendered"
[ "$(get "$out" Deployment '.spec.template.spec.volumes[] | select(.name == "models") | .persistentVolumeClaim.claimName')" = "vg-kubemoot-vllm-weights" ] \
  || fail "the weights volume is not mounted from the claim"

# The weights claim is kept on uninstall.
[ "$(get "$out" PersistentVolumeClaim '.metadata.annotations["helm.sh/resource-policy"]')" = "keep" ] || fail "the weights claim is not kept"
[ "$(get "$out" PersistentVolumeClaim .spec.resources.requests.storage)" = "100Gi" ] || fail "weights size lost"
[ "$(get "$out" PersistentVolumeClaim .spec.storageClassName)" = "fast" ] || fail "storage class lost"
[ "$(get "$out" PersistentVolumeClaim '.spec.accessModes[0]')" = "ReadWriteOnce" ] || fail "the claim is not ReadWriteOnce"

# One Service port per model, sorted by served name, labelled so it can be found.
[ "$(get "$out" Service '.metadata.labels["kubemoot.ai/engine"]')" = "vllm" ] || fail "the Service is not labelled"
[ "$(get "$out" Service '.spec.ports | map(.port) | join(",")')" = "8000,8001" ] || fail "ports are not 8000,8001"
[ "$(get "$out" Service '.spec.ports | map(.name) | join(",")')" = "vllm-0,vllm-1" ] || fail "port names are not deterministic"
[ "$(get "$out" Service .metadata.name)" = "vg-kubemoot-vllm" ] || fail "unexpected Service name"

# The launcher and its server list, one server per model with its own arguments.
servers="$(get "$out" ConfigMap '.data["servers.json"]')"
[ "$(yq -p=json '.sleepLevel' <<<"$servers")" = "1" ] || fail "sleepLevel not in the launcher config"
for level in 1 2; do
  declared="$(helm template vg "$chart" --namespace vllm -f "$example" --set sleepLevel="$level" -s templates/service.yaml | yq '.metadata.annotations["kubemoot.ai/sleep-level"]')"
  [ "$declared" = "$level" ] || fail "the Service must declare sleep level $level, got '$declared'"
done
[ "$(yq -p=json '.servers | length' <<<"$servers")" = "2" ] || fail "not two servers"
[ "$(yq -p=json '.servers[0].name + " " + .servers[0].port' <<<"$servers")" = "qwen3:14b 8000" ] || fail "first server is not qwen3:14b on 8000"
[ "$(yq -p=json '.servers[1].name + " " + .servers[1].port' <<<"$servers")" = "qwen3:32b 8001" ] || fail "second server is not qwen3:32b on 8001"
[ "$(yq -p=json '.servers[0].args | join(" ")' <<<"$servers")" = \
  "serve Qwen/Qwen3-14B-AWQ --revision=31c69efc --served-model-name=qwen3:14b --host=0.0.0.0 --port=8000 --enable-sleep-mode --shutdown-timeout=100 --gpu-memory-utilization=0.85 --max-model-len=16384 --enable-auto-tool-choice --tool-call-parser=hermes --reasoning-parser=qwen3" ] \
  || fail "first server args wrong: $(yq -p=json '.servers[0].args | join(" ")' <<<"$servers")"
second="$(yq -p=json '.servers[1].args | join(" ")' <<<"$servers")"
grep -qF -- '--gpu-memory-utilization=0.95' <<<"$second" || fail "second server lost its own memory fraction"
grep -qF -- '--revision=0499c3ac --served-model-name=qwen3:32b' <<<"$second" || fail "second server revision or name wrong"
launcher="$(get "$out" ConfigMap '.data["launcher.py"]')"
grep -q 'def start_all' <<<"$launcher" || fail "the launcher script is not in the ConfigMap"

# ---- order does not depend on the values order ------------------------------
reordered="$(mktemp)"
trap 'rm -f "$reordered"' EXIT
yq '.models |= reverse' "$example" >"$reordered"
[ "$(render -f "$reordered" | yq -N 'select(.kind == "ConfigMap") | .data["servers.json"]')" = "$servers" ] \
  || fail "the order of the models in the values changed the render"

# ---- a changed model list rolls the pod --------------------------------------
before="$(get "$out" Deployment '.spec.template.metadata.annotations["checksum/launcher"]')"
more="$(mktemp)"
trap 'rm -f "$reordered" "$more"' EXIT
yq '.models += [{"servedName": "qwen3:8b", "repo": "Qwen/Qwen3-8B-AWQ", "revision": "abcdef12"}]' "$example" >"$more"
after="$(render -f "$more" | yq -N 'select(.kind == "Deployment") | .spec.template.metadata.annotations["checksum/launcher"]')"
[ -n "$before" ] && [ "$before" != "$after" ] || fail "adding a model does not change the pod template"
[ "$(render -f "$more" | yq -N 'select(.kind == "Service") | .spec.ports | length')" = "3" ] || fail "the new model has no port"

# ---- Prometheus scraping ----------------------------------------------------
# Off by default: no ServiceMonitor, even where the API exists.
api=monitoring.coreos.com/v1/ServiceMonitor
[ "$(render -f "$example" --api-versions "$api" | yq -N 'select(.kind == "ServiceMonitor") | .kind')" = "" ] || fail "a ServiceMonitor rendered by default"
# Enabled with the API: one endpoint per model, on the Service's port names.
mon="$(render -f "$example" --api-versions "$api" --set metrics.serviceMonitor.enabled=true --set metrics.serviceMonitor.labels.release=kps)"
[ "$(get "$mon" ServiceMonitor .apiVersion)" = "monitoring.coreos.com/v1" ] || fail "ServiceMonitor apiVersion"
[ "$(get "$mon" ServiceMonitor '.spec.endpoints | map(.port) | join(",")')" = "vllm-0,vllm-1" ] || fail "endpoints are not one per model port"
[ "$(get "$mon" ServiceMonitor '.spec.endpoints | map(.path) | unique | join(",")')" = "/metrics" ] || fail "endpoint path"
[ "$(get "$mon" ServiceMonitor '.spec.endpoints[0].interval')" = "30s" ] || fail "default interval"
[ "$(get "$mon" ServiceMonitor '.spec.endpoints[0] | has("scrapeTimeout")')" = "false" ] || fail "scrapeTimeout set without a value"
[ "$(get "$mon" ServiceMonitor '.metadata.labels.release')" = "kps" ] || fail "extra ServiceMonitor labels lost"
[ "$(get "$mon" ServiceMonitor '.spec.namespaceSelector.matchNames[0]')" = "vllm" ] || fail "namespaceSelector"
# The selector matches the Service's labels, and each endpoint port exists on the Service.
for k in app.kubernetes.io/name app.kubernetes.io/instance; do
  [ "$(get "$mon" ServiceMonitor ".spec.selector.matchLabels[\"$k\"]")" = "$(get "$mon" Service ".metadata.labels[\"$k\"]")" ] || fail "selector does not match the Service on $k"
done
[ "$(get "$mon" ServiceMonitor '.spec.endpoints | map(.port) | join(",")')" = "$(get "$mon" Service '.spec.ports | map(.name) | join(",")')" ] || fail "endpoints differ from Service ports"
# Three models give three endpoints; interval and timeout are passed through.
mon3="$(render -f "$more" --api-versions "$api" --set metrics.serviceMonitor.enabled=true --set metrics.serviceMonitor.interval=15s --set metrics.serviceMonitor.scrapeTimeout=10s)"
[ "$(get "$mon3" ServiceMonitor '.spec.endpoints | length')" = "3" ] || fail "a third model has no endpoint"
[ "$(get "$mon3" ServiceMonitor '.spec.endpoints[2].interval + " " + .spec.endpoints[2].scrapeTimeout')" = "15s 10s" ] || fail "interval and scrapeTimeout not rendered"
# Enabled without the API: nothing rendered, the install does not fail, the notes say why.
[ "$(render -f "$example" --set metrics.serviceMonitor.enabled=true | yq -N 'select(.kind == "ServiceMonitor") | .kind')" = "" ] || fail "a ServiceMonitor rendered without the API"
nomon="$(helm install vg "$chart" --namespace vllm --dry-run=client -f "$example" --set metrics.serviceMonitor.enabled=true | sed -n '/^NOTES:/,$p')"
grep -qF 'no monitoring.coreos.com/v1' <<<"$nomon" || fail "notes: the missing ServiceMonitor API is not reported"
helm install vg "$chart" --namespace vllm --dry-run=client -f "$example" | grep -qF 'no monitoring.coreos.com/v1' && fail "notes: the warning shows when scraping is off"
# Turning it on does not roll the pod.
[ "$(get "$mon" Deployment '.spec.template.metadata.annotations["checksum/launcher"]')" = "$before" ] || fail "enabling metrics rolled the pod"

# A server told to stop finishes its running requests first, and must be done before the launcher kills it.
drain="$(yq -p=json '.servers[0].args[]' <<<"$servers" | sed -n 's/^--shutdown-timeout=//p')"
kill_after="$(sed -n 's/^STOP_TIMEOUT_S = //p' "$chart/files/launcher.py")"
[ "$drain" -gt 0 ] && [ "$drain" -lt "$kill_after" ] || fail "shutdown timeout '$drain' must be above 0 and below the launcher's $kill_after s"

# ---- arguments the chart owns are rejected ----------------------------------
for flag in --model --served-model-name --revision --port --host --enable-sleep-mode --shutdown-timeout; do
  rejects "set by the chart" -f "$example" --set "models[0].args[0]=${flag}"
  rejects "set by the chart" -f "$example" --set "models[0].args[0]=${flag}=x"
done
# A flag that only shares a prefix with an owned one is the user's.
render -f "$example" --set 'models[0].args[0]=--model-impl=vllm' >/dev/null || fail "--model-impl was rejected"

# ---- bad models --------------------------------------------------------------
rejects "appears twice" -f "$example" --set 'models[1].servedName=qwen3:14b'
rejects "models[0].repo is required" -f "$example" --set 'models[0].repo='
rejects "models[1].revision is required" -f "$example" --set 'models[1].revision='
rejects "models[0].servedName is required" -f "$example" --set 'models[0].servedName='

# ---- the notes print what to create in Kubemoot ------------------------------
notes="$(helm install vg "$chart" --namespace vllm --dry-run=client -f "$example" | sed -n '/^NOTES:/,$p')"
server="$(awk '/^kind: ModelServer/,/^---$/' <<<"$notes")"
grep -q '^  name: vg-kubemoot-vllm$' <<<"$server" || fail "notes: ModelServer name"
grep -q '^  type: vllm$' <<<"$server" || fail "notes: ModelServer type"
! grep -q 'sleepLevel' <<<"$server" || fail "notes: the Service declares the sleep level, the ModelServer names none"
grep -q '^    name: vg-kubemoot-vllm$' <<<"$server" || fail "notes: serviceRef.name"
grep -q '^    namespace: vllm$' <<<"$server" || fail "notes: serviceRef.namespace"
! grep -q '^kind: Model$' <<<"$notes" || fail "notes: a Model is not needed, the operator reads the Service"
grep -qF 'qwen3:32b: 32B parameters, tool-calling, reasoning' <<<"$notes" || fail "notes: the declared models are listed"

# ---- the models are declared once: the Service publishes them ----------------
catalog="$(get "$out" Service '.metadata.annotations["kubemoot.ai/models"]')"
[ "$(yq -p=json '. | length' <<<"$catalog")" = "2" ] || fail "the models annotation does not list both models"
[ "$(yq -p=json '.[0].name + " " + .[0].parameters + " " + (.[0].capabilities | join(","))' <<<"$catalog")" = "qwen3:14b 14B tool-calling,reasoning" ] \
  || fail "first model not published: $catalog"
[ "$(yq -p=json '.[1].name + " " + .[1].parameters' <<<"$catalog")" = "qwen3:32b 32B" ] || fail "second model not published"
# The build of each model is published: repo and revision always, quantization when declared.
[ "$(yq -p=json '.[0].repo + " " + .[0].revision' <<<"$catalog")" = "Qwen/Qwen3-14B-AWQ 31c69efc" ] || fail "the build is not published: $catalog"
built="$(yq '.models[0].quantization = "awq"' "$example" | render -f /dev/stdin | yq -N 'select(.kind == "Service") | .metadata.annotations["kubemoot.ai/models"]')"
[ "$(yq -p=json '.[0].quantization' <<<"$built")" = "awq" ] || fail "a declared quantization must be published: $built"
[ "$(yq -p=json '.[0] | has("quantization")' <<<"$catalog")" = "false" ] || fail "an undeclared quantization must not be published: $catalog"
# A model that declares nothing more is listed by its build only.
bare="$(render -f "$more" | yq -N 'select(.kind == "Service") | .metadata.annotations["kubemoot.ai/models"]')"
[ "$(yq -p=json '.[] | select(.name == "qwen3:8b") | keys | join(",")' <<<"$bare")" = "name,repo,revision" ] || fail "an undeclared model must publish its name and build only: $bare"
# Declaring a quantization does not roll the pod either.
q_roll="$(yq '.models[0].quantization = "awq"' "$example" | render -f /dev/stdin | yq -N 'select(.kind == "Deployment") | .spec.template.metadata.annotations["checksum/launcher"]')"
# Declaring or changing them does not roll the pod: the launcher config does not carry them.
declared_before="$(get "$out" Deployment '.spec.template.metadata.annotations["checksum/launcher"]')"
sed_out="$(yq '.models[0].parameters = "15B"' "$example" | render -f /dev/stdin | yq -N 'select(.kind == "Deployment") | .spec.template.metadata.annotations["checksum/launcher"]')"
[ "$declared_before" = "$sed_out" ] || fail "changing parameters rolled the pod"
[ "$declared_before" = "$q_roll" ] || fail "declaring a quantization rolled the pod"
# maxConcurrentSequences and kvCachePrecision: passed to vLLM and published for placement.
served="$(yq '.models[0].maxConcurrentSequences = 4 | .models[0].kvCachePrecision = "fp8"' "$example" | render -f /dev/stdin)"
[ "$(get "$served" ConfigMap '.data' | grep -c -- '--max-num-seqs=4')" -ge 1 ] || fail "maxConcurrentSequences must reach vllm as --max-num-seqs"
[ "$(get "$served" ConfigMap '.data' | grep -c -- '--kv-cache-dtype=fp8')" -ge 1 ] || fail "kvCachePrecision must reach vllm as --kv-cache-dtype"
sv="$(get "$served" Service '.metadata.annotations["kubemoot.ai/models"]')"
[ "$(yq -p=json '.[0].maxConcurrentSequences' <<<"$sv")" = "4" ] || fail "maxConcurrentSequences must be published: $sv"
[ "$(yq -p=json '.[0].kvCachePrecision' <<<"$sv")" = "fp8" ] || fail "kvCachePrecision must be published: $sv"
[ "$(yq -p=json '.[0] | has("maxConcurrentSequences")' <<<"$catalog")" = "false" ] || fail "an undeclared sequence count must not be published"
rejects "is not one of auto, bf16, fp8" -f "$example" --set 'models[0].kvCachePrecision=fp16'
rejects "is not a whole number" -f "$example" --set 'models[0].maxConcurrentSequences=-2'
rejects "is set by the chart" -f "$example" --set 'models[0].maxConcurrentSequences=4' --set 'models[0].args[0]=--max-num-seqs=8'
rejects "is set by the chart" -f "$example" --set 'models[0].kvCachePrecision=fp8' --set 'models[0].args[0]=--kv-cache-dtype=fp8'
rejects "is not a count such as" -f "$example" --set 'models[0].parameters=big'
rejects "is not a count such as" -f "$example" --set 'models[0].parameters=14'
rejects "is not one of tool-calling, reasoning, vision" -f "$example" --set 'models[0].capabilities[0]=flying'

# ---- the install mode (global.mode) ----------------------------------------
# demo and unset: no network policy. production: one policy that admits only Kubemoot on the model ports.
for demo in "" "--set global.mode=demo"; do
  # shellcheck disable=SC2086
  [ "$(get "$(render -f "$example" $demo)" NetworkPolicy .kind)" = "" ] || fail "demo rendered a NetworkPolicy"
done
prod="$(render -f "$example" --set global.mode=production)"
[ "$(get "$prod" NetworkPolicy '.spec.policyTypes[0]')" = "Ingress" ] || fail "production renders no ingress policy"
[ "$(get "$prod" NetworkPolicy '.spec.ingress[0].from | length')" = "2" ] || fail "production admits other than crew namespaces and the operator chart"
[ "$(get "$prod" NetworkPolicy '.spec.ingress[0].ports | length')" = "$(get "$prod" Service '.spec.ports | length')" ] || fail "the policy ports differ from the Service's"
[ "$(get "$prod" NetworkPolicy '.spec.podSelector.matchLabels["app.kubernetes.io/instance"]')" = "vg" ] || fail "the policy selects other pods than the release's"
# An explicit value beats the mode, in both directions; allowFrom adds a peer.
[ "$(get "$(render -f "$example" --set global.mode=production --set networkPolicy.enabled=false)" NetworkPolicy .kind)" = "" ] || fail "explicit false lost to production"
[ "$(get "$(render -f "$example" --set networkPolicy.enabled=true)" NetworkPolicy .kind)" = "NetworkPolicy" ] || fail "explicit true lost to demo"
[ "$(get "$(render -f "$example" --set global.mode=production --set 'networkPolicy.allowFrom[0].namespaceSelector.matchLabels.team=obs')" NetworkPolicy '.spec.ingress[0].from | length')" = "3" ] || fail "allowFrom is not added"
rejects "global.mode must be demo or production" -f "$example" --set global.mode=strict

# ---- the launcher ------------------------------------------------------------
python3 -B -I "$here/launcher_test.py" >/dev/null 2>&1 || { python3 -B -I "$here/launcher_test.py" 2>&1 | tail -30; fail "launcher tests failed"; }

echo "PASS: kubemoot-vllm chart tests"
