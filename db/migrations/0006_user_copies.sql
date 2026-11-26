-- A deliberate mistake, kept for the demo: every work order also copies the e-mail and the IP address
-- of the signed-in user. The columns are marked correctly, so the check is green. A mark says what a
-- column holds, not whether it should exist. The cleanup job (make minimise) removes them.
CREATE DOMAIN personal_ip_address AS inet;
COMMENT ON DOMAIN personal_ip_address IS 'IP address a natural person used.';

ALTER TABLE work_order ADD COLUMN created_by_email personal_email;
ALTER TABLE work_order ADD COLUMN created_by_ip personal_ip_address;
COMMENT ON COLUMN work_order.created_by_email IS 'subject=user;retention=36m';
COMMENT ON COLUMN work_order.created_by_ip    IS 'subject=user;retention=36m';

-- Invented values. The addresses are from the ranges reserved for documentation (RFC 5737).
UPDATE work_order w SET created_by_email = u.email,
  created_by_ip = CASE w.created_by WHEN 9001 THEN inet '192.0.2.17' ELSE inet '203.0.113.42' END
FROM app_user u WHERE u.id = w.created_by;
