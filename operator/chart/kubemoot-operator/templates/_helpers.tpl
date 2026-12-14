{{/*
Expand the name of the chart.
*/}}
{{- define "kubemoot-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "kubemoot-operator.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- end }}
{{- end }}

{{/* The address agents and Moot Mesh sidecars call for placement: placementService.url, else the in-cluster Service. */}}
{{- define "kubemoot-operator.placementServiceURL" -}}
{{- .Values.placementService.url | default (printf "http://%s-placement-service.%s.svc:8080" (include "kubemoot-operator.fullname" .) .Release.Namespace) -}}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "kubemoot-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "kubemoot-operator.labels" -}}
helm.sh/chart: {{ include "kubemoot-operator.chart" . }}
{{ include "kubemoot-operator.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "kubemoot-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kubemoot-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "kubemoot-operator.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "kubemoot-operator.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Image tag - defaults to appVersion
*/}}
{{- define "kubemoot-operator.imageTag" -}}
{{- .Values.image.tag | default .Chart.AppVersion }}
{{- end }}

{{/*
Resolve an image reference. A bare "name:tag" is prefixed with global.imageRegistry;
a reference that already names a registry or path (contains "/") is used as-is.
Usage: include "kubemoot-operator.image" (dict "root" $ "image" "indexer:1.2.3")
*/}}
{{- define "kubemoot-operator.image" -}}
{{- if contains "/" .image -}}
{{- .image -}}
{{- else -}}
{{- printf "%s/%s" .root.Values.global.imageRegistry .image -}}
{{- end -}}
{{- end }}

{{/*
The operator's own image: global.imageRegistry/image.repository:tag
*/}}
{{- define "kubemoot-operator.operatorImage" -}}
{{- include "kubemoot-operator.image" (dict "root" . "image" (printf "%s:%s" .Values.image.repository (include "kubemoot-operator.imageTag" .))) -}}
{{- end }}

{{/*
Image pull secrets: the chart-level imagePullSecrets plus global.imagePullSecrets (the
value the dashboard subchart also reads). Renders a YAML list, empty when none are set.
Usage: with (include "kubemoot-operator.pullSecrets" . | fromYamlArray)
*/}}
{{- define "kubemoot-operator.pullSecrets" -}}
{{- $global := (.Values.global | default dict).imagePullSecrets | default list -}}
{{- $all := concat (.Values.imagePullSecrets | default list) $global -}}
{{- if $all -}}
{{- toYaml ($all | uniq) -}}
{{- end -}}
{{- end }}

{{/*
The scheduling crew's name (scheduling-crew.yaml); the operator is told it too.
*/}}
{{- define "kubemoot-operator.schedulingCrew" -}}
kubemoot-scheduling
{{- end }}

{{/*
A Model object name for a catalog entry: the server name and the model, such as
ollama-gpu-qwen3-14b for qwen3:14b on ollama-gpu. Usage: include "..." (list serverName model)
*/}}
{{- define "kubemoot-operator.modelObjectName" -}}
{{- printf "%s-%s" (index . 0) (regexReplaceAll "[^a-z0-9-]+" (lower (index . 1)) "-") | trunc 63 | trimSuffix "-" -}}
{{- end }}

{{/*
A label map as "key=value,key=value", sorted by key, for the operator environment.
Usage: include "kubemoot-operator.labelList" $map
*/}}
{{- define "kubemoot-operator.labelList" -}}
{{- $out := list -}}
{{- range $k, $v := (. | default dict) -}}
{{- $out = append $out (printf "%s=%v" $k $v) -}}
{{- end -}}
{{- join "," $out -}}
{{- end }}

{{/*
One coordinator setting as "true" or "false": the value in coordinator.<key>, or the default when
the key is absent or null. A plain "default" would read an explicit false as unset.
Usage: include "kubemoot-operator.coordinatorFlag" (dict "root" . "key" "eventLog" "default" "true")
*/}}
{{- define "kubemoot-operator.coordinatorFlag" -}}
{{- $coordinator := .root.Values.coordinator | default dict -}}
{{- $value := index $coordinator .key -}}
{{- if kindIs "invalid" $value -}}
{{- .default -}}
{{- else -}}
{{- toString $value -}}
{{- end -}}
{{- end }}

{{/*
Whether each coordinator writes its decision log. On unless coordinator.eventLog is false.
*/}}
{{- define "kubemoot-operator.coordinatorEventLog" -}}
{{- include "kubemoot-operator.coordinatorFlag" (dict "root" . "key" "eventLog" "default" "true") -}}
{{- end }}

{{/*
Whether a restarted coordinator resumes its threads from the log. On unless coordinator.resume is
false. Resume rebuilds a thread from the decision log, so resume with the log off is refused.
*/}}
{{- define "kubemoot-operator.coordinatorResume" -}}
{{- $resume := include "kubemoot-operator.coordinatorFlag" (dict "root" . "key" "resume" "default" "true") -}}
{{- if and (eq $resume "true") (eq (include "kubemoot-operator.coordinatorEventLog" .) "false") -}}
{{- fail "coordinator.resume needs coordinator.eventLog: a coordinator resumes a thread from its decision log. Resume is on by default, so a release that sets coordinator.eventLog to false must also set coordinator.resume to false" -}}
{{- end -}}
{{- $resume -}}
{{- end }}

{{/*
Whether more than one coordinator replica may run, each owning the threads it holds a lease for.
Leases take a thread over through resume, so lease without resume is refused.
*/}}
{{- define "kubemoot-operator.coordinatorLease" -}}
{{- $lease := include "kubemoot-operator.coordinatorFlag" (dict "root" . "key" "lease" "default" "false") -}}
{{- if and (eq $lease "true") (eq (include "kubemoot-operator.coordinatorResume" .) "false") -}}
{{- fail "coordinator.lease needs coordinator.resume (and coordinator.eventLog): a replica takes a thread over by resuming it from its log" -}}
{{- end -}}
{{- $lease -}}
{{- end }}

{{/*
The oldest a thread's last logged event may be for a restarted coordinator to resume it: a Go
duration such as 30m or 1h30m. Empty or 0 turns the limit off and renders as "0". Anything else is refused.
*/}}
{{- define "kubemoot-operator.coordinatorResumeMaxAge" -}}
{{- $coordinator := .Values.coordinator | default dict -}}
{{- $age := toString ($coordinator.resumeMaxAge | default "") | trim -}}
{{- if or (eq $age "") (eq $age "0") -}}
0
{{- else if regexMatch "^([0-9]+(\\.[0-9]+)?(ns|us|ms|s|m|h))+$" $age -}}
{{- $age -}}
{{- else -}}
{{- fail (printf "coordinator.resumeMaxAge must be a duration such as 30m or 1h30m, or 0 for no limit, got %q" $age) -}}
{{- end -}}
{{- end }}

{{/*
The workspace query engine, none, sqlite or duckdb; any other value fails the render. It is
workspace.queryEngine, else the old artifacts.queryEngine, else sqlite.
*/}}
{{- define "kubemoot-operator.workspaceQueryEngine" -}}
{{- $engine := (.Values.workspace | default dict).queryEngine | default ((.Values.artifacts | default dict).queryEngine) | default "sqlite" -}}
{{- if not (has $engine (list "none" "sqlite" "duckdb")) -}}
{{- fail (printf "workspace.queryEngine must be none, sqlite or duckdb, got %q" $engine) -}}
{{- end -}}
{{- $engine -}}
{{- end }}

{{/*
The RAG query service engine, checked: go (the default) or python.
*/}}
{{- define "kubemoot-operator.queryServiceEngine" -}}
{{- $engine := (.Values.queryService | default dict).engine | default "go" -}}
{{- if not (has $engine (list "python" "go")) -}}
{{- fail (printf "queryService.engine must be go or python, got %q" $engine) -}}
{{- end -}}
{{- $engine -}}
{{- end }}

{{/*
The cluster-wide default workspace access, or empty when none is set. Any value but none, read,
write or readWrite fails the render.
*/}}
{{- define "kubemoot-operator.workspaceDefaultAccess" -}}
{{- $access := (.Values.workspace | default dict).defaultAccess | default "" -}}
{{- if and $access (not (has $access (list "none" "read" "write" "readWrite"))) -}}
{{- fail (printf "workspace.defaultAccess must be none, read, write or readWrite, got %q" $access) -}}
{{- end -}}
{{- $access -}}
{{- end }}

{{/*
Environment of a workload that dials NATS: the names every Kubemoot component reads the same
way (docs/operating/nats-connection.md). Pass the root context as "root"; pass "operator" true
for the operator, which also gets the names it hands on to the workloads it creates, and
"credSecret" for a workload that holds a user of its own (the Secret the operator made, with the
.creds file under the key nats.creds) and "inbox" for the reply prefix of that user. The operator
signs its own credential and holds no Secret for it.
*/}}
{{- define "kubemoot-operator.natsConnEnv" -}}
{{- $tls := (.root.Values.nats.tls | default dict) -}}
{{- if $tls.caSecret }}
- name: NATS_CA_FILE
  value: /etc/kubemoot/nats-conn/ca/ca.crt
{{- end }}
{{- if $tls.clientSecret }}
- name: NATS_CLIENT_CERT_FILE
  value: /etc/kubemoot/nats-conn/client/tls.crt
- name: NATS_CLIENT_KEY_FILE
  value: /etc/kubemoot/nats-conn/client/tls.key
{{- end }}
{{- if .credSecret }}
- name: NATS_CREDS_FILE
  value: /etc/kubemoot/nats-conn/auth/nats.creds
- name: NATS_INBOX_PREFIX
  value: {{ .inbox | quote }}
{{- end }}
{{- if .operator }}
{{- if $tls.caSecret }}
- name: KUBEMOOT_NATS_CA_SECRET
  value: {{ $tls.caSecret | quote }}
- name: KUBEMOOT_NATS_CA_KEY
  value: {{ $tls.caKey | default "ca.crt" | quote }}
{{- end }}
{{- if $tls.clientSecret }}
- name: KUBEMOOT_NATS_CLIENT_SECRET
  value: {{ $tls.clientSecret | quote }}
{{- end }}
{{- $b := (.root.Values.nats.bus | default dict) }}
- name: KUBEMOOT_BUS_DEFAULT_STORAGE_CAP
  value: {{ $b.defaultStorageCap | default "4GiB" | quote }}
{{- $d := (.root.Values.nats.streams.discuss | default dict) }}
- name: KUBEMOOT_BUS_DISCUSS_MAX_AGE
  value: {{ $d.maxAge | default "24h" | quote }}
- name: KUBEMOOT_BUS_DISCUSS_MAX_MESSAGES
  value: {{ $d.maxMessages | default 5000 | toString | quote }}
- name: KUBEMOOT_BUS_DISCUSS_MAX_BYTES
  value: {{ $d.maxBytes | default "128MiB" | toString | quote }}
{{- $st := (.root.Values.nats.stores | default dict) }}
- name: KUBEMOOT_BUS_WORKSPACE_MAX_BYTES
  value: {{ ($st.workspace | default dict).maxBytes | default "128MiB" | toString | quote }}
- name: KUBEMOOT_BUS_FITNESS_MAX_AGE
  value: {{ ($st.fitnessArtifacts | default dict).maxAge | default "168h" | quote }}
- name: KUBEMOOT_BUS_FITNESS_MAX_BYTES
  value: {{ ($st.fitnessArtifacts | default dict).maxBytes | default "64MiB" | toString | quote }}
- name: KUBEMOOT_PLACEMENT_LEASE_SECONDS
  value: {{ .root.Values.placementService.leaseSeconds | default 15 | toString | quote }}
{{- end }}
{{- end }}

{{/* The volume mounts of a container that dials NATS; pair with natsConnVolumes. Pass "root" and optionally "credSecret". */}}
{{- define "kubemoot-operator.natsConnMounts" -}}
{{- $tls := (.root.Values.nats.tls | default dict) -}}
{{- if $tls.caSecret }}
- name: nats-conn-ca
  mountPath: /etc/kubemoot/nats-conn/ca
  readOnly: true
{{- end }}
{{- if $tls.clientSecret }}
- name: nats-conn-client
  mountPath: /etc/kubemoot/nats-conn/client
  readOnly: true
{{- end }}
{{- if .credSecret }}
- name: nats-conn-auth
  mountPath: /etc/kubemoot/nats-conn/auth
  readOnly: true
{{- end }}
{{- end }}

{{/* The pod volumes behind natsConnMounts: the CA bundle, the client certificate, the user's credential. */}}
{{- define "kubemoot-operator.natsConnVolumes" -}}
{{- $tls := (.root.Values.nats.tls | default dict) -}}
{{- if $tls.caSecret }}
- name: nats-conn-ca
  secret:
    secretName: {{ $tls.caSecret | quote }}
    items:
      - key: {{ $tls.caKey | default "ca.crt" | quote }}
        path: ca.crt
{{- end }}
{{- if $tls.clientSecret }}
- name: nats-conn-client
  secret:
    secretName: {{ $tls.clientSecret | quote }}
{{- end }}
{{- if .credSecret }}
- name: nats-conn-auth
  secret:
    secretName: {{ .credSecret | quote }}
    items:
      - key: nats.creds
        path: nats.creds
{{- end }}
{{- end }}

{{/*
Renders a natsConn* helper's output indented for a list under a container or pod key, or
nothing when the helper rendered nothing. Pass "name" (the helper), "ctx" (what to pass it) and
"indent".
*/}}
{{- define "kubemoot-operator.natsConnBlock" -}}
{{- $out := include .name .ctx | trim -}}
{{- if $out }}
{{ $out | nindent (int .indent) }}
{{- end }}
{{- end }}

{{/*
GOMEMLIMIT in MiB for a Go container: goMemLimitPercent of the memory limit in its resources
map. Pass "root" and "resources" (the whole map, which may be empty). Fails the render unless
goMemLimitPercent is a whole number from 0 to 100. Renders nothing when the percent is 0 or
the limit is not a whole number of Mi or Gi, so a limit written any other way gets no GOMEMLIMIT
rather than a wrong one.
*/}}
{{- define "kubemoot-operator.goMemLimit" -}}
{{- $raw := toString .root.Values.goMemLimitPercent -}}
{{- if not (regexMatch "^[0-9]+$" $raw) -}}
{{- fail (printf "goMemLimitPercent must be a whole number from 0 to 100, got %q" $raw) -}}
{{- end -}}
{{- $pct := int $raw -}}
{{- if gt $pct 100 -}}
{{- fail (printf "goMemLimitPercent must be a whole number from 0 to 100, got %d" $pct) -}}
{{- end -}}
{{- $mem := toString (dig "limits" "memory" "" (.resources | default dict)) -}}
{{- if and (gt $pct 0) (regexMatch "^[0-9]+(Mi|Gi)$" $mem) -}}
{{- $n := int (regexFind "^[0-9]+" $mem) -}}
{{- if hasSuffix "Gi" $mem }}{{ $n = mul $n 1024 }}{{ end -}}
{{- printf "%dMiB" (div (mul $n $pct) 100) -}}
{{- end -}}
{{- end }}

{{/*
The GOMEMLIMIT list item for a Go container's env, indented by "indent" with a leading newline,
or nothing. Pass "root", "resources" (the container's whole resources map) and "indent".
*/}}
{{- define "kubemoot-operator.goMemLimitEnv" -}}
{{- $v := include "kubemoot-operator.goMemLimit" . -}}
{{- if $v -}}
{{- $pad := repeat (int .indent) " " -}}
{{- printf "\n%s- name: GOMEMLIMIT\n%s  value: %s" $pad $pad ($v | quote) -}}
{{- end -}}
{{- end }}

{{/*
The registrations of liaison.connectedAccounts.accounts as the JSON the liaison reads: the client
id, the path of the mounted client secret (never its value), the issuer, the allowed crews and the
longest lifetime.
*/}}
{{- define "kubemoot-operator.liaisonAccountsJSON" -}}
{{- $out := dict -}}
{{- range $name, $reg := .Values.liaison.connectedAccounts.accounts -}}
{{- $one := dict "clientId" $reg.clientId -}}
{{- if and $reg.clientSecret $reg.clientSecret.name -}}
{{- $_ := set $one "clientSecretFile" (printf "/etc/kubemoot/accounts/%s-client-secret" $name) -}}
{{- end -}}
{{- with $reg.issuer -}}{{- $_ := set $one "issuer" . -}}{{- end -}}
{{- with $reg.hosts -}}{{- $_ := set $one "hosts" . -}}{{- end -}}
{{- with $reg.allowedCrews -}}{{- $_ := set $one "allowedCrews" . -}}{{- end -}}
{{- with $reg.maxLifetimeHours -}}{{- $_ := set $one "maxLifetimeHours" . -}}{{- end -}}
{{- $_ := set $out $name $one -}}
{{- end -}}
{{- toJson $out -}}
{{- end }}

{{/*
The liaison's account broker Service, and the Secret the operator puts its serving certificate in.
*/}}
{{- define "kubemoot-operator.brokerService" -}}
{{- printf "%s-liaison-broker" (include "kubemoot-operator.fullname" .) -}}
{{- end }}

{{- define "kubemoot-operator.brokerTLSSecret" -}}
{{- printf "%s-tls" (include "kubemoot-operator.brokerService" .) -}}
{{- end }}

{{/*
The store settings every Moot's store shares, as a JSON object of the store's environment variables.
The operator adds what is a Moot's own (the namespace, whether it keeps data about people).
*/}}
{{- define "kubemoot-operator.mootStoreSettings" -}}
{{- $ms := .Values.mootStore -}}
{{- $s := dict "MOOT_STORE_BACKEND" $ms.backend "MOOT_STORE_PERSON_FACT_RETENTION" $ms.personFactRetention "MOOT_STORE_FACT_TTL" $ms.factTTL "MOOT_STORE_MAX_FACTS" ($ms.maxFacts | toString) "MOOT_STORE_MAX_PERSON_FACTS" ($ms.maxPersonFacts | toString) "MOOT_STORE_VECTOR_DIM" ($ms.vectorDim | toString) "MOOT_STORE_SWEEP_INTERVAL" $ms.sweepInterval -}}
{{- if $ms.conversationRetention }}{{- $_ := set $s "MOOT_STORE_CONVERSATION_RETENTION" $ms.conversationRetention -}}{{- end -}}
{{- $s | toJson -}}
{{- end }}

{{/*
The CloudNativePG vector store is rendered: asked for, and the cluster serves its API.
Prints "true" or nothing.
*/}}
{{- define "kubemoot-operator.cnpgVectorStore" -}}
{{- $vs := (.Values.kubemootConfig.vectorStore | default dict) -}}
{{- if and ($vs.cloudNativePG | default dict).enabled (.Capabilities.APIVersions.Has "postgresql.cnpg.io/v1/Cluster") -}}
true
{{- end -}}
{{- end }}

{{/* The name of the CloudNativePG Cluster that is the vector store. */}}
{{- define "kubemoot-operator.cnpgName" -}}
{{- (.Values.kubemootConfig.vectorStore.cloudNativePG).name | default "kubemoot-vectors" -}}
{{- end }}

{{/*
The ClusterRoles a CrewFitnessSuite may name in spec.sandboxReadRole, as a JSON list: the built-in view and
fitness.sandboxReadRoles. The single source: the bind right (fitness-fixtures-rbac.yaml) and the operator's
--fitness-sandbox-read-roles flag both render from it.
*/}}
{{- define "kubemoot-operator.fitnessReadRoles" -}}
{{- concat (list "view") (.Values.fitness.sandboxReadRoles | default list) | uniq | toJson -}}
{{- end }}

{{/*
The install mode: global.mode, "demo" (the default) or "production". It sets the group of defaults
documented in docs/operating/hardened-production-profile.md. A setting that holds an explicit value
(anything but null) keeps it in either mode. The key lives under global so the dashboard subchart
reads the same value.
*/}}
{{- define "kubemoot-operator.mode" -}}
{{- $m := (.Values.global).mode | default "demo" -}}
{{- if not (has $m (list "demo" "production")) -}}
{{- fail (printf "global.mode must be demo or production, got %q" $m) -}}
{{- end -}}
{{- $m -}}
{{- end }}

{{/*
A boolean setting that the mode decides unless it is set. Call with (list $ <explicit value> <demo> <production>).
Renders "true" or nothing. An explicit false wins over the mode, as an explicit true does.
*/}}
{{- define "kubemoot-operator.modeBool" -}}
{{- $root := index . 0 -}}
{{- $explicit := index . 1 -}}
{{- $mode := include "kubemoot-operator.mode" $root -}}
{{- $on := ternary (index . 3) (index . 2) (eq $mode "production") -}}
{{- if not (kindIs "invalid" $explicit) -}}{{- $on = $explicit -}}{{- end -}}
{{- if $on -}}true{{- end -}}
{{- end }}

{{/* The subjects access.subjects names, as RBAC subjects (apiGroup set for User and Group). */}}
{{- define "kubemoot-operator.accessSubjects" -}}
{{- range .Values.access.subjects }}
{{- if eq .kind "ServiceAccount" }}
- kind: ServiceAccount
  name: {{ required "access.subjects: a ServiceAccount needs a namespace" .name }}
  namespace: {{ required "access.subjects: a ServiceAccount needs a namespace" .namespace }}
{{- else }}
- apiGroup: rbac.authorization.k8s.io
  kind: {{ required "access.subjects: kind is User, Group or ServiceAccount" .kind }}
  name: {{ required "access.subjects: every subject needs a name" .name }}
{{- end }}
{{- end }}
{{- end }}

{{/*
The source ranges of the API server's service proxy: security.networkPolicies.controlPlaneCIDRs, plus
one single-address range for each API server address, which is security.networkPolicies.apiServerAddresses
or, when that is empty and discoverApiServer is on, the addresses in the "kubernetes" EndpointSlice of the
default namespace (empty when the render has no cluster access).
*/}}
{{- define "kubemoot-operator.controlPlaneCIDRs" -}}
{{- $np := .Values.security.networkPolicies -}}
{{- $addrs := $np.apiServerAddresses | default list -}}
{{- if and (not $addrs) $np.discoverApiServer -}}
{{- range $s := (lookup "discovery.k8s.io/v1" "EndpointSlice" "default" "").items | default list -}}
{{- if eq (index ($s.metadata.labels | default dict) "kubernetes.io/service-name") "kubernetes" -}}
{{- range $e := $s.endpoints | default list -}}{{- range $a := $e.addresses -}}{{- $addrs = append $addrs $a -}}{{- end -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $cidrs := $np.controlPlaneCIDRs | default list -}}
{{- range $a := $addrs -}}
{{- $cidrs = append $cidrs (printf "%s/%d" $a (ternary 128 32 (contains ":" $a))) -}}
{{- end -}}
{{- join "," (uniq $cidrs) -}}
{{- end }}
