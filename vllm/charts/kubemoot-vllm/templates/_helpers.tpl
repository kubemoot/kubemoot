{{/* The release's name, used for the Deployment, the Service, and as the prefix of the rest. */}}
{{- define "kubemoot-vllm.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 50 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* Labels on every object. The Service adds kubemoot.ai/engine: vllm (service.yaml). */}}
{{- define "kubemoot-vllm.labels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "kubemoot-vllm.selectorLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/* Stops the render on a value that cannot work. */}}
{{- define "kubemoot-vllm.validate" -}}
{{- $image := .Values.template.container.image | default "" -}}
{{- if not (regexMatch "^[^@\\s]+@sha256:[a-f0-9]{64}$" $image) -}}
{{- fail "template.container.image is required and must be pinned by digest (repo/name:tag@sha256:...); there is no default tag" -}}
{{- end -}}
{{- if not .Values.weights.size -}}
{{- fail "weights.size is required, for example 100Gi" -}}
{{- end -}}
{{- if not (has (int .Values.sleepLevel) (list 1 2)) -}}
{{- fail "sleepLevel must be 1 or 2" -}}
{{- end -}}
{{- end -}}

{{/*
The servers as JSON: one per model, sorted by served name, on consecutive ports from
8000, each with its full `vllm serve` arguments. Fails on a model without a name,
repository, or revision, on two models with one served name, and on a model argument
the chart sets itself.
*/}}
{{- define "kubemoot-vllm.servers" -}}
{{- $owned := list "--model" "--served-model-name" "--revision" "--port" "--host" "--enable-sleep-mode" "--shutdown-timeout" -}}
{{- if not .Values.models -}}
{{- fail "models: list at least one model ({servedName, repo, revision, args})" -}}
{{- end -}}
{{- $byName := dict -}}
{{- range $i, $m := .Values.models -}}
{{- range $field := list "servedName" "repo" "revision" -}}
{{- if not (get $m $field) -}}
{{- fail (printf "models[%d].%s is required" $i $field) -}}
{{- end -}}
{{- end -}}
{{- if hasKey $byName $m.servedName -}}
{{- fail (printf "models[%d]: the served name %q appears twice" $i $m.servedName) -}}
{{- end -}}
{{- if $m.maxConcurrentSequences -}}
{{- if not (regexMatch "^[1-9][0-9]*$" (printf "%v" (int64 $m.maxConcurrentSequences))) -}}
{{- fail (printf "models[%d] (%s): maxConcurrentSequences %v is not a whole number of at least 1" $i $m.servedName $m.maxConcurrentSequences) -}}
{{- end -}}
{{- end -}}
{{- if $m.kvCachePrecision -}}
{{- if not (has (toString $m.kvCachePrecision) (list "auto" "bf16" "fp8")) -}}
{{- fail (printf "models[%d] (%s): kvCachePrecision %q is not one of auto, bf16, fp8 (vLLM has no fp16 cache setting)" $i $m.servedName (toString $m.kvCachePrecision)) -}}
{{- end -}}
{{- end -}}
{{- $ownedHere := $owned -}}
{{- if $m.maxConcurrentSequences -}}{{- $ownedHere = append $ownedHere "--max-num-seqs" -}}{{- end -}}
{{- if $m.kvCachePrecision -}}{{- $ownedHere = append $ownedHere "--kv-cache-dtype" -}}{{- end -}}
{{- range $arg := ($m.args | default list) -}}
{{- range $flag := $ownedHere -}}
{{- if or (eq (toString $arg) $flag) (hasPrefix (printf "%s=" $flag) (toString $arg)) -}}
{{- fail (printf "models[%d] (%s): the argument %q is set by the chart; remove it from args" $i $m.servedName (toString $arg)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if $m.parameters -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?[KkMmBbTt]$" (toString $m.parameters)) -}}
{{- fail (printf "models[%d] (%s): parameters %q is not a count such as 14B, 0.5B or 751M" $i $m.servedName (toString $m.parameters)) -}}
{{- end -}}
{{- end -}}
{{- range $cap := ($m.capabilities | default list) -}}
{{- if not (has (toString $cap) (list "tool-calling" "reasoning" "vision")) -}}
{{- fail (printf "models[%d] (%s): capability %q is not one of tool-calling, reasoning, vision" $i $m.servedName (toString $cap)) -}}
{{- end -}}
{{- end -}}
{{- $_ := set $byName $m.servedName $m -}}
{{- end -}}
{{- $out := list -}}
{{- range $i, $name := (keys $byName | sortAlpha) -}}
{{- $m := get $byName $name -}}
{{- $port := add 8000 $i | int -}}
{{- $args := list "serve" $m.repo (printf "--revision=%s" $m.revision) (printf "--served-model-name=%s" $name) "--host=0.0.0.0" (printf "--port=%d" $port) "--enable-sleep-mode" "--shutdown-timeout=100" -}}
{{- if $m.maxConcurrentSequences -}}
{{- $args = append $args (printf "--max-num-seqs=%d" (int $m.maxConcurrentSequences)) -}}
{{- end -}}
{{- if $m.kvCachePrecision -}}
{{- $dtype := get (dict "auto" "auto" "bf16" "bfloat16" "fp8" "fp8") (toString $m.kvCachePrecision) -}}
{{- if $dtype -}}{{- $args = append $args (printf "--kv-cache-dtype=%s" $dtype) -}}{{- end -}}
{{- end -}}
{{- range $arg := ($m.args | default list) -}}
{{- $args = append $args (toString $arg) -}}
{{- end -}}
{{- $out = append $out (dict "name" $name "repo" $m.repo "revision" $m.revision "quantization" ($m.quantization | default "" | toString) "port" $port "args" $args "parameters" ($m.parameters | default "" | toString) "capabilities" ($m.capabilities | default list) "maxConcurrentSequences" (int ($m.maxConcurrentSequences | default 0)) "kvCachePrecision" ($m.kvCachePrecision | default "" | toString)) -}}
{{- end -}}
{{- toJson $out -}}
{{- end -}}

{{/*
What Kubemoot's operator reads from the Service to know each model without a Model
object: a JSON list of {name, repo, revision, quantization, parameters, capabilities,
maxConcurrentSequences, kvCachePrecision}, in
served-name order: the build of each model (repo and revision are required, quantization
is optional) and what the values declare about it. A model declares nothing it did not set. It lives on the Service, not in the launcher's
ConfigMap, so changing it never rolls the pod.
*/}}
{{- define "kubemoot-vllm.catalog" -}}
{{- $servers := include "kubemoot-vllm.servers" . | fromJsonArray -}}
{{- $out := list -}}
{{- range $s := $servers -}}
{{- $e := dict "name" $s.name "repo" $s.repo "revision" $s.revision -}}
{{- if $s.quantization -}}{{- $_ := set $e "quantization" $s.quantization -}}{{- end -}}
{{- if $s.parameters -}}{{- $_ := set $e "parameters" $s.parameters -}}{{- end -}}
{{- if $s.capabilities -}}{{- $_ := set $e "capabilities" $s.capabilities -}}{{- end -}}
{{- if $s.maxConcurrentSequences -}}{{- $_ := set $e "maxConcurrentSequences" $s.maxConcurrentSequences -}}{{- end -}}
{{- if $s.kvCachePrecision -}}{{- $_ := set $e "kvCachePrecision" $s.kvCachePrecision -}}{{- end -}}
{{- $out = append $out $e -}}
{{- end -}}
{{- toJson $out -}}
{{- end -}}

{{/* The launcher's input: the sleep level and the servers. */}}
{{- define "kubemoot-vllm.launcherConfig" -}}
{{- $servers := include "kubemoot-vllm.servers" . | fromJsonArray -}}
{{- $launch := list -}}
{{- range $s := $servers -}}
{{- $launch = append $launch (dict "name" $s.name "port" $s.port "args" $s.args) -}}
{{- end -}}
{{- dict "sleepLevel" (int .Values.sleepLevel) "servers" $launch | toPrettyJson -}}
{{- end -}}

{{/* A name safe for a Kubernetes object from a served name such as qwen3:14b. */}}
{{- define "kubemoot-vllm.objectName" -}}
{{- regexReplaceAll "[^a-z0-9-]+" (lower .) "-" | trunc 63 | trimSuffix "-" | trimPrefix "-" -}}
{{- end -}}

{{/*
Refuses an extra environment variable that breaks what the chart relies on: the ones it sets itself, the
cache paths that would move the weights off the volume, and an API key, which Kubemoot does not send.
*/}}
{{- define "kubemoot-vllm.checkEnv" -}}
{{- range . -}}
{{- if has .name (list "HF_HOME" "HF_HUB_CACHE" "HUGGINGFACE_HUB_CACHE" "VLLM_CACHE_ROOT" "VLLM_SERVER_DEV_MODE" "VLLM_API_KEY") -}}
{{- fail (printf "template.container.env: %s cannot be set here; the chart relies on its own setting" .name) -}}
{{- end -}}
{{- end -}}
{{- end -}}
