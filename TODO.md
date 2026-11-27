# To do

- Measure the type changes on a large table: run `db/migrations/0003_mark_existing_columns.sql` on a table with 5 million rows while other queries keep running, and later the change of a column to an encrypted type. Record how long each step blocks the table, and whether the lock timeout and batches are enough.
