-- One query for every client: all personal-data columns with kind and subject.
-- Personal means: the column type is a domain whose name starts with personal_.
-- A partition is left out: its parent already lists the column.
CREATE VIEW personal_data_inventory AS
SELECT c.relname::text                                 AS table_name,
       a.attname::text                                 AS column_name,
       t.typname::text                                 AS kind,
       substring(d.description from 'subject=([^;]+)') AS subject
FROM pg_attribute a
JOIN pg_class c      ON c.oid = a.attrelid AND c.relkind IN ('r', 'p') AND NOT c.relispartition
JOIN pg_namespace n  ON n.oid = c.relnamespace AND n.nspname = 'field_service'
JOIN pg_type t       ON t.oid = a.atttypid AND t.typtype = 'd' AND t.typname LIKE 'personal\_%'
LEFT JOIN pg_description d ON d.objoid = c.oid AND d.classoid = 'pg_class'::regclass AND d.objsubid = a.attnum
WHERE a.attnum > 0 AND NOT a.attisdropped;
