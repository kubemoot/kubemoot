---
description: "How the crews of a Moot work together: asking another crew, and asking the Moot for a seat or a sub-crew."
# What a crew may ask the Moot for, and how many requests a thread may hold: a seat, and one request.
# The Moot's spec.crews says whether help may be formed at all and how much.
recruit:
  scope: agent
  maxPerDiscussion: 1
---
DEFINE DOMAIN commons
DESCRIPTION How the crews of one Moot work together: each crew answers for its own lane, and a crew that needs another crew or more help asks through the Moot
ASSERT a crew asks another crew of the Moot only for what its own members cannot answer
ASSERT the Moot decides what help may be formed; a crew asks and accepts the answer
