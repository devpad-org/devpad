-- A notice is a user turn devpad wrote to the model in the middle of a run,
-- such as that its sub-agents are still running, rather than one the user
-- sent. The model reads it like any other user turn; the panel shows it as
-- devpad's.
ALTER TABLE ai_turns ADD COLUMN notice INTEGER NOT NULL DEFAULT 0;
