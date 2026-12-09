#!/usr/bin/env bash
# Rule: nats-is-the-bus
# ADL: NEVER [nats-is-the-bus] a component messages, queues or keeps shared state through anything but NATS (JetStream and KV)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_dep_hits and arch_read_production_code and arch_read_chart_files (grep over their lines), judged with grep and awk.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init nats-is-the-bus "${1:-}"

# The other brokers and caches, met by a module, package, artifact or image name (comments are dropped by the readers).
other='(kafka|rabbitmq|amqp|(^|[^a-z0-9])(io|aio)?redis([^a-z]|$)|valkey|jedis|lettuce|memcached?|mqtt|paho|mosquitto|emqx|pulsar|activemq|artemis|zeromq|jeromq|redpanda|zookeeper|(google|gcp)[-_./a-z]*pubsub|pubsub_v1|(^|[^a-z0-9])(jms|zmq|pyzmq|sqs|sns|nsq|pika|kombu|kazoo)([^a-z]|$))'
# An import in any form: an import, from or require word, or a quoted Go import path on a line of its own, with or without an alias.
importing='(^|[^a-z0-9_])(import|from|require)([^a-z0-9_]|$)|:[0-9]+:[[:space:]]*([A-Za-z_.][A-Za-z0-9_.]*[[:space:]]+)?"[^"]+"[[:space:]]*,?[[:space:]]*$'

report() { # <case> <hits>: one finding per line
  local c="$1" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${c}" "${line}"
  done <<<"$2"
}

# nats-is-the-bus/nothing-read: a tree with no dependency file, or with no Chart.yaml, fails here and the cases that need them are not judged.
have_deps=1 have_chart=1
[ -n "$(arch_dep_files)" ] || { have_deps=0; arch_fail nothing-read "no dependency file found, so nothing was checked"; }
[ -n "$(_arch_find -name Chart.yaml)" ] || { have_chart=0; arch_fail nothing-read "no Chart.yaml found, so nothing was checked"; }

# nats-is-the-bus/dependency. NATS clients are allowed everywhere (nats-is-the-bus/nats-clients): the pattern never names them.
if [ "${have_deps}" -eq 1 ]; then
  report dependency "$(arch_dep_hits "${other}")"
fi

# nats-is-the-bus/import. Comments and test files are not read (nats-is-the-bus/comments-not-read, nats-is-the-bus/tests-not-read).
if code="$(arch_read_production_code "${other}")"; then
  report import "$(grep -E "${importing}" <<<"${code}" || true)"
else
  arch_fail nothing-read "no production code found, so nothing was checked"
fi

# nats-is-the-bus/chart-image: the templates and values of a chart; Chart.yaml is the case below.
if [ "${have_chart}" -eq 1 ]; then
  charts="$(arch_read_chart_files "${other}")"
  report chart-image "$(grep -vE '/Chart\.yaml:' <<<"${charts}" || true)"
  # nats-is-the-bus/chart-dependency: a dependency name, or its alias or condition.
  report chart-dependency "$(grep -E '/Chart\.yaml:[0-9]+:.*(name|alias|condition)[[:space:]]*:' <<<"${charts}" || true)"
fi
arch_done
