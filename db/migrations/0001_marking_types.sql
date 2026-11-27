-- A marking type changes nothing about how a value is stored. It records a decision about the column.
-- A text or JSON column without personal data keeps a plain type and the note personal=no.

CREATE DOMAIN personal_text AS text;
COMMENT ON DOMAIN personal_text IS 'Marks text about a person: a name, an e-mail, a note.';

CREATE DOMAIN personal_json AS jsonb;
COMMENT ON DOMAIN personal_json IS 'Marks structured data (JSON) that may hold personal data.';

CREATE DOMAIN personal_actor AS text;
COMMENT ON DOMAIN personal_actor IS 'Marks the user or program that acted: an id is expected. The rule added by the gap 1 job refuses a value with an @; a name is not checked.';
