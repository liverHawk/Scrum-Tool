-- Comments and history are ordered (and now paged) by their created_at strings. New rows are written
-- with nanoseconds ("...:05.123456789Z"), older ones with seconds ("...:05Z"); since '.' < 'Z', a newer
-- row sorted before an older one from the same second. Bring the old rows to the fixed-width format.
UPDATE comments SET created_at = SUBSTR(created_at, 1, 19) || '.000000000Z' WHERE LENGTH(created_at) = 20;
UPDATE issue_history SET created_at = SUBSTR(created_at, 1, 19) || '.000000000Z' WHERE LENGTH(created_at) = 20;
