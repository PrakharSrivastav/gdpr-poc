-- The trail of changes: one trigger function for every table it is attached to, and the rule that a line of
-- audit_log leaves the database only after a confirmed export.
--
-- The trigger decides field by field by asking personal_data_inventory about the table, the same view that
-- every other client reads, so "marked" has one definition. A marked field is listed by name only; an unmarked
-- field is listed with its old and new value. The function names no table and no column of the app, except
-- tenant_id, which every table of the app has and the gap jobs also name. The primary key comes from the
-- catalogue, so a table needs no argument on the trigger and the same function can be attached to any table.
-- A partition has no row in the inventory, so its top parent decides: the same domain types apply.
--
-- detail, by action (a field is listed only when it changed; a NULL is left out on insert and delete):
--   insert  {"fields": {"<field>": {"new": <value>} | {"personal": true}, ...}}
--   update  {"fields": {"<field>": {"old": <value>, "new": <value>} | {"personal": true}, ...}}
--   delete  {"fields": {"<field>": {"old": <value>} | {"personal": true}, ...}}
-- detail holds the values of fields the team marked as not personal, never the value of a marked field.
-- The actor is the transaction-local setting app.actor (set_config('app.actor', <id>, true)); 'unknown' when
-- nothing is set. TRUNCATE of an app table writes no line: a row trigger does not see it.
--
-- Limits:
--   * The table needs a tenant_id column and a single-column bigint primary key; otherwise the change fails
--     with a message.
--   * It reads the catalogue for every changed row. That is fine here and a cost on a bulk change. The
--     alternative is a statement-level trigger with transition tables, which reads the catalogue once.
--   * The actor is whatever the session sets in app.actor, and a role that may write the table may also write
--     a trail line. The trail records; it does not prove.
--   * A field that is personal but not marked is copied with its value, and marking it later does not clean
--     old lines.
CREATE FUNCTION audit_row_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  root   regclass := coalesce(pg_partition_root(TG_RELID), TG_RELID);
  tbl    text;
  marked text[];
  pk     text;
  oldrow jsonb := CASE WHEN TG_OP = 'INSERT' THEN NULL ELSE to_jsonb(OLD) END;
  newrow jsonb := CASE WHEN TG_OP = 'DELETE' THEN NULL ELSE to_jsonb(NEW) END;
  fields jsonb := '{}';
  k      text;
  o      jsonb;
  n      jsonb;
  entry  jsonb;
BEGIN
  tbl := root::text;
  SELECT coalesce(array_agg(column_name), '{}') INTO marked
  FROM personal_data_inventory WHERE table_name = (SELECT relname FROM pg_class WHERE oid = root);
  SELECT a.attname::text INTO pk
  FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY (i.indkey)
  WHERE i.indrelid = root AND i.indisprimary AND i.indnkeyatts = 1 AND a.atttypid = 'bigint'::regtype;
  IF pk IS NULL THEN
    RAISE EXCEPTION 'audit_row_change: % needs a single-column bigint primary key', tbl;
  END IF;
  IF NOT jsonb_exists(coalesce(newrow, oldrow), 'tenant_id') THEN
    RAISE EXCEPTION 'audit_row_change: % needs a tenant_id column', tbl;
  END IF;

  FOR k IN SELECT jsonb_object_keys(coalesce(newrow, oldrow)) LOOP
    o := oldrow -> k;
    n := newrow -> k;
    IF TG_OP = 'UPDATE' THEN
      CONTINUE WHEN o = n;
    ELSE
      CONTINUE WHEN coalesce(n, o) = 'null'::jsonb;
    END IF;
    IF k = ANY (marked) THEN
      entry := '{"personal": true}';
    ELSE
      entry := '{}';
      IF o IS NOT NULL THEN entry := entry || jsonb_build_object('old', o); END IF;
      IF n IS NOT NULL THEN entry := entry || jsonb_build_object('new', n); END IF;
    END IF;
    fields := fields || jsonb_build_object(k, entry);
  END LOOP;

  IF fields = '{}' THEN
    RETURN NULL;
  END IF;
  INSERT INTO audit_log (tenant_id, actor, action, table_name, row_id, detail)
  VALUES ((coalesce(newrow, oldrow) ->> 'tenant_id')::bigint,
          coalesce(nullif(current_setting('app.actor', true), ''), 'unknown'),
          lower(TG_OP), (SELECT relname::text FROM pg_class WHERE oid = root), (coalesce(newrow, oldrow) ->> pk)::bigint,
          jsonb_build_object('fields', fields));
  RETURN NULL;
END
$$;

CREATE TRIGGER audit_row_change AFTER INSERT OR UPDATE OR DELETE ON contact_person
  FOR EACH ROW EXECUTE FUNCTION audit_row_change();
CREATE TRIGGER audit_row_change AFTER INSERT OR UPDATE OR DELETE ON technician
  FOR EACH ROW EXECUTE FUNCTION audit_row_change();
CREATE TRIGGER audit_row_change AFTER INSERT OR UPDATE OR DELETE ON work_order
  FOR EACH ROW EXECUTE FUNCTION audit_row_change();

-- A contact person can be set inactive: a field with no personal data, so that a change of an unmarked
-- field has a place in the demo.
ALTER TABLE contact_person ADD COLUMN active boolean NOT NULL DEFAULT true;

-- One record per file of the archive that was written, read back and compared. The export job inserts it
-- only after that comparison. A line is covered when a record of its customer and month has its id between
-- first_id and last_id: the export takes every line of the customer and month that is not covered, under a
-- lock that waits for open writers, so a range never skips a line. The month is the month in UTC.
--
-- Only the role that owns this table may insert a record (audit_export_owner_only); the owner is read from
-- the catalogue. The application role cannot record an export, so it cannot make a line deletable.
-- What remains: the owner role runs the export and could record a false one. A real system gives the export
-- its own role and keeps the archive where the application cannot write.
CREATE TABLE audit_export (
  file        text PRIMARY KEY,
  tenant_id   bigint NOT NULL REFERENCES tenant (id),
  month       text NOT NULL,
  first_id    bigint NOT NULL,
  last_id     bigint NOT NULL,
  line_count  integer NOT NULL,
  checksum    text NOT NULL,
  exported_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT audit_export_range CHECK (first_id <= last_id AND line_count > 0)
);
COMMENT ON COLUMN audit_export.file     IS 'personal=no';
COMMENT ON COLUMN audit_export.month    IS 'personal=no';
COMMENT ON COLUMN audit_export.checksum IS 'personal=no';
CREATE INDEX audit_export_covers ON audit_export (tenant_id, month, first_id, last_id);

CREATE FUNCTION audit_export_owner_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF current_user IS DISTINCT FROM (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = TG_RELID) THEN
    RAISE EXCEPTION 'only the owner of % records an export: INSERT refused', TG_TABLE_NAME USING ERRCODE = 'AU001';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER audit_export_owner_only BEFORE INSERT ON audit_export
  FOR EACH ROW EXECUTE FUNCTION audit_export_owner_only();

COMMENT ON COLUMN audit_log.detail IS 'personal=no; holds the values of fields the team marked as not personal';

CREATE FUNCTION audit_line_exported(p_tenant bigint, p_at timestamptz, p_id bigint) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT 1 FROM audit_export e
    WHERE e.tenant_id = p_tenant AND e.month = to_char(p_at AT TIME ZONE 'UTC', 'YYYY-MM')
      AND p_id BETWEEN e.first_id AND e.last_id)
$$;

CREATE OR REPLACE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% is append-only: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = 'AU001';
END
$$;

CREATE FUNCTION audit_log_delete_exported() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT audit_line_exported(OLD.tenant_id, OLD.at, OLD.id) THEN
    RAISE EXCEPTION 'audit_log line % has no confirmed export: DELETE refused', OLD.id USING ERRCODE = 'AU001';
  END IF;
  RETURN OLD;
END
$$;

-- UPDATE and TRUNCATE stay refused for every statement. DELETE is decided per line, so that a line with a
-- confirmed export can go and every other line stays, for every role including the owner of the table.
-- What this does not stop: the owner of the table and a superuser can disable a trigger, and the owner can
-- record an export that no file stands behind. The export record is the proof the database can check; the file
-- is checked by the job that wrote the record.
DROP TRIGGER audit_log_no_change ON audit_log;
CREATE TRIGGER audit_log_no_change BEFORE UPDATE OR TRUNCATE ON audit_log
  FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
CREATE TRIGGER audit_log_delete_exported BEFORE DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION audit_log_delete_exported();

CREATE TRIGGER audit_export_no_change BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_export
  FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
