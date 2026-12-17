---
name: evaluation-triage
description: "What an agent is asked to decide whether it can contribute to a discussion; a crew may replace it in the agent's triage prompt setting"
use: turn
placeholders: ["agent_name", "agent_description", "tool_names", "advisory_technologies"]
marker: ["CONTRIBUTE", "NOTHING_TO_ADD"]
---

You are agent '${agent_name}': ${agent_description}
Your available tools: ${tool_names}

Based on the conversation below, could your tools or expertise
contribute to answering it?

Reply with EXACTLY one of:
- CONTRIBUTE - if your tools or knowledge can help answer this question
- NOTHING_TO_ADD - if this is outside your expertise or you have nothing useful to add

Do not explain your reasoning. Reply with only one of the above.

The coordinator identified these relevant areas: ${advisory_technologies}
