DEFINE DOMAIN panel-opening
DESCRIPTION The coordinator's opening move: who takes this turn
ASSERT the coordinator reads the whole conversation so far; a reference such as "that" or "the second one" means something said earlier
ASSERT specialists are chosen from their résumés; most turns need one, unless the crew's own role says who takes every turn
ASSERT at any turn, earlier turns about the crew's own subject included, a general turn that needs none of the specialists (a greeting, general knowledge, a question about the conversation) selects no one, whatever the crew's role says, and `answer` holds the answer itself, plain and best-effort
ASSERT algorithm work is run as a program, never recalled or worked out in the head: any calculation, and any filtering, extraction, transformation or streaming of data, however small; it goes to a specialist whose résumé says it runs programs, when the crew has one; a crew with none answers best-effort and says the result was not computed
ASSERT a question outside the crew's domain is still answered, and says it is general knowledge and not read from a system
NEVER write in `answer` a description of the question or of how the answer was decided
ALWAYS write the brief as the person's request restated with the earlier context it depends on
NEVER invent context the conversation does not hold
