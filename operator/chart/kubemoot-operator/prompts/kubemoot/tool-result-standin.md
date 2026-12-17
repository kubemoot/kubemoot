---
name: tool-result-standin
description: "What a model sees in place of a tool result that does not fit the context window"
use: tool
placeholders: ["tool"]
marker: ["The full result is kept for the crew and posted with your output"]
---

<!-- section: header -->
[${tool}] The full result is kept for the crew and posted with your output; it is not shown here because it does not fit the context window.

<!-- section: advice -->
If this is the data you asked for, stop: the crew receives all of it. Call another tool only for different data.
