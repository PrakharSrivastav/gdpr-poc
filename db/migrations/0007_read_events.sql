-- Read events in the same trail: the application records a search for a person as one line of audit_log, so
-- the line is exported and deleted with the rest of the trail. A search has many records, so row_id may be
-- empty for it and detail carries the record ids and the count (never the search text, never a value):
--   search  {"records": [<id>, ...], "count": <n>, "truncated": <true|false>}
-- "truncated" is true when the search reached its cap of rows: the ids and the count are then the first ones only.
-- The rules below ask for the two keys they need and let other keys through.
-- A read event (reveal or search) names its purpose from a fixed list: a free-text reason would invite
-- names into the trail. The list grows by support_case, the one more reason a person is looked up.
--
-- Nothing here rewrites or scans the table. Locks, each held until the end of this transaction:
--   SET LOCAL lock_timeout              none; a statement that waits longer than 2 s gives up
--   ALTER COLUMN row_id DROP NOT NULL   ACCESS EXCLUSIVE, catalogue only, no scan, no rewrite
--   DROP CONSTRAINT                     ACCESS EXCLUSIVE, catalogue only
--   ADD CONSTRAINT ... CHECK NOT VALID  ACCESS EXCLUSIVE, catalogue only: no stored line is read
--   COMMENT ON COLUMN                   SHARE UPDATE EXCLUSIVE, catalogue only
-- The new rules are added NOT VALID because a VALIDATE in this transaction would scan the table while the
-- ACCESS EXCLUSIVE lock of the ADD is still held. A NOT VALID rule is enforced for every line written from now
-- on; 0008_validate_read_rules.sql checks the stored lines in a step of its own.
-- A CHECK passes when its result is NULL, so each rule below is written to be false, not NULL, on an empty field.
SET LOCAL lock_timeout = '2s';

ALTER TABLE audit_log ALTER COLUMN row_id DROP NOT NULL;

ALTER TABLE audit_log DROP CONSTRAINT audit_log_reveal_purpose;
ALTER TABLE audit_log ADD CONSTRAINT audit_log_read_purpose
  CHECK (action NOT IN ('reveal', 'search') OR (purpose IS NOT NULL AND purpose IN ('verify_identity', 'access_request', 'support_case'))) NOT VALID;
ALTER TABLE audit_log ADD CONSTRAINT audit_log_row_or_search
  CHECK (row_id IS NOT NULL OR action = 'search') NOT VALID;
ALTER TABLE audit_log ADD CONSTRAINT audit_log_search_detail
  CHECK (action <> 'search' OR (detail IS NOT NULL AND (jsonb_typeof(detail -> 'records') = 'array' AND jsonb_typeof(detail -> 'count') = 'number') IS TRUE)) NOT VALID;

COMMENT ON COLUMN audit_log.detail IS 'personal=no; a change: the values of fields the team marked as not personal; a search: the record ids, their count and whether the search was cut at its cap';
