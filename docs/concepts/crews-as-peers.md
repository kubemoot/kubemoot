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

Peers have no NATS subject of their own, and no crew holds a grant on another crew's request subject. The calling crew's agent uses the `ask_crew` tool of the [crew liaison](../mcp-tools/), which posts to the door's `POST /api/v1/peers/ask` with the calling crew's short-lived ServiceAccount token, bound to the audience `kubemoot-peers/<namespace>`. The door verifies the token and takes the calling crew from it: the ServiceAccount of a crew's agents is `<crew>-agents`. The body names the callee, the question, the caller's thread and the conversation of that thread. It cannot name the caller, the person or the lineage, and the door reads none of them from it. The door refuses a thread that is not in the conversation the body names, so a call cannot borrow the thread of another conversation; a pod that holds the crew's token and calls the door itself can still name any thread of its own crew, which only a different principal could prove it did not.

The tool takes the thread and the conversation from the call's `_meta`, which the agent runtime fills, never from the arguments the model writes.

The agent holds the token as a projected ServiceAccount token mounted for the audience of an `MCPServer` that sets `registry.projectedToken`, and presents it to the MCP gateway on each tool call in the header `X-Kubemoot-Crew-Token`. The gateway sends it on, as the `Authorization` bearer of a session of its own, only to a server registered for it, and a call to such a server that carries none is refused without an upstream call. The liaison does not verify the token: it recognizes the audience, lets a caller that presents it reach `ask_crew` and no other tool, and passes the token to the door of the namespace the audience names, which verifies it. The header is read on both paths a tool call can take into the gateway, the MCP endpoint (which the tool gateway proxy forwards to) and the REST route. The proxy's policy sets only the caller header and removes none, so the crew header passes through it.

## The person asked, and the callee's own rule

A peer call is a new thread in the caller's conversation, asked as the person who owns that conversation. The door applies the callee's asker rule to that person with the same check a direct ask meets. A person who may not ask the callee does not reach it through another crew.

The door keeps the person's standing while a conversation has an open thread, so a peer call is made for the same person a direct ask would be. While the door runs it holds who asked in memory, at most 4096 conversations at once, with the identity it verified. It also writes a record to the Moot's owner bucket, beside the owner and lineage records, one for each crew the person asked in the conversation. The record holds the principal hash the owner record already holds, whether the conversation is incognito, and when the token the person asked with expires, and nothing else about the person: no issuer, subject, groups or credential, and no question. An incognito conversation keeps its standing and nothing else is written.

The record ends with the crew's threads of the conversation. The door deletes it when the last of them has closed, read from the close message and not from a timer, and when the conversation is erased, which also drops the door's memory of the person. A question admitted while an earlier thread closes keeps the standing alive. A record whose thread is closed or missing is ignored and removed, as is a record that names another person than the owner record. A door that cannot read its records refuses the call, and never takes a conversation for an ordinary one.

While the door runs, an expired token is checked again: the door asks whether the person may still use the crew they asked, and a person whose access was revoked is refused and their standing removed.

A door that restarts reads the records again and goes on with the calls in flight. It holds only the hash and the expiry, so it cannot check the person's access, and a resumed standing never does less than a live one. On a door that verifies callers, the Moot's use check runs for the person on every callee and needs their identity, so a resumed call reaches a callee only when that callee checks no one: the call is refused and the person asks again, which brings a fresh token and is checked in full. A door that verifies no one resumes the call as it was. The same holds for a conversation whose live standing was dropped from the door's memory. A resumed standing is trusted only until the stored expiry. From the expiry on, or when the record names none, the door refuses the call and removes the record. A door with no records refuses the call until the person asks again.

A conversation asked incognito is incognito on the callee: the door carries the flag onto the callee's request. The door also gives the callee's request no person assertion, so the callee's runtime has no person scope in the Moot's store and reads and writes nothing about the person in memory. The call's lineage record holds crew names, thread ids and depth, and no person.

## Limits come from the lineage, never a clock

The door writes a lineage record for each call in the namespace's owner bucket: the conversation, the caller crew and thread, the callee, the chain of crews from the person's question, and the outcome. Only the door writes it. A call is refused when:

- the callee is already in the chain (a cycle),
- the chain would be deeper than `maxDepth`, or
- the caller's thread has made `maxCallsPerThread` calls.

The door claims each call's slot by creating its record in the bucket, which fails when the slot exists, so calls made at the same moment from one thread admit exactly `maxCallsPerThread` of them, whatever the number of door replicas.

No call has a time limit. A call lives exactly as long as the caller's thread. When the caller's thread settles or is stopped, the door records that a stop was requested and asks the callee's thread to stop, and records the outcome `canceled` once the callee's thread has closed. A call whose callee never started its thread has its question taken out of the callee's request queue by the caller's close message, so the callee never starts it, and the call is canceled at once. A question the callee's coordinator already took cannot be taken back: the call waits for the callee's thread to begin, stops it there, and ends canceled. A restarted door finishes a stop its record says was requested. The other outcomes are `settled`, `refused`, `failed` and `unavailable`.

## The answer is a message

The result of a call is one `peer_answer` message in the caller's thread, from the door, with the callee crew, its thread and the outcome in its metadata. A refusal is a `peer_answer` too, so the calling crew reads why and answers with what it has. The agent runtime treats a `peer_answer` like a notice: evidence for the table to weigh and source, never an agreement, a concern or an instruction.

The caller's coordinator does not settle its thread while a call it made has no outcome. The door puts a `peer_answer` with the outcome `calling` into the thread when it admits a call, and another with the same `requestId` when the call ends. The hold ends on that second message, whether an answer, a refusal or unavailable, or when a person stops the turn. It has no timer. The `calling` message is no evidence and is not shown to the table. A call whose callee has not begun a thread ends as `unavailable` when the callee crew stops being served or ready: the door watches the namespace's Crews and reads the callee again at each change, so the hold ends on the crew's state and not on a time. The door's role therefore holds `watch` on Crews.

## Controls and export follow the lineage

A stop, pause, resume or delete of the conversation reaches the threads of every crew its lineage names, and a delete erases the lineage with them. An export of the conversation includes what those crews hold of it.
