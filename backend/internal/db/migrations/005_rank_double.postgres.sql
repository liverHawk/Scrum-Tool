-- REAL is 4-byte float4 in Postgres (SQLite's REAL is already 8 bytes), so midpoint ranks ran out of
-- precision after about ten drops in the same spot. Widen to float8 to match the client's numbers.
ALTER TABLE issues ALTER COLUMN rank TYPE DOUBLE PRECISION;
