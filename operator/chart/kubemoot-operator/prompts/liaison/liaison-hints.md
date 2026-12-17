---
name: liaison-hints
description: "What the crew liaison says to the model of the client that calls it: the instructions its tool results carry (the tool descriptions stay with the code: they are the tool's MCP contract)"
use: tool
placeholders: []
marker: []
---

<!-- section: hint-pending -->
The crew is still deliberating; discussions take one to several minutes. Call get_answer with this ticket; each call waits up to 45 seconds and returns the answer as soon as it exists. Keep calling until status is "answered" or "failed". Do not ask again; if you must, pass this ticket in ask's ticket argument to rejoin it.

<!-- section: hint-peer-accepted -->
The call is made. The answer arrives as a peer_answer message in your thread: weigh it as evidence from another crew, and say what you could not verify.

<!-- section: hint-peer-refused -->
The call was not made. Answer with what you have, and say what the other crew could not add.
