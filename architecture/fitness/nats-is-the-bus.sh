#!/usr/bin/env bash
# Rule: nats-is-the-bus
# ADL: NEVER [nats-is-the-bus] a component messages, queues or keeps shared state through anything but NATS (JetStream and KV): no dependency file or production import names another broker, pub/sub or cache client (Kafka, RabbitMQ or AMQP, Redis or Valkey, MQTT, Pulsar, ActiveMQ or JMS, ZeroMQ, Google Pub/Sub, SQS or SNS, NSQ), and no chart names one as an image or a dependency; KNOWN VIOLATION: two API fields still offer Redis, the Agent memory type (spec.memory.type redis) and the MCPGateway ContextForge redisURL, and the Redis lines of their two CRD files are the named exceptions until the fields are removed
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the dependency files, the production imports and the chart files (no depguard: one script covers Go, Java, Kotlin, Python, TypeScript and charts).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init nats-is-the-bus "${1:-}"
# Names of other brokers and cache clients, as they appear in a module path, an artifact id or an image name.
other='kafka|rabbitmq|amqp|redis|valkey|mqtt|paho|pulsar|activemq|artemis|zeromq|jeromq|cloud\.google\.com/go/pubsub|google-cloud-pubsub|cloud\.pubsub|memcache|lettuce|jedis|ioredis|kafkajs|nsqio|service/(sqs|sns)|awssdk.*(sqs|sns)|\bpika\b|\bjms\b'
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "a dependency file names a broker or cache other than NATS: ${hit}"
done < <(arch_dep_hits "${other}")
# An import, in any form: a static import or from line, a Go quoted path with or without an alias, a require( or a dynamic import(.
imports="$(arch_scan "^[[:space:]]*(import|from)[[:space:]].*(${other})|^[[:space:]]*([a-z_.]+[[:space:]]+)?\"[^\"]*(${other})[^\"]*\"[[:space:]]*\$|(require|import)\\(.*(${other})" '' drop '*.go' '*.java' '*.kt' '*.py' '*.ts' '*.svelte' '*.js')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "imports a broker or cache client other than NATS: ${line}"
done <<<"${imports}"
# The named exception: the Redis lines of the two CRD files whose API still offers it (the Agent memory type and the ContextForge redisURL).
known='/crds/kubemoot\.ai_(agents|mcpgateways)\.yaml:[0-9]+:.*[Rr]edis'
# Charts: every line of a chart's YAML (its Chart.yaml dependencies, alias and condition included, its templates and its values).
charts="$(find . \( -name node_modules -o -name .git -o -path ./architecture \) -prune -o -type f -name Chart.yaml -print | sort)"
if [ -z "${charts}" ]; then
  arch_fail "no Chart.yaml found, so the charts cannot be checked"
else
  while IFS= read -r chart; do
    dir="$(dirname "${chart}")"
    while IFS= read -r hit; do
      [ -n "${hit}" ] && arch_fail "a chart names a broker or cache other than NATS: ${hit}"
    done < <(grep -rniE "${other}|rabbit|mosquitto|emqx|redpanda|zookeeper" "${dir}" --include='*.yaml' --include='*.tpl' --include='*.yml' | grep -vE '^[^:]+:[0-9]+:[[:space:]]*#' | grep -vE "${known}" || true)
  done <<<"${charts}"
fi
arch_done
