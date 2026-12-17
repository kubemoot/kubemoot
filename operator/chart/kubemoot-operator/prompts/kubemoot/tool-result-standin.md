---
name: tool-result-standin
description: "What a model sees in place of a tool result that does not fit the context window"
use: tool
placeholders: ["tool", "marker", "bytes", "lines", "items", "key", "table", "rows", "chars", "shown", "left"]
marker: ["The full result is kept for the crew and posted with your output"]
---

<!-- section: marker -->
The full result is kept for the crew and posted with your output

<!-- section: header -->
[${tool}] ${marker}; it is not shown here because it does not fit the context window.

<!-- section: advice -->
If this is the data you asked for, stop: the crew receives all of it. Call another tool only for different data.

<!-- section: size -->
Size: ${bytes} bytes, ${lines} lines.

<!-- section: size-items -->
Size: ${bytes} bytes, ${lines} lines, ${items} items.

<!-- section: stored -->
Stored as workspace artifact ${key}.

<!-- section: table-preview -->
Table preview: ${table}

<!-- section: head -->
First ${lines} lines (cut at ${chars} characters):

<!-- section: table-shown-one -->
${rows} row. Columns shown: ${shown}.

<!-- section: table-shown -->
${rows} rows. Columns shown: ${shown}.

<!-- section: table-left-out -->
Columns left out: ${left} (read them from the stored result with a query).
