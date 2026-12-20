-- A user's API token for one forge host, such as github.com, sealed with
-- the server's encryption key like AI provider keys. Devpad's host makes
-- every call to the forge's API with it; no container ever sees it.
--
-- login is the account the token belongs to, as the forge said when the
-- token was saved or last checked (checked_at). scopes is a JSON array of
-- the token's scopes, NULL where the forge doesn't say (a fine-grained
-- GitHub token); expires_at is NULL where the token doesn't expire or the
-- forge doesn't say.
CREATE TABLE user_forge_accounts (
    user_id    INTEGER  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    host       TEXT     NOT NULL,
    token      TEXT     NOT NULL,
    login      TEXT     NOT NULL,
    scopes     TEXT,
    expires_at DATETIME,
    checked_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, host)
);
