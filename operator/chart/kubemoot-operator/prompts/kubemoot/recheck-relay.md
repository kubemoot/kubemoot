---
name: recheck-relay
description: "What the coordinator relays to an agent: a question, an answer, or a concern; the quoted text is data from another agent"
use: turn
placeholders: ["target", "asker", "quoted", "owner"]
marker: []
---

<!-- section: relayed -->
@${target}, ${asker} asks:
${quoted}

<!-- section: answered -->
@${asker}, ${target} rechecked in answer to your question. Its revised finding:
${quoted}

<!-- section: reengaged -->
@${owner}, ${asker} raised a concern that touches a domain you declare:
${quoted}
