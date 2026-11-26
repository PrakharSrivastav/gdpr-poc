-- Change existing plain text columns to domains and measure whether the table is rewritten.
-- A rewrite gives the table a new relfilenode. Same relfilenode means no rewrite.

DO $$
DECLARE
  before_a oid; after_a oid;
  before_b oid; after_b oid;
BEGIN
  before_a := pg_relation_filenode('contact_person');
  ALTER TABLE contact_person ALTER COLUMN legacy_comment TYPE personal_free_text;   -- domain without CHECK
  after_a := pg_relation_filenode('contact_person');
  RAISE NOTICE 'REWRITE-TEST domain without CHECK: relfilenode before=% after=% rewritten=%',
    before_a, after_a, before_a IS DISTINCT FROM after_a;

  before_b := pg_relation_filenode('contact_person');
  ALTER TABLE contact_person ALTER COLUMN legacy_phone TYPE personal_phone;         -- domain with CHECK
  after_b := pg_relation_filenode('contact_person');
  RAISE NOTICE 'REWRITE-TEST domain with CHECK:    relfilenode before=% after=% rewritten=%',
    before_b, after_b, before_b IS DISTINCT FROM after_b;
END
$$;

COMMENT ON COLUMN contact_person.legacy_comment IS 'subject=contact;retention=12m';
COMMENT ON COLUMN contact_person.legacy_phone   IS 'subject=contact;retention=24m';
