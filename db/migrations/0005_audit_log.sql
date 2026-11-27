-- The one trail of the app: a line for every reveal of an encrypted value. It never holds a personal value:
-- detail is for facts about the event, never for a value.
CREATE TABLE audit_log (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at          timestamptz NOT NULL DEFAULT now(),
  tenant_id   bigint NOT NULL REFERENCES tenant (id),
  actor       personal_actor NOT NULL,
  action      text NOT NULL,
  table_name  text NOT NULL,
  column_name text,
  row_id      bigint NOT NULL,
  purpose     text,
  detail      jsonb,
  -- A reveal gives its purpose from a fixed list: a free-text reason would invite names into the trail.
  CONSTRAINT audit_log_reveal_purpose CHECK (action <> 'reveal' OR purpose IN ('verify_identity', 'access_request'))
);
COMMENT ON COLUMN audit_log.actor       IS 'subject=user';
COMMENT ON COLUMN audit_log.action      IS 'personal=no';
COMMENT ON COLUMN audit_log.table_name  IS 'personal=no';
COMMENT ON COLUMN audit_log.column_name IS 'personal=no';
COMMENT ON COLUMN audit_log.purpose     IS 'personal=no';
COMMENT ON COLUMN audit_log.detail      IS 'personal=no';

-- The application role gets UPDATE and DELETE from the default privileges, and a migration changes no grants,
-- so the triggers make the table append-only for the application; the owner role and a superuser can still
-- disable them, so real protection also needs the export of the trail elsewhere.
-- They are per statement, so a statement is refused even when it matches no row. The error code is the one the
-- demo code looks for to tell this refusal from the refusal of a rule.
CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'audit_log is append-only: % refused', TG_OP USING ERRCODE = 'AU001';
END
$$;
CREATE TRIGGER audit_log_no_change BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_log
  FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
