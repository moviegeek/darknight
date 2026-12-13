-- 017: the screen of a theater viewing, as printed on the ticket
-- ("Screen 10", "シアター12 IMAX2D"). Empty unless location = 'theater'.

ALTER TABLE watch_history ADD COLUMN screen TEXT NOT NULL DEFAULT '';
