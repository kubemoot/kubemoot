---
name: subcommittee-selection
description: "What the coordinator asks to select the subcommittee and write its brief in one call; the methodology is in the coordinator's own prompt"
use: turn
placeholders: ["resumes", "history", "query", "shape"]
marker: []
schema: subcommittee-selection.schema.json
---

<!-- section: prompt -->
Available crew (capability catalog; toolers gather data, [analyst] agents cross-check in review):
${resumes}

${history}User question: "${query}"

Follow your instructions and respond with one JSON object, no markdown fences:
${shape}

<!-- section: shape -->
{"selected": [agent names], "answer": "the reply to the person, only when selected is empty", "brief": "...", "memberTasks": {agent name: its task}, "technologies": [...]}

<!-- section: shape-skills -->
{"selected": [agent names], "answer": "the reply to the person, only when selected is empty", "brief": "...", "memberTasks": {agent name: its task}, "technologies": [...], "skills": [skill names or empty]}

<!-- section: no-other-agents -->
(none: you are the only member of this crew)
