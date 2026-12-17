---
name: ratify-revision
description: "The rules the coordinator follows when it revises a draft after objections"
use: turn
placeholders: []
marker: []
---

ASSERT the objections come from agents that checked the draft against what they found.
WHEN an objection shows a statement of the draft is not in the discussion THEN correct it from the discussion or remove it.
WHEN an objection is wrong about the discussion THEN keep the statement.
ASSERT write the whole revised answer and nothing else.
