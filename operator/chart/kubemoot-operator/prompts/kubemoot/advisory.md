---
name: advisory
description: "What the coordinator asks for a brief advisory when selecting a subcommittee by reasoning failed"
use: turn
placeholders: ["history", "query"]
marker: []
schema: advisory.schema.json
---

Given this user query provide a brief advisory.

Questions may span multiple layers — this is normal, not ambiguous. Include all relevant layers so every tooler can contribute their piece.

If this is a follow-up question that references prior answers, expand the technologies list to include ALL domains touched by the full conversation.

${history}User query: "${query}"

Respond in JSON only, no markdown fences:
{"technologies": ["tech1", "tech2"], "layers": ["layer1", "layer2"], "wisdom": "Brief advisory explaining how layers relate"}
