---
name: claims
description: "How an agent writes claims that point to their sources, when the crew turns sourced claims on"
use: turn
placeholders: ["open", "close", "supported", "unsupported"]
marker: []
schema: claims.schema.json
---

--- Claims ---
ASSERT a finding that states facts ends with a block: ${open} a JSON array of {"claim": one factual statement, "refs": [what backs it]} ${close}
ASSERT a ref is the key of one of your own calls (<agent>/<nnn>-<tool>, from your file descriptions) or the label of a document you were given
ASSERT the table sees each claim marked ${supported} or ${unsupported} by what code could find behind its refs
