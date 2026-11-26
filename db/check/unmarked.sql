-- Fails (returns rows) when a column in the schema is
--  (a) text-like, bytea, json or jsonb, or an array of those, and not a domain: nobody decided, or
--  (b) typed with a domain over such a type whose name is neither personal_* nor not_personal_*, or
--  (c) personal_* but without a comment holding subject= and retention=.
-- :'allow' is a comma separated list of table.column from allowlist.txt.
WITH cols AS (
  SELECT c.relname::text AS tbl, a.attname::text AS col, a.attnum,
         t.typname AS typ, t.typtype, t.typcategory, t.typelem, t.typbasetype,
         d.description AS descr
  FROM pg_attribute a
  JOIN pg_class c     ON c.oid = a.attrelid AND c.relkind IN ('r', 'p')
  JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'field_service'
  JOIN pg_type t      ON t.oid = a.atttypid
  LEFT JOIN pg_description d ON d.objoid = c.oid AND d.classoid = 'pg_class'::regclass AND d.objsubid = a.attnum
  WHERE a.attnum > 0 AND NOT a.attisdropped
), looks_personal AS (
  SELECT cols.*, (SELECT b.typname FROM pg_type b WHERE b.oid = cols.typbasetype) AS base_typ,
         (SELECT e.typname FROM pg_type e WHERE e.oid = cols.typelem AND cols.typcategory = 'A') AS elem_typ
  FROM cols
)
SELECT tbl || '.' || col AS "column",
       CASE
         WHEN typtype = 'b' THEN 'UNMARKED: type ' || typ || ' is not a domain'
         WHEN typtype = 'd' AND typ !~ '^(not_)?personal_' THEN 'UNKNOWN DOMAIN: ' || typ
         ELSE 'NO SUBJECT/RETENTION COMMENT on ' || typ
       END AS problem
FROM looks_personal
WHERE tbl || '.' || col <> ALL (string_to_array(:'allow', ','))
  AND (
    (typtype = 'b' AND (typcategory = 'S' OR typ IN ('bytea', 'json', 'jsonb', 'xml')
                        OR elem_typ IN ('text', 'varchar', 'bpchar', 'bytea', 'json', 'jsonb')))
    OR (typtype = 'd' AND base_typ IN ('text', 'varchar', 'bpchar', 'bytea', 'json', 'jsonb', 'int8')
        AND typ !~ '^(not_)?personal_')
    OR (typtype = 'd' AND typ ~ '^personal_'
        AND (descr IS NULL OR descr !~ 'subject=[^;]+' OR descr !~ 'retention=[^;]+'))
  )
ORDER BY 1;
