-- The picture a login has chosen, already cropped and re-encoded: see
-- internal/picture. The player linked to the login is drawn with it.
--
-- It belongs to the login and not the player because both ways of getting one
-- do: uploading takes a session and Gravatar takes an address. CASCADE, since
-- a picture of somebody has no reason to outlive their account.
--
-- A table of its own rather than columns on users, so that the reads of users
-- on every request never carry the picture along.
CREATE TABLE pictures (
    user_id      INTEGER   NOT NULL PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,

    -- Where it came from, which the settings page says. A Gravatar is a copy
    -- taken at updated_at, not a link that follows theirs.
    source       TEXT      NOT NULL CHECK (source IN ('upload', 'gravatar')),

    -- Names the picture in its address, and is a hash of it, so that a new
    -- picture is a new address and the old one can be cached for good. Not
    -- unique: two people may choose the same picture.
    key          TEXT      NOT NULL,
    content_type TEXT      NOT NULL,
    image        BLOB      NOT NULL,
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX pictures_key ON pictures (key);

-- The squares an upload that was not square could become, held while its
-- owner picks one. The upload itself is never stored: these are made from it
-- at once, so what waits here carries no more than what is kept.
CREATE TABLE picture_cuts (
    user_id      INTEGER   NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    cut          TEXT      NOT NULL CHECK (cut IN ('top', 'left', 'middle', 'right', 'bottom')),
    content_type TEXT      NOT NULL,
    image        BLOB      NOT NULL,
    expires_at   TIMESTAMP NOT NULL,
    PRIMARY KEY (user_id, cut)
);
