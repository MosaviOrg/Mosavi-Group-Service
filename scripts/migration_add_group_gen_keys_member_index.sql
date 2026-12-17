-- Index of group_gen_keys for reverse lookup by member_pubkey (relay query permission check: which group key versions a member has held)
--
-- The existing indexes idx_genkey (trace_id, group_id, member_pubkey) and idx_ggk_group_member_ver (group_id, member_pubkey, ver)
-- both do not have member_pubkey as the first column, so WHERE member_pubkey = ? can only do a full table scan.
--
-- GORM AutoMigrate creates it with a plain CREATE INDEX at service startup (writes to the table are blocked while the index is built).
-- For large-table environments, build it first with CONCURRENTLY using this script before deploying; AutoMigrate detects by index name that it exists and skips it.
-- CONCURRENTLY cannot run inside a transaction, so run this file directly with psql: psql "$DSN" -f this-file
-- (\gexec is a psql command, not supported by other clients)

-- 1. If an earlier CONCURRENTLY index build failed midway, an index with the same name but invalid is left behind;
--    IF NOT EXISTS and AutoMigrate both treat it as existing and skip it, so clear it first.
SELECT format('DROP INDEX CONCURRENTLY IF EXISTS %I.%I', n.nspname, c.relname)
FROM pg_index i
JOIN pg_class c ON c.oid = i.indexrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'mosavi_group'
  AND c.relname = 'idx_ggk_member_pubkey'
  AND NOT i.indisvalid
\gexec

-- 2. Build the index without locking writes
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_ggk_member_pubkey
    ON mosavi_group.group_gen_keys (member_pubkey);

-- 3. Verify: it must return one row with indisvalid = t; otherwise go back to step 1 and rerun
SELECT c.relname, i.indisvalid
FROM pg_index i
JOIN pg_class c ON c.oid = i.indexrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'mosavi_group'
  AND c.relname = 'idx_ggk_member_pubkey';
