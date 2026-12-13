-- The commit of a task's branch its sandbox's checkout had every commit of
-- as the agent's current round started, where commits had come to the
-- branch since the agent's last round, as ones devpad brought in from its
-- pull request: the round may then rewrite the branch, as a rebase does,
-- over that commit. Empty where none came, or the checkout couldn't catch
-- up with them, whose round only moves the branch forward.
ALTER TABLE tasks ADD COLUMN caught_up_sha TEXT NOT NULL DEFAULT '';
