-- CreateSession sweeps expired sessions on every sign-in; index the column so that stays cheap.
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);
