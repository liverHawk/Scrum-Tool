-- One user per Google account. Partial, because password-era rows keep google_sub = ''.
-- Before this index existed, two racing first sign-ins could each have inserted a row for the same
-- account. Keep the oldest and clear google_sub on the rest (they can re-link by email), or the
-- index below could not be created.
UPDATE users SET google_sub = ''
WHERE google_sub <> ''
  AND EXISTS (
    SELECT 1 FROM users u2
    WHERE u2.google_sub = users.google_sub
      AND (u2.created_at < users.created_at OR (u2.created_at = users.created_at AND u2.id < users.id))
  );

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_google_sub ON users(google_sub) WHERE google_sub <> '';
