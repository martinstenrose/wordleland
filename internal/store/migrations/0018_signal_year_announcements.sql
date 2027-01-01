-- The yearly equivalent of signal_month_announcements: which years the
-- bridge has already named a winner for. Its own table for the reason 0011
-- gives against a shared one.
CREATE TABLE signal_year_announcements (
    year         INTEGER NOT NULL PRIMARY KEY,
    announced_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
