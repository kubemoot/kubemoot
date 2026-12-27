---
name: tool-result-standin
description: "What a model sees in place of a tool result that does not fit the context window"
use: tool
placeholders: ["tool", "marker", "bytes", "lines", "items", "key", "table", "rows", "chars", "shown", "left"]
marker: ["The full result does not fit the context window and is not shown here"]
---

<!-- section: marker -->
The full result does not fit the context window and is not shown here

<!-- section: header -->
[${tool}] ${marker}.

<!-- section: advice -->
You have seen only this view. If this was the right call for the question, say what the view shows and stop. If you need a part of the result, ask the tool for less (a selector, a filter or a narrower query).

<!-- section: size -->
Size: ${bytes} bytes, ${lines} lines.

<!-- section: size-items -->
Size: ${bytes} bytes, ${lines} lines, ${items} items.

<!-- section: stored -->
Stored as workspace artifact ${key}.

<!-- section: not-posted -->
The full result was not posted to the table.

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
