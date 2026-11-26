-- Demo only. Not in db/migrations. A developer adds a column and forgets the domain.
ALTER TABLE contact_person ADD COLUMN nickname text;
