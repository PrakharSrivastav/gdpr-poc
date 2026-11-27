-- Mark two plain columns that already hold rows. The length limit moves to a column CHECK.
-- Each step reports whether the table was rewritten: a rewrite gives it a new relfilenode.
-- The CHECK is added NOT VALID, then validated: the validation takes ShareUpdateExclusiveLock, which lets
-- reads and writes go on (measured on PostgreSQL 18), while a plain ADD CONSTRAINT scans the table with
-- every read and write blocked.

-- A schema change that waits behind a long query makes every later query on the table wait too.
SET LOCAL lock_timeout = '2s';

DO $$
DECLARE
  stmt   text;
  before oid;
BEGIN
  FOREACH stmt IN ARRAY ARRAY[
    'ALTER TABLE contact_person ALTER COLUMN legacy_comment TYPE personal_text',
    'ALTER TABLE contact_person ADD CONSTRAINT legacy_comment_length CHECK (char_length(legacy_comment) <= 200) NOT VALID',
    'ALTER TABLE contact_person VALIDATE CONSTRAINT legacy_comment_length',
    'ALTER TABLE contact_person ALTER COLUMN legacy_phone TYPE personal_text',
    'ALTER TABLE contact_person ADD CONSTRAINT legacy_phone_length CHECK (char_length(legacy_phone) <= 100) NOT VALID',
    'ALTER TABLE contact_person VALIDATE CONSTRAINT legacy_phone_length'
  ] LOOP
    before := pg_relation_filenode('contact_person');
    EXECUTE stmt;
    RAISE NOTICE '% -> rewritten=%', stmt, before IS DISTINCT FROM pg_relation_filenode('contact_person');
  END LOOP;
END
$$;

COMMENT ON COLUMN contact_person.legacy_comment IS 'subject=contact';
COMMENT ON COLUMN contact_person.legacy_phone   IS 'subject=contact';
