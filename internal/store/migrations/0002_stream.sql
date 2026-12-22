-- The session tracker's results (internal/stream). One Kafka batch's points,
-- states, rejects and offset commit in one transaction, so a tracker killed at
-- any point resumes at stream_offsets with nothing half done and nothing twice.

-- The next offset to read. Kafka's own committed offsets are not used.
CREATE TABLE stream_offsets (
    topic       text NOT NULL,
    partition   integer NOT NULL,
    next_offset bigint NOT NULL,
    PRIMARY KEY (topic, partition)
);

-- Where one player stands after their last game: internal/stream's playerState.
CREATE TABLE player_state (
    user_id    text NOT NULL REFERENCES users ON DELETE CASCADE,
    site       text NOT NULL CHECK (site IN ('lichess', 'chesscom')),
    state      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, site)
);

-- The player's own side of each game, scored as it arrived. A loss the analysis
-- plan excludes (D28) is kept with in_analysis = false and belongs to no
-- session, so its streak and session are null.
CREATE TABLE game_points (
    user_id       text NOT NULL REFERENCES users ON DELETE CASCADE,
    site          text NOT NULL CHECK (site IN ('lichess', 'chesscom')),
    game_id       text NOT NULL,
    color         text NOT NULL CHECK (color IN ('white', 'black')),
    utc_start     timestamptz NOT NULL,
    speed_class   text NOT NULL,
    expected      double precision NOT NULL,
    score         double precision NOT NULL,
    residual      double precision NOT NULL,
    streak_before integer, -- losses in a row before this game, in this session
    session_no    integer, -- 1 for the player's first session
    in_analysis   boolean NOT NULL,
    PRIMARY KEY (user_id, site, game_id, color),
    CHECK (in_analysis = (streak_before IS NOT NULL) AND in_analysis = (session_no IS NOT NULL))
);

-- Messages the tracker could not use. Never the payload: it may hold a player's
-- data, and nothing would delete it when they leave.
CREATE TABLE stream_rejects (
    topic       text NOT NULL,
    partition   integer NOT NULL,
    "offset"    bigint NOT NULL,
    reason      text NOT NULL,
    rejected_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (topic, partition, "offset")
);
