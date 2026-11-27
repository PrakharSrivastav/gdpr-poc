-- Step b of the gap 2 job: the rule on the encrypted type. The stored form is
--   enc:v1:<24 hex digits: the nonce>:<hex digits: the ciphertext and its 16-byte tag>
-- NOT VALID applies the rule to every value written from now on and reads no stored value, so it is quick.
-- From then on a readable value cannot be written. A stored value is still tested in step d.
DO $$ BEGIN
  ALTER DOMAIN personal_national_id ADD CONSTRAINT personal_national_id_stored_form
    CHECK (VALUE ~ '^enc:v1:[0-9a-f]{24}:([0-9a-f]{2}){16,}$') NOT VALID;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
