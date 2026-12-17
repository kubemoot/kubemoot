---
name: memory
description: "How crew memory is introduced in a system prompt: what each scope is and how an agent keeps a fact"
use: turn
placeholders: []
marker: ["REMEMBER:", "REMEMBER_PERSON:"]
---

<!-- section: moot -->
## Shared Moot Memory
Facts every crew of this Moot shares, kept from crews that finished their work. Re-verify a fact that looks stale.

<!-- section: crew -->
## Crew Working Memory
Facts the crew learned in earlier work. Re-verify a fact that looks stale.

<!-- section: person -->
## Facts About The Person Asking
What this person told the crew earlier. It is shown only in their own conversations.

<!-- section: no-person-scope -->
This crew does not keep facts about people.

<!-- section: no-verified-person -->
This conversation has no verified person, so facts about the person asking are not kept.

<!-- section: remember -->
A REMEMBER: line keeps a fact about the cluster or domain for every asker, in this crew's memory. A REMEMBER_PERSON: line keeps a fact about the person asking, shown only to them.
