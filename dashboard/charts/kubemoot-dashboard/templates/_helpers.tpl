{{/*
Expand the name of the chart.
*/}}
{{- define "kubemoot-dashboard.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "kubemoot-dashboard.fullname" -}}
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

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "kubemoot-dashboard.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "kubemoot-dashboard.labels" -}}
helm.sh/chart: {{ include "kubemoot-dashboard.chart" . }}
{{ include "kubemoot-dashboard.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: kubemoot
{{- end }}

{{/*
Selector labels
*/}}
{{- define "kubemoot-dashboard.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kubemoot-dashboard.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "kubemoot-dashboard.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "kubemoot-dashboard.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Get the image tag
*/}}
{{- define "kubemoot-dashboard.imageTag" -}}
{{- .Values.image.tag | default .Chart.AppVersion }}
{{- end }}

{{/*
Create the full image path. When global.imageRegistry is set (as it is when this chart
is the subchart of kubemoot-operator) it replaces image.registry and any path in
image.repository, so one global value points every Kubemoot image at a mirror.
*/}}
{{- define "kubemoot-dashboard.image" -}}
{{- $globalRegistry := (.Values.global | default dict).imageRegistry -}}
{{- if $globalRegistry -}}
{{- printf "%s/%s:%s" $globalRegistry (base .Values.image.repository) (include "kubemoot-dashboard.imageTag" .) -}}
{{- else -}}
{{- printf "%s/%s:%s" .Values.image.registry .Values.image.repository (include "kubemoot-dashboard.imageTag" .) -}}
{{- end -}}
{{- end }}

{{/*
Image pull secrets: imagePullSecrets plus global.imagePullSecrets. Renders a YAML list,
empty when none are set.
*/}}
{{- define "kubemoot-dashboard.pullSecrets" -}}
{{- $global := (.Values.global | default dict).imagePullSecrets | default list -}}
{{- $all := concat (.Values.imagePullSecrets | default list) $global -}}
{{- if $all -}}
{{- toYaml ($all | uniq) -}}
{{- end -}}
{{- end }}

{{/*
ClusterRole name. Defaults to <fullname>-reader when rbac.clusterRole.name is empty, so
two releases of this chart (or the operator chart's subchart and a standalone release)
never share a cluster-scoped name.
*/}}
{{- define "kubemoot-dashboard.clusterRoleName" -}}
{{- default (printf "%s-reader" (include "kubemoot-dashboard.fullname" .)) .Values.rbac.clusterRole.name -}}
{{- end }}

{{/*
Workshop instance (workshop.enabled): a second, read-only, namespace-scoped Deployment of
this same image. Its name is the dashboard's fullname plus "-workshop". Its pods carry a
different app.kubernetes.io/name, so the main Service never selects them and the
workshop Service never selects the main dashboard's pods.
*/}}
{{- define "kubemoot-dashboard.workshop.fullname" -}}
{{- printf "%s-workshop" (include "kubemoot-dashboard.fullname" . | trunc 54 | trimSuffix "-") -}}
{{- end }}

{{- define "kubemoot-dashboard.workshop.selectorLabels" -}}
app.kubernetes.io/name: {{ printf "%s-workshop" (include "kubemoot-dashboard.name" . | trunc 54 | trimSuffix "-") }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "kubemoot-dashboard.workshop.labels" -}}
helm.sh/chart: {{ include "kubemoot-dashboard.chart" . }}
{{ include "kubemoot-dashboard.workshop.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: kubemoot
app.kubernetes.io/component: dashboard-workshop
{{- end }}

{{/*
The NATS helpers below are a copy of the operator chart's natsConn* helpers: a subchart cannot call
its parent's templates. Keep the mount paths, volume names and variables in step with them; a Go test
in the operator (internal/natspod/chart_contract_test.go) fails when either drifts from the operator
package that builds the same pods.
*/}}

{{/*
The NATS connection options (nats.tls, nats.auth), checked: a credential Secret is a creds file, so the Secret and its
key go together.
*/}}
{{- define "kubemoot-dashboard.natsCheck" -}}
{{- $a := (.Values.nats.auth | default dict) -}}
{{- if or $a.userKey $a.passwordKey $a.tokenKey -}}
{{- fail "nats.auth.userKey, passwordKey and tokenKey are gone: the NATS server runs in operator mode and a component presents a creds file (nats.auth.credsKey)" -}}
{{- end -}}
{{- if and $a.secret (not $a.credsKey) -}}
{{- fail "nats.auth.secret needs nats.auth.credsKey, the key of the .creds file in it" -}}
{{- end -}}
{{- if and (not $a.secret) (or $a.credsKey $a.inboxPrefix) -}}
{{- fail "nats.auth keys need nats.auth.secret" -}}
{{- end -}}
{{- end }}

{{/* Environment the dashboard reads for NATS; the names every Kubemoot component reads. */}}
{{- define "kubemoot-dashboard.natsEnv" -}}
{{- include "kubemoot-dashboard.natsCheck" . -}}
{{- $tls := (.Values.nats.tls | default dict) -}}
{{- $a := (.Values.nats.auth | default dict) -}}
{{- with .Values.nats.url }}
- name: NATS_URL
  value: {{ . | quote }}
{{- end }}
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
{{- if $a.secret }}
{{- if $a.credsKey }}
- name: NATS_CREDS_FILE
  value: /etc/kubemoot/nats-conn/auth/nats.creds
{{- with $a.inboxPrefix }}
- name: NATS_INBOX_PREFIX
  value: {{ . | quote }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{- define "kubemoot-dashboard.natsMounts" -}}
{{- $tls := (.Values.nats.tls | default dict) -}}
{{- $a := (.Values.nats.auth | default dict) -}}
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
{{- if and $a.secret $a.credsKey }}
- name: nats-conn-auth
  mountPath: /etc/kubemoot/nats-conn/auth
  readOnly: true
{{- end }}
{{- end }}

{{- define "kubemoot-dashboard.natsVolumes" -}}
{{- $tls := (.Values.nats.tls | default dict) -}}
{{- $a := (.Values.nats.auth | default dict) -}}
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
{{- if and $a.secret $a.credsKey }}
- name: nats-conn-auth
  secret:
    secretName: {{ $a.secret | quote }}
    items:
      - key: {{ $a.credsKey | quote }}
        path: nats.creds
{{- end }}
{{- end }}

{{/*
OIDC sign-in proxy (auth.oidc.enabled): oauth2-proxy in front of the dashboard. Its name is the
dashboard's fullname plus "-oidc". Its pods carry a different app.kubernetes.io/name, so the
dashboard Service never selects them.
*/}}
{{- define "kubemoot-dashboard.oidc.fullname" -}}
{{- printf "%s-oidc" (include "kubemoot-dashboard.fullname" . | trunc 58 | trimSuffix "-") -}}
{{- end }}

{{- define "kubemoot-dashboard.oidc.selectorLabels" -}}
app.kubernetes.io/name: {{ printf "%s-oidc" (include "kubemoot-dashboard.name" . | trunc 58 | trimSuffix "-") }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "kubemoot-dashboard.oidc.labels" -}}
helm.sh/chart: {{ include "kubemoot-dashboard.chart" . }}
{{ include "kubemoot-dashboard.oidc.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: kubemoot
app.kubernetes.io/component: oidc-proxy
{{- end }}

{{/* The headless Service whose DNS answer is the proxy pods' addresses, which the dashboard trusts. */}}
{{- define "kubemoot-dashboard.oidc.podsName" -}}
{{- printf "%s-pods" (include "kubemoot-dashboard.oidc.fullname" . | trunc 57 | trimSuffix "-") -}}
{{- end }}

{{/* Where the proxy answers: auth.oidc.proxyPrefix, else the gateway path prefix plus /oauth2. */}}
{{- define "kubemoot-dashboard.oidc.proxyPrefix" -}}
{{- default (printf "%s/oauth2" (trimSuffix "/" .Values.gateway.pathPrefix)) .Values.auth.oidc.proxyPrefix -}}
{{- end }}

{{/* The Service the route sends people to: the proxy when auth.oidc.enabled, else the dashboard. */}}
{{- define "kubemoot-dashboard.frontServiceName" -}}
{{- if .Values.auth.oidc.enabled -}}{{ include "kubemoot-dashboard.oidc.fullname" . }}{{- else -}}{{ include "kubemoot-dashboard.fullname" . }}{{- end -}}
{{- end }}

{{/* The options auth.oidc needs, checked: the issuer, client id, redirect URL and the Secret you create. */}}
{{- define "kubemoot-dashboard.oidc.check" -}}
{{- $o := .Values.auth.oidc -}}
{{- if not $o.issuerUrl }}{{ fail "auth.oidc.issuerUrl is required when auth.oidc.enabled" }}{{ end -}}
{{- if not $o.clientId }}{{ fail "auth.oidc.clientId is required when auth.oidc.enabled" }}{{ end -}}
{{- if not $o.redirectUrl }}{{ fail "auth.oidc.redirectUrl is required when auth.oidc.enabled" }}{{ end -}}
{{- if not $o.existingSecret }}{{ fail "auth.oidc.existingSecret is required when auth.oidc.enabled: create a Secret with the keys client-secret and cookie-secret; the chart never holds them" }}{{ end -}}
{{- end }}

{{/* True when the dashboard accepts the proxy's bearer token: the chart's own proxy, or a proxy you run. */}}
{{- define "kubemoot-dashboard.trustedProxy" -}}
{{- if or .Values.auth.oidc.enabled .Values.auth.trustedProxy.enabled -}}true{{- end -}}
{{- end }}

{{/*
The ConfigMap holding the install CA's public certificates: the umbrella chart's
global.installCA.configMap when it sets one, else this chart's own value.
*/}}
{{- define "kubemoot-dashboard.installCAConfigMap" -}}
{{- $global := (.Values.global | default dict) -}}
{{- $fromGlobal := dig "installCA" "configMap" "" $global -}}
{{- $fromGlobal | default .Values.installCA.configMap -}}
{{- end }}

{{/*
The install mode: global.mode, "demo" (the default) or "production". The operator chart sets it once
for itself and this subchart. An explicit value of a setting that follows the mode wins over it.
*/}}
{{- define "kubemoot-dashboard.mode" -}}
{{- $m := (.Values.global).mode | default "demo" -}}
{{- if not (has $m (list "demo" "production")) -}}
{{- fail (printf "global.mode must be demo or production, got %q" $m) -}}
{{- end -}}
{{- $m -}}
{{- end }}

{{/*
A boolean setting the mode decides unless it is set: true in demo, false in production, and the explicit
value when there is one. Call with (list $ <explicit value>). Renders "true" or nothing.
*/}}
{{- define "kubemoot-dashboard.modeBool" -}}
{{- $on := eq (include "kubemoot-dashboard.mode" (index . 0)) "demo" -}}
{{- if not (kindIs "invalid" (index . 1)) -}}{{- $on = index . 1 -}}{{- end -}}
{{- if $on -}}true{{- end -}}
{{- end }}

{{/* Every Kubemoot kind the dashboard reads, by name: one list for the ClusterRole and the workshop role. */}}
{{- define "kubemoot-dashboard.kubemootKinds" -}}
- agents
- busaccesses
- crewarchetypes
- crewfitnesses
- crewfitnesssuites
- crews
- crewschedulingpolicies
- embeddingmodels
- kubemootconfigs
- mcpcatalogs
- mcpgateways
- mcpqualitypolicies
- mcpserverreports
- mcpservers
- models
- modelservers
- mootarchetypes
- moots
- notificationsinks
- promptmodules
- ragsources
- recruitments
- skills
{{- end }}

{{/*
The parts every dashboard Deployment needs, so the main and workshop instances cannot drift.
The root filesystem is read-only, so the server gets a writable /tmp.
*/}}
{{- define "kubemoot-dashboard.tmpMount" -}}
# The root filesystem is read-only, so /tmp is a small writable emptyDir.
- name: tmp
  mountPath: /tmp
{{- end }}

{{- define "kubemoot-dashboard.tmpVolume" -}}
- name: tmp
  emptyDir:
    sizeLimit: 64Mi
{{- end }}

{{/* The install CA's variable, mount and volume; each renders nothing without an install CA. */}}
{{- define "kubemoot-dashboard.installCAEnv" -}}
{{- if include "kubemoot-dashboard.installCAConfigMap" . -}}
# The install CA's public certificates. The dashboard calls the operator's report service
# over https and refuses a certificate this CA did not sign.
- name: KUBEMOOT_DASHBOARD_CA_FILE
  value: /etc/kubemoot/ca/ca.crt
{{- end -}}
{{- end }}

{{- define "kubemoot-dashboard.installCAMount" -}}
{{- if include "kubemoot-dashboard.installCAConfigMap" . -}}
- name: install-ca
  mountPath: /etc/kubemoot/ca
  readOnly: true
{{- end -}}
{{- end }}

{{- define "kubemoot-dashboard.installCAVolume" -}}
{{- if include "kubemoot-dashboard.installCAConfigMap" . -}}
# Published by the operator. Optional so a dashboard still starts before the operator has
# published it; a call over https with no CA yet fails instead of going unverified.
- name: install-ca
  configMap:
    name: {{ include "kubemoot-dashboard.installCAConfigMap" . }}
    optional: true
{{- end -}}
{{- end }}
