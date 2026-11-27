# To do

- Measure `ALTER DOMAIN personal_actor VALIDATE CONSTRAINT` (`db/gap-fixes/gap1_actor_no_email.sql`) on a large table: it blocks writes on every table that uses the domain while it scans.
- Measure the type changes on a large table: run `db/migrations/0003_mark_existing_columns.sql` on a table with 5 million rows while other queries keep running, and later the change of a column to an encrypted type. Record how long each step blocks the table, and whether the lock timeout and batches are enough.
- The export of the trail (`ExportTrail`) holds a table lock on `audit_log` while it selects, which holds back every write to the trailed tables. Replace it with a watermark that needs no lock, and export in batches.
