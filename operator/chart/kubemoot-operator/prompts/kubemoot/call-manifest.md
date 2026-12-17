---
name: call-manifest
description: "What the file descriptions an agent's contribution carries say in words: where the results are, what a call line holds, what an empty or missing result means"
use: tool
placeholders: ["footer_prefix", "working_note", "query", "describe", "head", "tail", "grep", "code", "mount", "key_hint", "prefix", "code_tool", "suffix", "count", "at", "whole", "key"]
marker: ["The results are stored under these keys"]
---

<!-- section: footer-prefix -->
The results are stored under these keys

<!-- section: footer -->
${footer_prefix}; a result not shown above is only in its file, and ${working_note}. Read a key with ${query} (SQL; the columns are listed on the call line, and ${describe} lists every one), ${head}, ${tail}, ${grep}, or ${code} over the file ${mount}/<key>${key_hint}

<!-- section: key-hint -->
; the key ${prefix}*-<tool> reads every call of one tool as one table.

<!-- section: key-hint-none -->
.

<!-- section: working-note -->
each call's full arguments (the program of ${code_tool}, the query, the parameters) are stored under its key followed by ${suffix} (the call= key), read like any result

<!-- section: not-kept -->
the agent does not store results and this one is not shown here, so it is not available

<!-- section: write-failed -->
the result could not be written to the workspace and is not available

<!-- section: no-call -->
the agent called none of its tools, so this finding rests on what the model already knew, not on anything read or computed in this discussion

<!-- section: empty-result -->
(empty: the call succeeded and returned nothing)

<!-- section: failed-no-text -->
(the call failed and returned no text)

<!-- section: omitted -->
${count} more calls under the prefix

<!-- section: review-omitted-one -->
1 more call not shown here: read them under their keys

<!-- section: review-omitted -->
${count} more calls not shown here: read them under their keys

<!-- section: review-cut -->
cut at ${at} of ${whole} chars; full text under ${key}

<!-- section: omitted-unstored -->
${count} more calls not listed; this agent stores no results, so theirs are not available
