---
name: triage
description: "What the coordinator asks to pick the subcommittee from the agent resumes"
use: turn
placeholders: ["resumes_heading", "resumes", "history", "query", "technologies", "wisdom"]
marker: []
schema: triage.schema.json
---

<!-- section: prompt -->
Select which tooler agents should form the subcommittee for this discussion.

${resumes_heading}
${resumes}

${history}User question: "${query}"

Advisory:
- Technologies: ${technologies}
- Wisdom: ${wisdom}

Select agents whose tools or expertise match the question. Respond in JSON only, no markdown fences:
{"agents": [{"name": "agent-name", "confidence": 0.9, "reason": "Has tool X for topic Y"}], "overallConfidence": 0.85}

<!-- section: resumes -->
Available agent resumes:

<!-- section: resumes-preselected -->
Agent resumes (pre-selected by semantic relevance):
