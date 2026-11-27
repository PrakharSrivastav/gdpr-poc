-- Demo only. Not in db/migrations. A column is added before anyone has decided what it holds.
ALTER TABLE contact_person ADD COLUMN nickname text;
