-- Step 1 of the gap 1 job: the rule on the actor type. It is "no value with an @", which stands in for
-- "no e-mail". An id that contains an @ would be refused, and a name without an @ would pass.
-- NOT VALID applies the rule to every value written from now on and reads no stored value, so it is quick.
ALTER DOMAIN personal_actor ADD CONSTRAINT personal_actor_no_at CHECK (VALUE !~ '@') NOT VALID;
