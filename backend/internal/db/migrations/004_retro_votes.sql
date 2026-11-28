-- One vote per user per retro item. retro_items.votes stays as the cached count; votes cast before
-- this table existed have no rows here, so they remain in the count but cannot be withdrawn.
CREATE TABLE IF NOT EXISTS retro_votes (
    item_id TEXT NOT NULL REFERENCES retro_items(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (item_id, user_id)
);
