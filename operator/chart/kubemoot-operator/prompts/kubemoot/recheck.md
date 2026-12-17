---
name: recheck
description: "The end of the message an agent answers when another agent asks it a question about its finding"
use: turn
placeholders: ["asker"]
marker: ["[RECHECK]"]
---

[RECHECK] ${asker} asked you the question above about your finding. Run your assessment again with your tools, answer the question in your reply, and record your verdict with the signal tool. Your reply replaces your earlier finding.
