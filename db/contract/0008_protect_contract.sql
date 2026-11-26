-- Protection, step 2 of 2: remove the clear shape. Applied by the encryption job (make protect),
-- as the migration role, after the job has encrypted every row. Not in db/migrations: it must not
-- run before the job. It also needs 0007 first: personal_email cannot be dropped while
-- work_order.created_by_email uses it.

-- Locked first, so no clear value can arrive between the guard and the drop.
LOCK TABLE contact_person, technician, app_user IN ACCESS EXCLUSIVE MODE;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM contact_person WHERE email IS NOT NULL OR phone IS NOT NULL OR legacy_phone IS NOT NULL)
     OR EXISTS (SELECT 1 FROM technician WHERE email IS NOT NULL OR home_address IS NOT NULL)
     OR EXISTS (SELECT 1 FROM app_user WHERE email IS NOT NULL) THEN
    RAISE EXCEPTION 'clear contact data is left: the encryption job has not finished';
  END IF;
END
$$;

ALTER TABLE contact_person DROP COLUMN email;
ALTER TABLE contact_person DROP COLUMN phone;
ALTER TABLE contact_person DROP COLUMN legacy_phone;
ALTER TABLE technician DROP COLUMN email;
ALTER TABLE technician DROP COLUMN home_address;
ALTER TABLE app_user DROP COLUMN email;

ALTER DOMAIN personal_national_id_encrypted VALIDATE CONSTRAINT personal_national_id_encrypted_envelope;

-- The marks for clear contact data stop existing, so a new column cannot be declared with one.
DROP DOMAIN personal_email;
DROP DOMAIN personal_phone;
DROP DOMAIN personal_address;
