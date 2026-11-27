-- Step 3 of the gap 1 job: test every stored value against the rule added in gap1_add_rule.sql.
-- It fails while one stored value holds an @. A success means the database tested every stored value and
-- none holds an @.
-- Lock, measured on PostgreSQL 18: VALIDATE takes a ShareLock on every table that uses the domain, for the
-- whole transaction. Reads go on; an INSERT, UPDATE or DELETE on those tables waits until it ends.
-- (A table CHECK is different: its VALIDATE takes ShareUpdateExclusiveLock and writes go on.)
ALTER DOMAIN personal_actor VALIDATE CONSTRAINT personal_actor_no_at;
