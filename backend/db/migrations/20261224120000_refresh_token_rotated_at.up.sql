-- When a refresh token was replaced by its successor. NULL for a live token,
-- for one ended any other way, and for every row revoked before this column.
ALTER TABLE refresh_tokens ADD COLUMN rotated_at TIMESTAMPTZ;
