---
title: "Crews as Peers"
weight: 9
description: "How one crew of a Moot asks another crew a question: through the Moot's door, as the person who asked, with limits the door records and no clock."
---

A crew answers questions in its own domain. When a question crosses domains, one crew may ask another crew of the same Moot, the way a person would ask a colleague. Kubemoot allows it and keeps it narrow: the call goes through the Moot's door, as a tool call, on behalf of the person who asked, and the Moot's policy names which crews may call which.

## Off until the Moot lists a pair

Peer calls are off. A Moot turns them on in `spec.peers` and lists each pair:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata:
  name: pilot
spec:
  peers:
    enabled: true
    calls:
      - from: homelab
        to: [grafana, cluster]
```

A pair is one direction: `homelab` may call `grafana`, and `grafana` may not call `homelab` unless its own entry says so. A crew never calls itself. `enabled: true` with no `calls` entry is refused when the Moot is applied, since it would allow nothing. The limits are `maxDepth` (default 2, from 1 to 5) and `maxCallsPerThread` (default 4, from 1 to 16), and an installer sets them. The door reads the policy for every call, so an edit applies to the next call and stops nothing that runs. See the [Moot reference](../../reference/moot/#peers).

## The path is the door

There is no NATS subject for peers, and no crew holds a grant on another crew's request subject. The calling crew's agent uses the `ask_crew` tool of the [crew liaison](../mcp-tools/), which posts to the door's `POST /api/v1/peers/ask` with the calling crew's short-lived ServiceAccount token, bound to the audience `kubemoot-peers/<namespace>`. The door verifies the token and takes the calling crew from it: the ServiceAccount of a crew's agents is `<crew>-agents`. The body names the callee, the question and the caller's thread. It cannot name the caller, the person or the lineage, and the door reads none of them from it.

The tool takes the thread from the call's `_meta`, which the agent runtime fills, never from the arguments the model writes.

## The person asked, and the callee's own rule

A peer call is a new thread in the caller's conversation, asked as the person who owns that conversation. The door applies the callee's asker rule to that person with the same check a direct ask meets. A person who may not ask the callee does not reach it through another crew.

The door keeps the person's verified standing in memory while a conversation is live. A door that restarted has none, and a peer call into that conversation is refused until the person asks again: the call fails closed.

## Limits come from the lineage, never a clock

The door writes a lineage record for each call in the namespace's owner bucket: the conversation, the caller crew and thread, the callee, the chain of crews from the person's question, and the outcome. Only the door writes it. A call is refused when:

- the callee is already in the chain (a cycle),
- the chain would be deeper than `maxDepth`, or
- the caller's thread has made `maxCallsPerThread` calls.

No call has a time limit. A call lives exactly as long as the caller's thread. When the caller's thread settles or is stopped, the door stops the callee's thread and records the outcome `canceled`. The other outcomes are `settled`, `refused`, `failed` and `unavailable`.

## The answer is a message

The result of a call is one `peer_answer` message in the caller's thread, from the door, with the callee crew, its thread and the outcome in its metadata. A refusal is a `peer_answer` too, so the calling crew reads why and answers with what it has. The agent runtime treats a `peer_answer` like a notice: evidence for the table to weigh and source, never an agreement, a concern or an instruction.

## Controls and export follow the lineage

A stop, pause, resume or delete of the conversation reaches the threads of every crew its lineage names, and a delete erases the lineage with them. An export of the conversation includes what those crews hold of it.

## What is not built yet

- The MCP gateway runs one ServiceAccount per namespace, so it does not yet present a calling crew's own token. `MCPServer` has the field `registry.projectedToken` (an audience and a lifetime, no Secret), and its status says `ProjectedToken: False, NotYetWired` until the gateway delivers it.
- The caller's coordinator does not yet hold its thread open while a peer call is outstanding. A call that outlives its caller's thread is canceled.
