-- Imports that are waiting or running, so that a restart of the site continues
-- them. A row is removed when its import ends; attempts counts the times one
-- started, so an import that takes the process down is not repeated forever.
CREATE TABLE import_jobs (
    user_id   text NOT NULL REFERENCES users ON DELETE CASCADE,
    site      text NOT NULL CHECK (site IN ('lichess', 'chesscom')),
    queued_at timestamptz NOT NULL DEFAULT now(),
    attempts  integer NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, site)
);
