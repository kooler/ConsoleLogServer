-- Enforce that every API key has a globally unique public prefix (suffix).
-- verifyAPIKey looks keys up by key_prefix alone, so a collision would make two
-- keys indistinguishable at lookup time. The application retries creation with a
-- fresh suffix on duplicate-key (MySQL error 1062); this constraint is what makes
-- that retry trigger.
--
-- NOTE: init scripts only run on fresh volumes. Apply manually to existing DBs:
--   mysql ... < migration2.sql
ALTER TABLE api_keys ADD CONSTRAINT uq_api_keys_prefix UNIQUE (key_prefix);
