-- 018: how many people watched together, counting me: 1 = alone, 2 or more
-- = with friends (for a theater viewing, the number of tickets bought).

ALTER TABLE watch_history ADD COLUMN people INTEGER NOT NULL DEFAULT 1;
