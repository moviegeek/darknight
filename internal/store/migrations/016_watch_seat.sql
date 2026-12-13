-- 016: the seat of a theater viewing, as printed on the ticket ("G-11").
-- Several seats (going with friends) are kept as one comma-separated string.
-- Empty unless location = 'theater'.

ALTER TABLE watch_history ADD COLUMN seat TEXT NOT NULL DEFAULT '';
