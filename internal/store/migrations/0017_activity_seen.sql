-- activity_seen_id is the newest activity-log row that existed when this
-- user last opened the admin's activity log, 0 for one who never has.
--
-- An admin is told when a player enters or changes their own result. The
-- telling has to stop once it has been read, and "read" is a fact about one
-- reader, so it is kept per user rather than on the log row. An id rather
-- than a time: the log is read in id order, and two rows in one second are
-- two rows.
ALTER TABLE users ADD COLUMN activity_seen_id INTEGER NOT NULL DEFAULT 0;
