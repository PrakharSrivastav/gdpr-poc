-- Checks the lines already stored against the three rules that 0007_read_events.sql added NOT VALID.
-- Each VALIDATE CONSTRAINT scans audit_log under SHARE UPDATE EXCLUSIVE (measured on PostgreSQL 18): reads and
-- writes of the table go on, and only another schema change or a vacuum waits. Nothing is rewritten, and the
-- scan holds no ACCESS EXCLUSIVE lock, so on a large table a team runs this as a step of its own.
SET LOCAL lock_timeout = '2s';

ALTER TABLE audit_log VALIDATE CONSTRAINT audit_log_read_purpose;
ALTER TABLE audit_log VALIDATE CONSTRAINT audit_log_row_or_search;
ALTER TABLE audit_log VALIDATE CONSTRAINT audit_log_search_detail;
