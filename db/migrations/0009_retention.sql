-- Deletion in time: the period belongs to the record (the table), not to a field. One rule per table that holds
-- personal data: the column that holds the event that starts the clock, how long after it the data is kept, and
-- one of two endings: 'delete' removes the row, 'strip' empties every personal field of the row in one statement
-- and keeps the rest (a closed work order still counts in statistics and bookkeeping).
-- The law and the customer agreement set a period, not a developer: every rule below is invented for the demo.
--
-- A rule is a decision of the team, changed by a migration, not by the running application: only the owner of the
-- table may insert, update or delete a row of it (the owner is read from the catalogue, as audit_export does).
--
-- The rule is checked when it is written, by the trigger below, and not only when the job reads it: a rule that
-- points at nothing is refused at the moment someone decides it, with a message that names the cause. A table or
-- column that is renamed or dropped later makes the job fail with the database's own error; it does not skip.
-- A rule is refused for both endings on a table with no marked field for the person the record is about (the
-- who-did-it fields do not count): the job would otherwise delete bookkeeping. A table whose comment says
-- retention=<how> is kept by another job and gets no rule here.
-- A table that holds marked fields and has no rule is "no decision yet": the job reports it and touches nothing.
CREATE TABLE retention_rule (
  table_name   text PRIMARY KEY,
  start_column text NOT NULL,
  period       interval NOT NULL CHECK (period > interval '0'),
  ending       text NOT NULL CHECK (ending IN ('delete', 'strip')),
  reason       text NOT NULL
);
COMMENT ON COLUMN retention_rule.table_name   IS 'personal=no';
COMMENT ON COLUMN retention_rule.start_column IS 'personal=no';
COMMENT ON COLUMN retention_rule.ending       IS 'personal=no';
COMMENT ON COLUMN retention_rule.reason       IS 'personal=no';

CREATE FUNCTION retention_rule_check() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  rel  oid;
  kept text;
BEGIN
  IF current_user IS DISTINCT FROM (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = TG_RELID) THEN
    RAISE EXCEPTION 'only the owner of % changes a rule: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = '42501';
  END IF;
  IF TG_OP = 'DELETE' THEN
    RETURN OLD;
  END IF;
  SELECT c.oid INTO rel FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = current_schema() AND c.relname = NEW.table_name AND c.relkind IN ('r', 'p');
  IF rel IS NULL THEN
    RAISE EXCEPTION 'retention_rule: % is not a table of this schema', NEW.table_name USING ERRCODE = '23514';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = rel AND a.attname = NEW.start_column
                 AND NOT a.attisdropped AND a.atttypid = 'timestamptz'::regtype) THEN
    RAISE EXCEPTION 'retention_rule: % has no timestamptz column %', NEW.table_name, NEW.start_column USING ERRCODE = '23514';
  END IF;
  kept := substring(obj_description(rel, 'pg_class') from 'retention=([^;]+)');
  IF kept IS NOT NULL THEN
    RAISE EXCEPTION 'retention_rule: the period of % is kept by another job (%): it gets no rule here', NEW.table_name, kept USING ERRCODE = '23514';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM personal_data_inventory i
                 WHERE i.table_name = NEW.table_name AND i.kind <> 'personal_actor') THEN
    RAISE EXCEPTION 'retention_rule: % has no marked field for the person the record is about: it gets no rule', NEW.table_name USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER retention_rule_check BEFORE INSERT OR UPDATE OR DELETE ON retention_rule
  FOR EACH ROW EXECUTE FUNCTION retention_rule_check();

-- The trail is kept for the keep period of its export (make audit-export), not by a rule of this table. The job
-- reads this note from the catalogue, so it names no table.
COMMENT ON TABLE audit_log IS 'retention=kept for the keep period of its export (make audit-export)';

-- The start events a table did not have. Both are empty until the event happens: the clock has not started.
ALTER TABLE contact_person ADD COLUMN relation_ended_at timestamptz;
ALTER TABLE technician     ADD COLUMN contract_ended_at timestamptz;

-- Invented for the demo: a closed work order keeps its title, status and who-did-it ids for statistics.
INSERT INTO retention_rule (table_name, start_column, period, ending, reason) VALUES
  ('work_order', 'closed_at', interval '2 years', 'strip',
   'Invented for the demo. The contact and access details are not needed once the work is done; the order still counts in statistics.');
-- Invented for the demo: a contact person is removed when the relation has ended.
INSERT INTO retention_rule (table_name, start_column, period, ending, reason) VALUES
  ('contact_person', 'relation_ended_at', interval '1 year', 'delete',
   'Invented for the demo. A contact person is not needed after the relation ended, unless a record still points at the row.');
-- Invented for the demo: a technician row stays for the work orders that point at it, without the personal fields.
INSERT INTO retention_rule (table_name, start_column, period, ending, reason) VALUES
  ('technician', 'contract_ended_at', interval '5 years', 'strip',
   'Invented for the demo. The row stays for the work orders that point at it; the personal fields go.');

-- Sample rows, with invented dates counted back from now: long ago, recent, and no start event yet, for both
-- customers. The identity number of a new technician stays empty: a readable value cannot be saved once the
-- gap 2 rule is on the column.
-- The sample rows stand for history from before the trail existed, as the rows of 0002 do: the trigger is off while
-- they are made, so the trail of a fresh demo starts empty. It is switched on again before this file ends.
-- This is for the demo's sample rows only: DISABLE TRIGGER needs table ownership and holds back writes to the tables
-- until the migration ends. A real change keeps the trail on.
ALTER TABLE contact_person DISABLE TRIGGER audit_row_change;
ALTER TABLE technician     DISABLE TRIGGER audit_row_change;
ALTER TABLE work_order     DISABLE TRIGGER audit_row_change;

UPDATE work_order SET closed_at = now() - interval '3 years'   WHERE id = 1;
UPDATE work_order SET closed_at = now() - interval '30 months' WHERE id = 3;
UPDATE contact_person SET relation_ended_at = now() - interval '2 years'  WHERE id = 1;
UPDATE contact_person SET relation_ended_at = now() - interval '6 months' WHERE id = 2;
UPDATE technician SET contract_ended_at = now() - interval '6 years' WHERE id = 2;

INSERT INTO contact_person (tenant_id, full_name, email, phone, notes, created_by, relation_ended_at) VALUES
  (1, 'Casey Formerly',  'casey.formerly@example.invalid', '+00 555 0104', 'No longer a contact',  'u-1001', now() - interval '3 years'),
  (2, 'Drew Departed',   'drew.departed@example.invalid',  '+00 555 0105', 'Moved to another site', 'u-1002', now() - interval '4 years'),
  (1, 'Eli Recentleft',  'eli.recentleft@example.invalid', '+00 555 0106', NULL,                     'u-1001', now() - interval '3 months');

INSERT INTO technician (tenant_id, employee_code, full_name, email, home_address, skills, created_by, contract_ended_at) VALUES
  (1, 'T-003', 'Lee Retired',  'lee.retired@example.invalid',  '3 Sample Lane, Testville',   '["plumbing"]',   'u-1001', now() - interval '4 years'),
  (2, 'T-004', 'Max Leftlong', 'max.leftlong@example.invalid', '4 Example Avenue, Testville', '["roof work"]', 'u-1002', now() - interval '7 years');

INSERT INTO work_order (tenant_id, contact_person_id, technician_id, title, status, access_notes, extra, created_by, closed_by, performed_by, closed_at) VALUES
  (1, 2, 1, 'Replace filter',       'closed', 'Key at the front desk', '{"callback":"robin.placeholder@example.invalid"}', 'u-1001', 'u-1002', 'Jo Testperson', now() - interval '2 months'),
  (2, 3, 2, 'Clean condenser coil', 'closed', 'Call on arrival',       '{"floor":4}',                                    'u-1002', 'u-1001', 'Kim Dummy',     now() - interval '18 months');

ALTER TABLE contact_person ENABLE TRIGGER audit_row_change;
ALTER TABLE technician     ENABLE TRIGGER audit_row_change;
ALTER TABLE work_order     ENABLE TRIGGER audit_row_change;
