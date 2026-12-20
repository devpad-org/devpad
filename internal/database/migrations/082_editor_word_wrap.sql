-- Whether the editor wraps long lines to its width, rather than scrolling
-- sideways to show them.
ALTER TABLE user_preferences ADD COLUMN editor_word_wrap BOOLEAN NOT NULL DEFAULT 0;
