-- Run once as the postgres superuser. Everything outside the schema lives here:
-- the database, the roles, the schema and the grants. Migrations never repeat any of it.

CREATE ROLE poc_migrator LOGIN PASSWORD 'local_dummy_migrator'
  NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT;
CREATE ROLE poc_app LOGIN PASSWORD 'local_dummy_app'
  NOSUPERUSER NOCREATEDB NOCREATEROLE;

-- The database owner is the superuser, not the migration role.
CREATE DATABASE gdpr_poc OWNER postgres;
REVOKE ALL ON DATABASE gdpr_poc FROM PUBLIC;
GRANT CONNECT ON DATABASE gdpr_poc TO poc_migrator, poc_app;

\connect gdpr_poc

REVOKE ALL ON SCHEMA public FROM PUBLIC;

-- The schema belongs to the superuser. The migration role may create objects inside it, nowhere else.
CREATE SCHEMA field_service;
GRANT USAGE, CREATE ON SCHEMA field_service TO poc_migrator;
GRANT USAGE ON SCHEMA field_service TO poc_app;

ALTER ROLE poc_migrator IN DATABASE gdpr_poc SET search_path = field_service;
ALTER ROLE poc_app      IN DATABASE gdpr_poc SET search_path = field_service;

-- Objects the migration role creates become readable and writable for the application role.
ALTER DEFAULT PRIVILEGES FOR ROLE poc_migrator IN SCHEMA field_service
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO poc_app;
ALTER DEFAULT PRIVILEGES FOR ROLE poc_migrator IN SCHEMA field_service
  GRANT USAGE, SELECT ON SEQUENCES TO poc_app;
