-- Step d of the gap 2 job: test every stored value against the rule added in gap2_add_rule.sql.
-- It fails while one stored value is not in the stored form. A success means the database tested the shape
-- of every stored value. It cannot test that the bytes are really ciphertext: a value of the right shape
-- made of random digits would pass. That the values are encrypted is the job's work, not the database's proof.
-- Lock, measured on PostgreSQL 18: VALIDATE takes a ShareLock on every table that uses the domain, for the
-- whole transaction. Reads go on; an INSERT, UPDATE or DELETE on those tables waits until it ends.
ALTER DOMAIN personal_national_id VALIDATE CONSTRAINT personal_national_id_stored_form;
