-- Data minimisation: remove the copies of the signed-in user's e-mail and IP address. The id in
-- created_by stays, and the e-mail is on the user's own record. Applied by the cleanup job
-- (make minimise) as the migration role.
ALTER TABLE work_order DROP COLUMN created_by_email;
ALTER TABLE work_order DROP COLUMN created_by_ip;
