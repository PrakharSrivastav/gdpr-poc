-- One domain per kind of personal data, named personal_<kind>.
-- One explicit "not personal" domain per base type, named not_personal_<type>.
-- A column typed as plain text, bytea or jsonb is therefore always "nobody decided".

CREATE DOMAIN personal_name AS text;
COMMENT ON DOMAIN personal_name IS 'Full or partial name of a natural person.';

CREATE DOMAIN personal_email AS text
  CONSTRAINT personal_email_has_at CHECK (VALUE ~ '^[^@[:space:]]+@[^@[:space:]]+$');
COMMENT ON DOMAIN personal_email IS 'E-mail address of a natural person. Must look like local@domain.';

CREATE DOMAIN personal_phone AS text
  CONSTRAINT personal_phone_shape CHECK (VALUE ~ '^\+?[0-9 ()-]{5,20}$');
COMMENT ON DOMAIN personal_phone IS 'Phone number of a natural person. Digits, spaces, brackets, dash, optional leading plus.';

CREATE DOMAIN personal_address AS text;
COMMENT ON DOMAIN personal_address IS 'Postal or home address of a natural person.';

-- Stored as ciphertext. The application encrypts before the insert and decrypts after the read.
CREATE DOMAIN personal_national_id_encrypted AS bytea;
COMMENT ON DOMAIN personal_national_id_encrypted IS 'National identity number, encrypted by the application. Never plain text.';

CREATE DOMAIN personal_free_text AS text;
COMMENT ON DOMAIN personal_free_text IS 'Free text that may mention a natural person.';

CREATE DOMAIN personal_json AS jsonb;
COMMENT ON DOMAIN personal_json IS 'JSON document that may contain personal data.';

-- An id that points at a natural person (the acting user). Only an id, no name.
CREATE DOMAIN personal_actor_ref AS bigint;
COMMENT ON DOMAIN personal_actor_ref IS 'Id of the user who acted. Pseudonymous personal data.';

CREATE DOMAIN not_personal_text AS text;
COMMENT ON DOMAIN not_personal_text IS 'Text that someone decided holds no personal data.';

CREATE DOMAIN not_personal_json AS jsonb;
COMMENT ON DOMAIN not_personal_json IS 'JSON that someone decided holds no personal data.';
