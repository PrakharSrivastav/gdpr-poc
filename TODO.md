# To do

- Measure `ALTER DOMAIN personal_actor VALIDATE CONSTRAINT` (`db/gap-fixes/gap1_actor_no_email.sql`) on a large table: it blocks writes on every table that uses the domain while it scans.
- Measure the type changes on a large table: run `db/migrations/0003_mark_existing_columns.sql` on a table with 5 million rows while other queries keep running, and later the change of a column to an encrypted type. Record how long each step blocks the table, and whether the lock timeout and batches are enough.
- The build check for log calls (`go/internal/logcheck`) matches method names in each call's own arguments, so it misses what its package comment lists (a value unwrapped into a variable first, a wrapper of the team's own, and more) and flags an unrelated `Reveal()`. Replace it with a check on types (`go/types`, or an analyzer of golang.org/x/tools): it follows the variable and knows the marked types, which removes both the misses and the false alarms.
- The export of the trail (`ExportTrail`) holds a table lock on `audit_log` while it selects, which holds back every write to the trailed tables. Replace it with a watermark that needs no lock, and export in batches.
