-- Upgrade step for databases created by an older version: remove the unique constraint of the group_members table
-- and use a normal index instead. New databases do not need it (tables are created at startup).
-- Purpose: allow several records of the same member in the same group (supports repeated join / leave)

-- 1. Drop the old unique index
DROP INDEX IF EXISTS idx_group_member;

-- 2. Create the new normal index (for query optimization)
CREATE INDEX IF NOT EXISTS idx_group_member ON group_members (group_id, member_pubkey);

-- 3. Optional: create a composite index for querying active members (left_at IS NULL)
CREATE INDEX IF NOT EXISTS idx_group_member_active ON group_members (group_id, member_pubkey, left_at);

-- 4. Verify that the indexes were created successfully
\d group_members
