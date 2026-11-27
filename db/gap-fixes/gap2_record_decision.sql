-- Step a of the gap 2 job: the team's decision, written as a migration. The decision is "the identity number
-- of a technician is kept encrypted by the application". It is an example of how a decision is recorded: it
-- is not a recommendation for other data. This file names the table and the column on purpose.
-- The application encrypts and decrypts; the database never sees the key. The type only tests the shape
-- of the stored text (rule in gap2_add_rule.sql) and tells every program that this column holds ciphertext.
--
-- The type has no rule yet, because a column type change to a domain with a rule reads every stored value
-- (measured on PostgreSQL 18, 2 million rows: with a NOT VALID rule on the target type the change tests
-- the rows and is refused for a readable value). Without a rule it is a change of the catalogue only,
-- measured on 2 million rows: the table is not rewritten (same file), it is not scanned (no sequential scan),
-- and it took 0.1 ms. It takes ACCESS EXCLUSIVE lock on the table for that moment, so the lock_timeout of the
-- job's session makes it give up instead of queueing every other query behind a long one.

DO $$ BEGIN
  CREATE DOMAIN personal_national_id AS text;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
COMMENT ON DOMAIN personal_national_id IS 'Marks text that the application keeps encrypted. The application encrypts and decrypts; the database only tests the shape of the stored text.';

ALTER TABLE technician ALTER COLUMN national_id TYPE personal_national_id;
