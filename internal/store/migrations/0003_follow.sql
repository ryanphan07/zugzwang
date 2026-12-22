-- Following a signed-in player's games as they finish (internal/follow). No
-- route sets following yet: it is set by hand.
ALTER TABLE users ADD COLUMN following boolean NOT NULL DEFAULT false;

-- Where the next export of missed games starts, per site: the start of the last
-- game sent to Kafka, or, before there is one, when following began.
CREATE TABLE follow_marks (
    user_id      text NOT NULL REFERENCES users ON DELETE CASCADE,
    site         text NOT NULL CHECK (site IN ('lichess', 'chesscom')),
    last_game_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, site)
);
