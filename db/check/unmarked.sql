-- Returns a row for every column in the schema that has no decision. Partitions are left out: the parent
-- is checked. A column type is followed to the bottom through domains and arrays; the bottom counts as
-- text-like when it is a string type, bytea, json, jsonb or xml. A column is reported when it is
--  (a) of a plain text-like type (an array of one too), without the token personal=no in its comment:
--      nobody decided (the token alone counts, so an ordinary comment does not silence the check), or
--  (b) of a domain whose name is not personal_* and that ends in a text-like type, also through
--      another domain or an array, or
--  (c) of a personal_* domain without a comment holding subject=, or
--  (d) an array of a personal_* domain: not supported, the mark and the subject belong to one column.
-- :'allow' is a comma separated list of table.column from allowlist.txt.
WITH RECURSIVE cols AS (
  SELECT c.relname::text AS tbl, a.attname::text AS col,
         a.atttypid AS root, t.typname AS typ, t.typtype, t.typcategory,
         d.description AS descr
  FROM pg_attribute a
  JOIN pg_class c     ON c.oid = a.attrelid AND c.relkind IN ('r', 'p') AND NOT c.relispartition
  JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'field_service'
  JOIN pg_type t      ON t.oid = a.atttypid
  LEFT JOIN pg_description d ON d.objoid = c.oid AND d.classoid = 'pg_class'::regclass AND d.objsubid = a.attnum
  WHERE a.attnum > 0 AND NOT a.attisdropped
), peel AS (
  SELECT DISTINCT root, root AS oid FROM cols
  UNION ALL
  SELECT p.root, CASE WHEN t.typtype = 'd' THEN t.typbasetype ELSE t.typelem END
  FROM peel p
  JOIN pg_type t ON t.oid = p.oid AND (t.typtype = 'd' OR (t.typcategory = 'A' AND t.typelem <> 0))
), shape AS (
  SELECT p.root,
         bool_or(t.typtype = 'd') AS has_domain,
         bool_or(t.typtype = 'd' AND t.typname ~ '^personal_') AS has_personal,
         bool_or(NOT (t.typtype = 'd' OR (t.typcategory = 'A' AND t.typelem <> 0))
                 AND (t.typcategory = 'S' OR t.typname IN ('bytea', 'json', 'jsonb', 'xml'))) AS text_like
  FROM peel p JOIN pg_type t ON t.oid = p.oid
  GROUP BY p.root
)
SELECT tbl || '.' || col AS "column",
       CASE
         WHEN typtype = 'd' AND typ ~ '^personal_' THEN 'NO SUBJECT NOTE on ' || typ
         WHEN has_personal AND typtype = 'b' THEN 'ARRAY OF A PERSONAL TYPE: not supported, use one column per value or personal_json'
         WHEN has_domain THEN 'UNKNOWN DOMAIN: ' || typ
         ELSE 'UNMARKED: ' || typ || ' has no personal domain and no personal=no comment'
       END AS problem
FROM cols JOIN shape USING (root)
WHERE tbl || '.' || col <> ALL (string_to_array(:'allow', ','))
  AND (
    (typtype = 'd' AND typ ~ '^personal_' AND (descr IS NULL OR descr !~ 'subject=[^;]+'))
    OR (typtype <> 'd' AND has_personal)
    OR (typtype = 'd' AND typ !~ '^personal_' AND text_like)
    OR (typtype <> 'd' AND has_domain AND text_like)
    OR (typtype <> 'd' AND NOT has_domain AND text_like AND coalesce(descr, '') !~ '(^|;)personal=no(;|$)')
  )
ORDER BY 1;
