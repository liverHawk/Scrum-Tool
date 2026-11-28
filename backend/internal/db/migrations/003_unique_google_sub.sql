-- One user per Google account. Partial, because password-era rows keep google_sub = ''.
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_google_sub ON users(google_sub) WHERE google_sub <> '';
