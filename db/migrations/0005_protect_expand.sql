-- Protection, step 1 of 2: add the protected shape next to the old one. Nothing is lost here.
-- A migration cannot encrypt: the key is outside the database. The encryption job (make protect)
-- fills the *_enc columns, empties the clear ones, and then applies db/contract/0008.

-- One domain per kind. The CHECK refuses anything that does not start with the envelope header the
-- key service writes for that kind, so clear text and ciphertext of another kind are refused.
-- It proves the shape of the value, not that the bytes after the header are ciphertext.
-- 41 = shortest possible: header + 12 byte nonce + 16 byte tag.
CREATE DOMAIN personal_email_encrypted AS bytea
  CONSTRAINT personal_email_encrypted_envelope CHECK (
    substring(VALUE FOR 13) = convert_to('enc:v1:email:', 'UTF8') AND octet_length(VALUE) > 41);
CREATE DOMAIN personal_phone_encrypted AS bytea
  CONSTRAINT personal_phone_encrypted_envelope CHECK (
    substring(VALUE FOR 13) = convert_to('enc:v1:phone:', 'UTF8') AND octet_length(VALUE) > 41);
CREATE DOMAIN personal_address_encrypted AS bytea
  CONSTRAINT personal_address_encrypted_envelope CHECK (
    substring(VALUE FOR 15) = convert_to('enc:v1:address:', 'UTF8') AND octet_length(VALUE) > 43);
-- NOT VALID: the sample rows still hold clear bytes. The domain name said "encrypted" and nothing
-- enforced it. New values are checked from now on; 0008 validates the old ones.
ALTER DOMAIN personal_national_id_encrypted ADD CONSTRAINT personal_national_id_encrypted_envelope CHECK (
    substring(VALUE FOR 19) = convert_to('enc:v1:national_id:', 'UTF8') AND octet_length(VALUE) > 47) NOT VALID;

-- The signed-in user. Every other record names a user by id only.
CREATE TABLE app_user (
  id           bigint PRIMARY KEY,
  display_name personal_name NOT NULL,
  email        personal_email,
  email_enc    personal_email_encrypted,
  created_at   timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN app_user.display_name IS 'subject=user;retention=36m';
COMMENT ON COLUMN app_user.email        IS 'subject=user;retention=36m';
COMMENT ON COLUMN app_user.email_enc    IS 'subject=user;retention=36m';
INSERT INTO app_user (id, display_name, email) VALUES
  (9001, 'Dana Dispatcher', 'dana.dispatcher@example.invalid'),
  (9002, 'Noor Planner',    'noor.planner@example.invalid');

ALTER TABLE work_order ADD CONSTRAINT work_order_created_by_user FOREIGN KEY (created_by) REFERENCES app_user(id);

ALTER TABLE contact_person ADD COLUMN email_enc personal_email_encrypted;
ALTER TABLE contact_person ADD COLUMN phone_enc personal_phone_encrypted;
ALTER TABLE contact_person ADD COLUMN legacy_phone_enc personal_phone_encrypted;
ALTER TABLE technician ADD COLUMN email_enc personal_email_encrypted;
ALTER TABLE technician ADD COLUMN home_address_enc personal_address_encrypted;
COMMENT ON COLUMN contact_person.email_enc        IS 'subject=contact;retention=24m';
COMMENT ON COLUMN contact_person.phone_enc        IS 'subject=contact;retention=24m';
COMMENT ON COLUMN contact_person.legacy_phone_enc IS 'subject=contact;retention=24m';
COMMENT ON COLUMN technician.email_enc            IS 'subject=technician;retention=5y';
COMMENT ON COLUMN technician.home_address_enc     IS 'subject=technician;retention=5y';

-- Who saw which value, when and why. No column can hold the value itself.
CREATE TABLE audit_log (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  actor_id    personal_actor_ref NOT NULL REFERENCES app_user(id),
  action      not_personal_text NOT NULL CHECK (action = 'reveal'),
  table_name  not_personal_text NOT NULL CHECK (table_name ~ '^[a-z_]+$'),
  column_name not_personal_text NOT NULL CHECK (column_name ~ '^[a-z_]+$'),
  row_id      bigint NOT NULL,
  -- A fixed list: a free-text reason would invite names into the audit trail.
  purpose     not_personal_text NOT NULL CHECK (purpose IN ('call_customer', 'send_work_order', 'access_request')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN audit_log.actor_id IS 'subject=user;retention=36m';

-- The application role gets UPDATE and DELETE from the default privileges, and a migration does not
-- change grants. The triggers keep the table append-only for it: it does not own the table.
CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'audit_log is append-only: % refused', TG_OP;
END
$$;
-- Per statement, not per row: the statement is refused even when it matches no line.
CREATE TRIGGER audit_log_no_change BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_log
  FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
